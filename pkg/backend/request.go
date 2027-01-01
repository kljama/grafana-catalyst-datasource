package backend

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	log "github.com/grafana/grafana-plugin-sdk-go/backend/log"

	"github.com/grafana/grafana-plugin-sdk-go/backend/httpclient"
)

// This file holds everything that talks HTTP to Catalyst Center: upstream sends
// one request within the limits of ADR-0007, and Client.get adds the token and
// the retry rules. All errors are apiErrors, whose text is safe for users
// (ADR-0008).

// Names of the Catalyst Center APIs in messages.
const (
	apiToken      = "token API"
	apiIssues     = "assurance issues API"
	apiSites      = "site list API"
	apiSiteHealth = "site health API" // the older one

	apiHealthSummaries = "site health summaries API"
)

// apiError is a failed Catalyst Center request. Error() is shown to users, so it
// carries only the API name, the HTTP status, the errorCode and texts written by
// this plugin. The cause is for errors.Is and errors.As only.
type apiError struct {
	api    string
	status int    // HTTP status, 0 if there was no answer
	code   string // errorCode of the answer, if any
	msg    string // explanation by this plugin
	cause  error
	unsent bool // the server did not get this request
}

// wasSent reports whether err comes from a request that reached the network.
func wasSent(err error) bool {
	var ae *apiError
	return errors.As(err, &ae) && !ae.unsent
}

func (e *apiError) Error() string {
	if e.status < 300 {
		return e.api + " " + e.msg
	}
	// The reason phrase of the answer is upstream text: use the standard one.
	s := strings.TrimSpace(fmt.Sprintf("%s returned %d %s", e.api, e.status, http.StatusText(e.status)))
	if e.code != "" {
		s += " (errorCode " + e.code + ")"
	}
	if e.msg != "" {
		s += ": " + e.msg
	}
	return s
}

func (e *apiError) Unwrap() error { return e.cause }

// upstream sends single requests to one Catalyst Center.
type upstream struct {
	http  *http.Client
	slots chan struct{} // limits concurrent requests
}

func newUpstream(hc *http.Client) *upstream {
	c := *hc
	c.CheckRedirect = checkRedirect
	return &upstream{http: &c, slots: make(chan struct{}, maxConcurrentRequests)}
}

type response struct {
	status int
	header http.Header
	body   []byte
}

// send performs one request and reads the whole body. It does not retry and
// does not judge the status code. A login needs no slot: slow requests would delay
// it until it times out. Logins are shared, so there are never many at once.
func (u *upstream) send(api string, req *http.Request) (*response, error) {
	var sent atomic.Bool
	fail := func(err error) (*response, error) {
		return nil, transportError(api, req, err, !sent.Load())
	}
	if api != apiToken {
		select {
		case u.slots <- struct{}{}:
			defer func() { <-u.slots }()
		case <-req.Context().Done():
			return fail(req.Context().Err())
		}
	}

	start := time.Now()
	resp, err := u.http.Do(req.WithContext(httptrace.WithClientTrace(req.Context(), &httptrace.ClientTrace{
		WroteHeaders: func() { sent.Store(true) },
	})))
	if err != nil {
		return fail(err)
	}
	defer func() { _ = resp.Body.Close() }()

	// The limit counts bytes after decompression.
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes+1))
	if len(body) > maxBodyBytes || errors.Is(err, httpclient.ErrResponseBodyTooLarge) {
		log.DefaultLogger.Warn("Catalyst Center answer is too large", "api", api, "path", apiPath(req))
		return nil, tooLargeError(api)
	}
	if err != nil {
		return fail(err)
	}
	log.DefaultLogger.Debug("Catalyst Center request", "api", api, "path", apiPath(req), "status", resp.StatusCode, "bytes", len(body), "duration", time.Since(start).String())
	return &response{status: resp.StatusCode, header: resp.Header, body: body}, nil
}

// apiPath is the path of a request for the log, without the proxy prefix. The prefix
// is a part of the base URL, which can be a mistyped password (ADR-0014).
func apiPath(req *http.Request) string {
	p := req.URL.Path
	return p[len(proxyPrefix(req)):]
}

// proxyPrefix is the path of a request before the API path.
func proxyPrefix(req *http.Request) string {
	p := req.URL.Path
	return p[:max(0, strings.LastIndex(p, "/dna/"))]
}

func tooLargeError(api string) error {
	return &apiError{api: api, msg: "answered with more data than the plugin accepts"}
}

