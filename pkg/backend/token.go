package backend

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"
)

var (
	httpDateLayouts = []string{time.RFC1123, time.RFC1123Z, time.RFC850, time.ANSIC}
	rfcTimeLayouts  = []string{time.RFC3339, time.RFC1123, time.RFC1123Z, time.RFC850, time.ANSIC}
)

const (
	// defaultTokenTTL is used when the answer has no expiry. Catalyst Center
	// tokens are valid for 60 minutes.
	defaultTokenTTL = 55 * time.Minute
	minTokenTTL     = 5 * time.Minute
)

var errNoCredentials = &apiError{api: apiToken, unsent: true, msg: "cannot be used: no username/password provided; cannot obtain token"}

// tokenSource provides the authentication token of one datasource instance.
// Concurrent callers share one login, and a failed login is not repeated for
// failureCacheTime, so that a wrong password cannot lock the account.
//
// A 401 of one API does not say that the token is bad: the account may lack a role
// for that API. The token stays in use for the other APIs, and only the API that
// refused it is not asked again for failureCacheTime.
type tokenSource struct {
	settings *InstanceSettings
	up       *upstream
	group    singleflight.Group

	mu          sync.Mutex
	token       string
	expiresAt   time.Time
	failure     error // of the last login
	failedUntil time.Time
	rejected    map[string]rejection // by API
	renewedAt   time.Time            // last login because of a 401
	checkedAt   time.Time            // last good login of a health check
	unproven    bool                 // token comes from a health check, no API has accepted it yet
}

// rejection is a 401 for a token that could not be renewed.
type rejection struct {
	token string
	err   error
	until time.Time
}

func newTokenSource(settings *InstanceSettings, up *upstream) *tokenSource {
	return &tokenSource{settings: settings, up: up, rejected: map[string]rejection{}}
}

// manual reports whether the user configured a fixed API token. It cannot be renewed.
func (ts *tokenSource) manual() bool { return ts.settings.APIToken != "" }

// Get returns the manual API token if there is one, else the cached token, else
// the token of a new login.
func (ts *tokenSource) Get(ctx context.Context) (string, error) {
	if ts.manual() {
		return ts.settings.APIToken, nil
	}
	if tok, err := ts.cached(); tok != "" || err != nil {
		return tok, err
	}
	err := shared(ctx, apiToken, &ts.group, "login", requestTimeout, func(ctx context.Context) error {
		// Another login may have finished since the caller looked.
		if tok, err := ts.cached(); tok != "" || err != nil {
			return err
		}
		return ts.login(ctx)
	})
	if err != nil {
		return "", err
	}
	ts.mu.Lock()
	defer ts.mu.Unlock()
	return ts.token, nil
}

// Fresh logs in even if a cached token is valid, to test the credentials. Viewers
// can run the health check, so this happens at most once in healthLoginInterval,
// and not within failureCacheTime after a failed login. A settings change creates
// a new tokenSource and is therefore tested at once.
func (ts *tokenSource) Fresh(ctx context.Context) error {
	if ts.manual() {
		return nil
	}
	return shared(ctx, apiToken, &ts.group, "fresh", requestTimeout, func(ctx context.Context) error {
		ts.mu.Lock()
		now := time.Now()
		failure, failed := ts.failure, now.Before(ts.failedUntil)
		recent := !ts.checkedAt.IsZero() && now.Before(ts.checkedAt.Add(healthLoginInterval))
		// The check will end with this error, whatever the login says.
		refused := ts.rejectionLocked(apiIssues, ts.token) != nil
		ts.mu.Unlock()
		switch {
		case failed:
			return failure
		case recent || refused:
			return nil
		}
		if err := ts.login(ctx); err != nil {
			return err
		}
		ts.mu.Lock()
		defer ts.mu.Unlock()
		ts.checkedAt, ts.unproven = time.Now(), true
		return nil
	})
}

