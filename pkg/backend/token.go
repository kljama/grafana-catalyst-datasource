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

var errNoCredentials = &apiError{api: apiToken, msg: "cannot be used: no username/password provided; cannot obtain token"}

// tokenSource provides the authentication token of one datasource instance.
// Concurrent callers share one login, and a failed login is not repeated for
// failureCacheTime, so that a wrong password cannot lock the account.
type tokenSource struct {
	settings *InstanceSettings
	up       *upstream
	group    singleflight.Group

	mu          sync.Mutex
	token       string
	expiresAt   time.Time
	failure     error
	failedUntil time.Time
}

func newTokenSource(settings *InstanceSettings, up *upstream) *tokenSource {
	return &tokenSource{settings: settings, up: up}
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
	return ts.wait(ctx, "login", func(ctx context.Context) error {
		// Another login may have finished since the caller looked.
		if tok, err := ts.cached(); tok != "" || err != nil {
			return err
		}
		return ts.login(ctx)
	})
}

// Fresh logs in even if a cached token is valid, to test the credentials. A login
// that failed within the last failureCacheTime is not repeated here either:
// Viewers can run the health check.
func (ts *tokenSource) Fresh(ctx context.Context) error {
	if ts.manual() {
		return nil
	}
	if err := ts.recentFailure(); err != nil {
		return err
	}
	_, err := ts.wait(ctx, "fresh", ts.login)
	return err
}

func (ts *tokenSource) wait(ctx context.Context, key string, login func(context.Context) error) (string, error) {
	if err := shared(ctx, apiToken, &ts.group, key, requestTimeout, login); err != nil {
		return "", err
	}
	ts.mu.Lock()
	defer ts.mu.Unlock()
	if ts.token == "" { // invalidated by another request in the meantime
		return "", &apiError{api: apiToken, msg: "issued a token that was rejected; try again"}
	}
	return ts.token, nil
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

func (ts *tokenSource) recentFailure() error {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	if time.Now().Before(ts.failedUntil) {
		return ts.failure
	}
	return nil
}

// Invalidate drops tok after a 401. A newer token stays.
func (ts *tokenSource) Invalidate(tok string) {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	if ts.token == tok {
		ts.token = ""
	}
}

// Reject records that a token was refused right after the login. Another login
// would not help, so it is treated like a failed one.
func (ts *tokenSource) Reject(tok string, err error) {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	if ts.token == tok {
		ts.token = ""
		ts.failure, ts.failedUntil = err, time.Now().Add(failureCacheTime)
	}
}

// login requests a new token and stores the result, good or bad.
func (ts *tokenSource) login(ctx context.Context) error {
	tok, expiresAt, err := ts.request(ctx)
	ts.mu.Lock()
	defer ts.mu.Unlock()
	if err != nil {
		ts.failure, ts.failedUntil = err, time.Now().Add(failureCacheTime)
		return err
	}
	ts.token, ts.expiresAt = tok, expiresAt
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
		return "", none, &apiError{api: apiToken, msg: "request could not be built; check the base URL"}
	}
	req.SetBasicAuth(ts.settings.Username, ts.settings.Password)

	resp, err := ts.up.send(apiToken, req)
	if err != nil {
		return "", none, err
	}
	if resp.status < 200 || resp.status >= 300 {
		e := statusError(apiToken, req, resp)
		if resp.status == http.StatusUnauthorized {
			e.msg = "check the user name and password"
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