// transportError turns a failure without a usable HTTP answer into an apiError
// and logs it. The original error can contain the full URL or text of the other
// side, so users only see the category. unsent: the server did not get the request.
func transportError(api string, req *http.Request, err error, unsent bool) error {
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		err = urlErr.Err // without method and URL
	}
	var (
		redirect  *redirectError
		authority x509.UnknownAuthorityError
		hostname  x509.HostnameError
		certErr   *tls.CertificateVerificationError
		notTLS    tls.RecordHeaderError
		dnsErr    *net.DNSError
		opErr     *net.OpError
		netErr    net.Error
	)
	msg, showCause := "could not be reached: the connection failed", false
	switch {
	case errors.As(err, &redirect):
		msg = redirect.Error()
		log.DefaultLogger.Warn("Redirect was not followed", "api", api, "target", logExcerpt(redirect.target, req))
	case errors.Is(err, context.Canceled):
		msg = "request was cancelled"
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &netErr) && netErr.Timeout():
		msg = "did not answer in time"
	case errors.As(err, &authority):
		msg, showCause = "could not be reached: the TLS certificate is signed by an unknown authority; add the CA certificate of Catalyst Center in the data source settings", true
	case errors.As(err, &hostname):
		msg, showCause = "could not be reached: the TLS certificate is not valid for this host name; set the TLS server name in the data source settings to a name in the certificate", true
	case errors.As(err, &certErr):
		msg, showCause = "could not be reached: the TLS certificate is not valid", true
	case errors.As(err, &notTLS):
		msg = "could not be reached: the server does not speak TLS on this port"
	case errors.As(err, &dnsErr):
		msg, showCause = "could not be reached: the host name was not found", true
	case errors.As(err, &opErr):
		showCause = true
	}
	args := []any{"api", api, "path", apiPath(req), "reason", msg}
	if showCause {
		args = append(args, "err", logExcerpt(err.Error(), req))
	}
	if errors.Is(err, context.Canceled) {
		log.DefaultLogger.Debug("Catalyst Center request failed", args...)
	} else {
		log.DefaultLogger.Warn("Catalyst Center request failed", args...)
	}
	return &apiError{api: api, msg: msg, cause: err, unsent: unsent}
}

// checkBaseURL explains a 404 or 405: the server has no such API at this address. A
// path in the base URL that is no proxy prefix is a likely cause (ADR-0014).
const checkBaseURL = "check the base URL; a path in it must be the prefix of a reverse proxy"

// statusError builds the error for a non-2xx answer. An excerpt of the body goes
// to the log at DEBUG level only.
func statusError(api string, req *http.Request, r *response) *apiError {
	e := &apiError{api: api, status: r.status, code: errorCode(r.body)}
	if letterCode.MatchString(e.code) && partOfSecret(e.code, req) {
		e.code = ""
	}
	switch {
	case r.status == http.StatusNotFound || r.status == http.StatusMethodNotAllowed:
		e.msg = checkBaseURL
	case r.status == http.StatusBadRequest && api == apiHealthSummaries:
		if ready, ok := readyEndTime(req, r.body); ok {
			e.msg = fmt.Sprintf("the data for the end of the time range may not be ready yet; use a time range that ends at %s (endTime %d)",
				time.UnixMilli(ready).UTC().Format("2006-01-02 15:04:05 UTC"), ready)
		}
	}
	log.DefaultLogger.Warn("Catalyst Center returned an error", "api", api, "path", apiPath(req), "status", r.status, "errorCode", e.code)
	log.DefaultLogger.Debug("Catalyst Center error body", "api", api, "excerpt", logExcerpt(string(r.body), req))
	return e
}

// requestSecrets lists the credentials that a request carried.
func requestSecrets(req *http.Request) []string {
	var out []string
	if t := req.Header.Get("X-Auth-Token"); t != "" {
		out = append(out, t, url.QueryEscape(t))
	}
	if a := req.Header.Get("Authorization"); a != "" {
		out = append(out, strings.TrimPrefix(a, "Basic "))
	}
	if user, password, ok := req.BasicAuth(); ok {
		out = append(out, password, url.QueryEscape(password), user)
	}
	return out
}

// logExcerpt returns the start of an upstream text for the log, without the
// credentials of the request and without the proxy prefix (see apiPath).
func logExcerpt(s string, req *http.Request) string {
	s = redact(s, requestSecrets(req)...)
	// The prefix comes last: it can be a part of a credential, which would then not be
	// found any more.
	if p := proxyPrefix(req); p != "" {
		for _, spelling := range []string{p, unescapeJSON(p), (&url.URL{Path: p}).EscapedPath(), url.PathEscape(p), url.QueryEscape(p), html.EscapeString(p)} {
			s = strings.ReplaceAll(s, spelling, "[removed]")
		}
	}
	return shorten(s)
}