// Renew logs in again after a 401 for tok and reports whether there is another
// token now. It returns the error of a failed login. At most one login in
// failureCacheTime is made for this reason: if the new token is refused as well,
// further logins do not help. The old token stays until there is a new one,
// because other APIs may still accept it.
func (ts *tokenSource) Renew(ctx context.Context, tok string) (bool, error) {
	err := shared(ctx, apiToken, &ts.group, "renew "+tok, requestTimeout, func(ctx context.Context) error {
		ts.mu.Lock()
		now := time.Now()
		failure, failed := ts.failure, now.Before(ts.failedUntil)
		useless := !ts.renewedAt.IsZero() && now.Before(ts.renewedAt.Add(failureCacheTime)) ||
			ts.unproven && now.Before(ts.checkedAt.Add(failureCacheTime))
		renewed := ts.token != tok // by another request
		ts.mu.Unlock()
		switch {
		case renewed:
			return nil
		case failed:
			return failure
		case useless:
			return nil
		}
		err := ts.login(ctx)
		if err == nil || wasSent(err) {
			ts.mu.Lock()
			defer ts.mu.Unlock()
			ts.renewedAt = time.Now()
		}
		return err
	})
	if err != nil {
		return false, err
	}
	ts.mu.Lock()
	defer ts.mu.Unlock()
	return ts.token != tok, nil
}

// cached returns the valid token, or the error of a login that failed recently.
func (ts *tokenSource) cached() (string, error) {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	now := time.Now()
	if ts.token != "" && now.Before(ts.expiresAt) {
		return ts.token, nil
	}
	if now.Before(ts.failedUntil) {
		return "", ts.failure
	}
	return "", nil
}

// Accept records that an API accepted tok.
func (ts *tokenSource) Accept(tok string) {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	if ts.token == tok {
		ts.unproven = false
	}
}

// Reject records that api refused tok and that it could not be renewed.
func (ts *tokenSource) Reject(api, tok string, err error) {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	ts.rejected[api] = rejection{token: tok, err: err, until: time.Now().Add(failureCacheTime)}
}

// Rejection returns the error if api refused tok a short time ago.
func (ts *tokenSource) Rejection(api, tok string) error {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	return ts.rejectionLocked(api, tok)
}

func (ts *tokenSource) rejectionLocked(api, tok string) error {
	if r, ok := ts.rejected[api]; ok && r.token == tok && time.Now().Before(r.until) {
		return r.err
	}
	return nil
}

// login requests a new token and stores the result, good or bad. A failure is not
// stored if no request was sent, for example because the server is unreachable:
// this cannot lock an account.
func (ts *tokenSource) login(ctx context.Context) error {
	tok, expiresAt, err := ts.request(ctx)
	ts.mu.Lock()
	defer ts.mu.Unlock()
	if err != nil {
		if wasSent(err) {
			ts.failure, ts.failedUntil = err, time.Now().Add(failureCacheTime)
		}
		return err
	}
	ts.token, ts.expiresAt, ts.unproven = tok, expiresAt, false
	ts.failure, ts.failedUntil = nil, time.Time{}
	return nil
}

// tokenBody lists the fields seen in token answers. Catalyst Center sends only
// Token (and a message); the expiry fields are for other versions and proxies.
type tokenBody struct {
	Token         string `json:"Token"`
	Token2        string `json:"token"`
	ExpiresIn     int64  `json:"expiresIn"`  // seconds
	ExpiresInAlt  int64  `json:"expires_in"` // seconds
	ExpiryEpoch   int64  `json:"expiry"`     // epoch seconds
	ExpiresAt     int64  `json:"expiresAt"`  // epoch seconds
	ExpireTimeRFC string `json:"expireTime"` // RFC3339 or RFC1123, if any
	Expiration    int64  `json:"expiration"` // seconds or epoch (varies by APIs)
}

func (ts *tokenSource) request(ctx context.Context) (string, time.Time, error) {
	none := time.Time{}
	if ts.settings.Username == "" || ts.settings.Password == "" {
		return "", none, errNoCredentials
	}
	endpoint, err := TokenURL(ts.settings.BaseURL)
	if err != nil {
		return "", none, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, nil)
	if err != nil {
		return "", none, &apiError{api: apiToken, unsent: true, msg: "request could not be built; check the base URL"}
	}
	req.SetBasicAuth(ts.settings.Username, ts.settings.Password)
	req.Header.Set("Content-Type", "application/json") // documented as required, although there is no body

	resp, err := ts.up.send(apiToken, req)
	if err != nil {
		return "", none, err
	}
	if resp.status < 200 || resp.status >= 300 {
		e := statusError(apiToken, req, resp)
		if resp.status == http.StatusUnauthorized {
			e.msg = "check the user name and password; the plugin supports only Basic authentication, not the AES key encryption that can be enabled in Catalyst Center"
		}
		return "", none, e
	}

	// The token can be in a header or in the body. Never log this body.
	var body tokenBody
	_ = json.Unmarshal(resp.body, &body)
	tok := strings.TrimSpace(firstNonEmpty(resp.header.Get("X-Auth-Token"), body.Token, body.Token2))
	if tok == "" {
		return "", none, &apiError{api: apiToken, msg: "answered without a token; check the base URL and any proxy in between"}
	}

	now := time.Now()
	expiry, ok := parseExpiryFromHeaders(resp.header)
	if !ok {
		expiry, ok = deriveExpiryFromJSON(body)
	}
	expiresAt := now.Add(defaultTokenTTL)
	if ok {
		expiresAt = time.Unix(expiry, 0)
		// Do not cache a token as already expired because of odd expiry data.
		if expiresAt.Before(now.Add(time.Minute)) {
			expiresAt = now.Add(minTokenTTL)
		}
	}
	return tok, expiresAt, nil
}