// excerpt returns at most maxLogExcerpt characters of s with the secrets removed.
func excerpt(s string, secrets ...string) string { return shorten(redact(s, secrets...)) }

// redact returns the start of s with the secrets removed.
func redact(s string, secrets ...string) string {
	// Look at the start only. Each removed secret leaves a marker of 9 characters
	// and escaping makes a secret up to 7 times longer, so with this window a
	// secret cut in half at its end never gets into the result.
	window := 64 << 10
	for _, secret := range secrets {
		window = max(window, 7*32*len(secret))
	}
	s = s[:min(len(s), window)]
	remove := func() {
		for _, secret := range secrets {
			if secret != "" {
				s = strings.ReplaceAll(s, secret, "[removed]")
			}
		}
	}
	remove()
	// A JSON body can contain a secret in many spellings. Undo the escaping, also
	// of JSON inside JSON, instead of a search for each of them.
	for range 3 {
		plain := unescapeJSON(s)
		if plain == s {
			break
		}
		s = plain
		remove()
	}
	return s
}

// shorten cuts s to one line of at most maxLogExcerpt characters.
func shorten(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) { // one log line
			return ' '
		}
		return r
	}, s)
	n := 0
	for i := range s {
		if n == maxLogExcerpt {
			return s[:i]
		}
		n++
	}
	return s
}

// unescapeJSON replaces the escape sequences of JSON strings. Everything else,
// including invalid sequences, stays as it is.
func unescapeJSON(s string) string {
	var b strings.Builder
	for len(s) > 0 {
		i := strings.IndexByte(s, '\\')
		if i < 0 || i+1 == len(s) {
			break
		}
		b.WriteString(s[:i])
		s = s[i:]
		n := 2
		switch s[1] {
		case '"', '\\', '/':
			b.WriteByte(s[1])
		case 'n', 'r', 't', 'b', 'f':
			b.WriteByte(map[byte]byte{'n': '\n', 'r': '\r', 't': '\t', 'b': '\b', 'f': '\f'}[s[1]])
		case 'u':
			r, ok := hexRune(s)
			n = 6
			if utf16.IsSurrogate(r) {
				low, _ := hexRune(s[min(6, len(s)):])
				r, n = utf16.DecodeRune(r, low), 12
				ok = r != utf8.RuneError
			}
			if !ok {
				b.WriteByte('\\')
				n = 1
				break
			}
			b.WriteRune(r)
		default:
			b.WriteByte('\\')
			n = 1
		}
		s = s[n:]
	}
	b.WriteString(s)
	return b.String()
}

// hexRune reads \uXXXX at the start of s.
func hexRune(s string) (rune, bool) {
	if len(s) < 6 || s[:2] != `\u` {
		return 0, false
	}
	n, err := strconv.ParseUint(s[2:6], 16, 16)
	return rune(n), err == nil
}

// partOfSecret reports whether s is in a credential of the request. An answer can repeat it.
func partOfSecret(s string, req *http.Request) bool {
	return s != "" && slices.ContainsFunc(requestSecrets(req), func(secret string) bool { return strings.Contains(secret, s) })
}

var epochMillis = regexp.MustCompile(`\b\d{13}\b`)

// readyEndTime finds the endTime that siteHealthSummaries recommends in the text of a 400
// if there is no complete data for the endTime of the request yet. The form of the text is
// not documented, so only a number counts that is a time within the range of the request,
// and only if there is no second one.
func readyEndTime(req *http.Request, body []byte) (ready int64, ok bool) {
	if len(body) > maxErrorBytes {
		return 0, false
	}
	q := req.URL.Query()
	start, _ := strconv.ParseInt(q.Get("startTime"), 10, 64)
	end, _ := strconv.ParseInt(q.Get("endTime"), 10, 64) // 0: the request has none
	for _, text := range epochMillis.FindAllString(string(body), -1) {
		n, err := strconv.ParseInt(text, 10, 64)
		if err != nil || n <= start || n >= end || n == ready {
			continue
		}
		if ok || partOfSecret(text, req) {
			return 0, false
		}
		ready, ok = n, true
	}
	return ready, ok
}

// letterCode is the form of the codes of /dna/intent, for example NCND10307.
var letterCode = regexp.MustCompile(`^[A-Z]{2,8}[0-9]{3,6}$`)

// errorCode reads the errorCode of a Catalyst Center error body. The response field
// is a list on /dna/data and an object on /dna/intent. Only short numbers and codes
// such as NCND10307 are returned: anything else would be upstream text.
func errorCode(body []byte) string {
	if len(body) > maxErrorBytes { // see decodeList: a long list needs much memory
		return ""
	}
	type entry struct {
		ErrorCode json.RawMessage `json:"errorCode"`
	}
	var env struct {
		Response json.RawMessage `json:"response"`
	}
	if json.Unmarshal(body, &env) != nil {
		return ""
	}
	var list []entry
	if json.Unmarshal(env.Response, &list) != nil {
		var one entry
		if json.Unmarshal(env.Response, &one) != nil {
			return ""
		}
		list = []entry{one}
	}
	if len(list) == 0 {
		return ""
	}
	code := strings.Trim(string(list[0].ErrorCode), `"`)
	if letterCode.MatchString(code) {
		return code
	}
	if n, err := strconv.ParseUint(code, 10, 32); err != nil || n > 999999 {
		return ""
	}
	return code
}

// get sends an authenticated GET and returns the 2xx answer.
//   - 401: log in again and retry once. A manual API token cannot be renewed. If
//     that does not help, only this API is blocked for a while (see tokenSource).
//   - 429: retry once if Retry-After is short enough.
//   - 403 and everything else: no retry. A new login does not add permissions.
func (c *Client) get(ctx context.Context, api, endpoint string, params url.Values) (*response, error) {
	if len(params) > 0 {
		text := params.Encode()
		if len(text) > maxParamBytes {
			return nil, fmt.Errorf("the filters of the query are too long for one request (%d bytes, the maximum is %d); use fewer or shorter values", len(text), maxParamBytes)
		}
		endpoint += "?" + text
	}
	renewed, waited := false, false
	for {
		token, err := c.tokens.Get(ctx)
		if err != nil {
			return nil, err
		}
		if err := c.tokens.Rejection(api, token); err != nil {
			return nil, err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
		if err != nil {
			return nil, &apiError{api: api, unsent: true, msg: "request could not be built; check the base URL"}
		}
		req.Header.Set("X-Auth-Token", token)
		req.Header.Set("Accept", "application/json")

		resp, err := c.up.send(api, req)
		if err != nil {
			return nil, err
		}
		if resp.status >= 200 && resp.status < 300 {
			c.tokens.Accept(token)
			return resp, nil
		}

		if resp.status == http.StatusUnauthorized && !c.tokens.manual() && !renewed {
			log.DefaultLogger.Debug("Token was rejected", "api", api)
			if renewed, err = c.tokens.Renew(ctx, token); err != nil {
				return nil, err
			}
			if renewed {
				continue
			}
		}
		var wait time.Duration
		if resp.status == http.StatusTooManyRequests {
			var known bool
			if wait, known = retryAfter(resp.header, time.Now()); known && !waited && canWait(ctx, wait) {
				waited = true
				log.DefaultLogger.Debug("Rate limit reached, waiting", "api", api, "wait", wait.String())
				if sleep(ctx, wait) == nil {
					continue
				}
			}
		}

		e := statusError(api, req, resp)
		switch {
		case resp.status == http.StatusUnauthorized && c.tokens.manual():
			e.msg = "the API token was rejected or has expired (tokens are valid for 60 minutes)"
		case resp.status == http.StatusUnauthorized:
			e.msg = "the token was rejected although the login works; check the role of the account in Catalyst Center"
			c.tokens.Reject(api, token, e)
		case resp.status == http.StatusForbidden:
			e.msg = "the account lacks the permission for this API; check its role in Catalyst Center"
		case resp.status == http.StatusTooManyRequests:
			e.msg = "Catalyst Center rate limit reached"
			if wait > 0 {
				e.msg += fmt.Sprintf(", try again in %d seconds", int(wait/time.Second))
			}
		}
		return nil, e
	}
}

// retryAfter reads the Retry-After header: seconds or an HTTP date.
func retryAfter(h http.Header, now time.Time) (time.Duration, bool) {
	v := strings.TrimSpace(h.Get("Retry-After"))
	if v == "" {
		return 0, false
	}
	if secs, err := strconv.ParseUint(v, 10, 31); err == nil {
		return time.Duration(secs) * time.Second, true
	}
	if at, err := http.ParseTime(v); err == nil {
		return max(0, at.Sub(now)), true
	}
	return 0, false
}

func canWait(ctx context.Context, d time.Duration) bool {
	if d > maxRetryAfter {
		return false
	}
	deadline, ok := ctx.Deadline()
	return !ok || time.Until(deadline) > d
}

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