// ---- helpers: expiry parsing ----

// parseExpiryFromHeaders attempts to determine the token's expiry time by inspecting
// various standard and non-standard HTTP headers. It checks for headers that
// specify a relative duration (e.g., Cache-Control: max-age) or an absolute time.
func parseExpiryFromHeaders(h http.Header) (int64, bool) {
	now := time.Now()

	// 1) Explicit “expires in seconds”
	for _, k := range []string{
		"X-Auth-Token-Expires-In", // hypothetical common name
		"X-Token-Expires-In",
	} {
		if v := strings.TrimSpace(h.Get(k)); v != "" {
			if sec, err := strconv.ParseInt(v, 10, 64); err == nil && sec > 0 {
				return now.Add(time.Duration(sec) * time.Second).Unix(), true
			}
		}
	}

	// 2) Explicit absolute epoch seconds
	for _, k := range []string{
		"X-Auth-Token-Expiry",
		"X-Token-Expiry",
	} {
		if v := strings.TrimSpace(h.Get(k)); v != "" {
			if epoch, err := strconv.ParseInt(v, 10, 64); err == nil && epoch > now.Unix() {
				return epoch, true
			}
		}
	}

	// 3) Cache-Control: max-age=NNNN
	if cc := h.Get("Cache-Control"); cc != "" {
		if secs, ok := parseMaxAge(cc); ok && secs > 0 {
			return now.Add(time.Duration(secs) * time.Second).Unix(), true
		}
	}

	// 4) Expires: HTTP-date (RFC7231)
	if exp := strings.TrimSpace(h.Get("Expires")); exp != "" {
		// Try common HTTP date formats
		for _, layout := range httpDateLayouts {
			if t, err := time.Parse(layout, exp); err == nil {
				if t.After(now) {
					return t.Unix(), true
				}
			}
		}
	}

	return 0, false
}

// parseMaxAge extracts the 'max-age' value from a Cache-Control header string.
func parseMaxAge(cacheControl string) (int64, bool) {
	parts := strings.Split(cacheControl, ",")
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if strings.HasPrefix(strings.ToLower(p), "max-age=") {
			val := strings.TrimSpace(p[len("max-age="):])
			if sec, err := strconv.ParseInt(val, 10, 64); err == nil {
				return sec, true
			}
		}
	}
	return 0, false
}

// deriveExpiryFromJSON attempts to determine the token's expiry time by inspecting
// various common fields in a JSON response body. It handles both relative durations
// (e.g., "expiresIn": 3600) and absolute timestamps.
func deriveExpiryFromJSON(body tokenBody) (int64, bool) {
	now := time.Now()

	// seconds until expiry
	if body.ExpiresIn > 0 {
		return now.Add(time.Duration(body.ExpiresIn) * time.Second).Unix(), true
	}
	if body.ExpiresInAlt > 0 {
		return now.Add(time.Duration(body.ExpiresInAlt) * time.Second).Unix(), true
	}

	// absolute epoch seconds
	if body.ExpiresAt > now.Unix()+60 {
		return body.ExpiresAt, true
	}
	if body.ExpiryEpoch > now.Unix()+60 {
		return body.ExpiryEpoch, true
	}
	// Some APIs ambiguously name "expiration": treat > now as epoch, otherwise as seconds
	if body.Expiration > 0 {
		if body.Expiration > now.Unix()+60 {
			return body.Expiration, true
		}
		return now.Add(time.Duration(body.Expiration) * time.Second).Unix(), true
	}

	// RFC time string
	if ts := strings.TrimSpace(body.ExpireTimeRFC); ts != "" {
		for _, layout := range rfcTimeLayouts {
			if t, err := time.Parse(layout, ts); err == nil && t.After(now.Add(1*time.Minute)) {
				return t.Unix(), true
			}
		}
	}

	return 0, false
}
