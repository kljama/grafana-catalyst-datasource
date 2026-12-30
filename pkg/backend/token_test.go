package backend

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// loginServer answers token requests with handler and counts them.
func loginServer(t *testing.T, handler http.HandlerFunc) (*tokenSource, *atomic.Int64) {
	t.Helper()
	var n atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n.Add(1)
		handler(w, r)
	}))
	t.Cleanup(srv.Close)
	s := &InstanceSettings{BaseURL: srv.URL, Username: "testuser", Password: "testpass"}
	return newTokenSource(s, newUpstream(srv.Client())), &n
}

func mustGet(t *testing.T, ts *tokenSource) string {
	t.Helper()
	tok, err := ts.Get(context.Background())
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	return tok
}

// expire makes the cached token and the cached failure outdated.
func (ts *tokenSource) expire() {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	ts.expiresAt, ts.failedUntil = time.Now().Add(-time.Second), time.Time{}
}

func TestTokenSource_ManualTokenOverride(t *testing.T) {
	ts, logins := loginServer(t, func(w http.ResponseWriter, r *http.Request) {})
	ts.settings.APIToken = "manual-token-123"
	if tok := mustGet(t, ts); tok != "manual-token-123" {
		t.Errorf("token = %q, want the manual one", tok)
	}
	if err := ts.Fresh(context.Background()); err != nil {
		t.Errorf("Fresh: %v", err)
	}
	if logins.Load() != 0 {
		t.Errorf("%d logins, want none with a manual token", logins.Load())
	}
}

// Where the token and its lifetime can be in the answer.
func TestTokenSource_Answers(t *testing.T) {
	cases := []struct {
		name   string
		header map[string]string
		body   string
		token  string
		ttl    time.Duration
	}{
		{"Catalyst Center: Token and message", nil, `{"Token":"t1","message":"x"}`, "t1", defaultTokenTTL},
		{"header with lifetime", map[string]string{"X-Auth-Token": "t2", "X-Auth-Token-Expires-In": "3600"}, "", "t2", time.Hour},
		{"header without lifetime", map[string]string{"X-Auth-Token": "t3"}, "", "t3", defaultTokenTTL},
		{"body with expiresIn", nil, `{"Token":"t4","expiresIn":7200}`, "t4", 2 * time.Hour},
		{"lower-case token, expires_in", nil, `{"token":"t5","expires_in":3600}`, "t5", time.Hour},
		{"lifetime too short", map[string]string{"X-Auth-Token": "t6", "X-Auth-Token-Expires-In": "1"}, "", "t6", minTokenTTL},
		{"lifetime overflows", nil, `{"Token":"t7","expiresIn":9223372036854775807}`, "t7", minTokenTTL},
	}
	for _, c := range cases {
		ts, _ := loginServer(t, func(w http.ResponseWriter, r *http.Request) {
			if u, p, ok := r.BasicAuth(); r.Method != http.MethodPost || !ok || u != "testuser" || p != "testpass" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			for k, v := range c.header {
				w.Header().Set(k, v)
			}
			_, _ = w.Write([]byte(c.body))
		})
		if tok := mustGet(t, ts); tok != c.token {
			t.Errorf("%s: token = %q, want %q", c.name, tok, c.token)
		}
		if ttl := time.Until(ts.expiresAt); ttl < c.ttl-3*time.Second || ttl > c.ttl+3*time.Second {
			t.Errorf("%s: lifetime %v, want %v", c.name, ttl, c.ttl)
		}
	}
}

func TestTokenSource_CachingAndExpiry(t *testing.T) {
	ts, logins := loginServer(t, func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(`{"Token":"t"}`)) })
	mustGet(t, ts)
	mustGet(t, ts)
	if logins.Load() != 1 {
		t.Fatalf("%d logins for two calls, want 1", logins.Load())
	}
	ts.expire()
	mustGet(t, ts)
	if logins.Load() != 2 {
		t.Errorf("%d logins after expiry, want 2", logins.Load())
	}
}

// Ten panels on a cold cache make one login.
func TestTokenSource_ConcurrentCallersShareOneLogin(t *testing.T) {
	ts, logins := loginServer(t, func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(50 * time.Millisecond)
		_, _ = w.Write([]byte(`{"Token":"t"}`))
	})
	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() {
			if tok, err := ts.Get(context.Background()); err != nil || tok != "t" {
				t.Errorf("Get = %q, %v", tok, err)
			}
		})
	}
	wg.Wait()
	if logins.Load() != 1 {
		t.Errorf("%d logins for 10 concurrent calls, want 1", logins.Load())
	}
}

// A caller that gives up neither waits for the login nor cancels it for others.
func TestTokenSource_CallerDeadline(t *testing.T) {
	release := make(chan struct{})
	ts, logins := loginServer(t, func(w http.ResponseWriter, r *http.Request) {
		<-release
		_, _ = w.Write([]byte(`{"Token":"t"}`))
	})
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := ts.Get(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("error = %v, want the deadline", err)
	}
	close(release)
	if tok := mustGet(t, ts); tok != "t" || logins.Load() != 1 {
		t.Errorf("token %q after %d logins, want t after 1", tok, logins.Load())
	}
}

func TestTokenSource_FailureIsCached(t *testing.T) {
	ts, logins := loginServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte("Invalid credentials"))
	})
	for range 5 {
		_, err := ts.Get(context.Background())
		if err == nil || !strings.Contains(err.Error(), "token API returned 401 Unauthorized") || strings.Contains(err.Error(), "Invalid") {
			t.Fatalf("error = %v", err)
		}
		// The health check must not get around the cache: Viewers can run it.
		if err := ts.Fresh(context.Background()); err == nil {
			t.Fatal("Fresh succeeded")
		}
	}
	if logins.Load() != 1 {
		t.Errorf("%d logins with a wrong password, want 1", logins.Load())
	}
	ts.expire()
	_, _ = ts.Get(context.Background())
	if logins.Load() != 2 {
		t.Errorf("%d logins after the failure expired, want 2", logins.Load())
	}
}

func TestTokenSource_FreshIgnoresCachedToken(t *testing.T) {
	ok := true
	ts, logins := loginServer(t, func(w http.ResponseWriter, r *http.Request) {
		if !ok {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"Token":"t"}`))
	})
	mustGet(t, ts)
	ok = false
	if err := ts.Fresh(context.Background()); err == nil || logins.Load() != 2 {
		t.Errorf("Fresh = %v after %d logins, want an error from a second login", err, logins.Load())
	}
	// Running panels keep the token they have.
	if tok := mustGet(t, ts); tok != "t" {
		t.Errorf("cached token lost: %q", tok)
	}
}

func TestTokenSource_RenewKeepsNewerToken(t *testing.T) {
	var n atomic.Int64
	ts, logins := loginServer(t, func(w http.ResponseWriter, r *http.Request) { _, _ = fmt.Fprintf(w, `{"Token":"t%d"}`, n.Add(1)) })
	mustGet(t, ts)
	if ok, err := ts.Renew(context.Background(), "old"); !ok || err != nil || logins.Load() != 1 {
		t.Errorf("a late 401 for an old token: renewed %v, %v, %d logins", ok, err, logins.Load())
	}
	if tok, _ := ts.cached(); tok != "t1" {
		t.Errorf("a late 401 for an old token replaced the new one by %q", tok)
	}
	if ok, err := ts.Renew(context.Background(), "t1"); !ok || err != nil {
		t.Errorf("Renew: %v, %v", ok, err)
	}
	if tok, _ := ts.cached(); tok != "t2" {
		t.Errorf("token after Renew: %q, want t2", tok)
	}
}

// The other APIs may still accept the old token.
func TestTokenSource_FailedRenewKeepsTheToken(t *testing.T) {
	ok := true
	ts, logins := loginServer(t, func(w http.ResponseWriter, r *http.Request) {
		if !ok {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"Token":"t"}`))
	})
	mustGet(t, ts)
	ok = false
	for range 3 {
		if renewed, err := ts.Renew(context.Background(), "t"); renewed || err == nil || !strings.Contains(err.Error(), "check the user name and password") {
			t.Errorf("Renew: %v, %v", renewed, err)
		}
	}
	if tok := mustGet(t, ts); tok != "t" || logins.Load() != 2 {
		t.Errorf("token %q after %d logins, want t after 2", tok, logins.Load())
	}
}

func TestTokenSource_NoCredentials(t *testing.T) {
	ts, logins := loginServer(t, func(w http.ResponseWriter, r *http.Request) {})
	ts.settings.Password = ""
	_, err := ts.Get(context.Background())
	if err == nil || !strings.Contains(err.Error(), "no username/password provided") || logins.Load() != 0 {
		t.Errorf("error = %v after %d logins", err, logins.Load())
	}
}

func TestTokenSource_NoTokenInAnswer(t *testing.T) {
	for _, body := range []string{`{"status":"ok"}`, `<html>login</html>`, ``, `{"Token":5}`} {
		ts, _ := loginServer(t, func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(body)) })
		if _, err := ts.Get(context.Background()); err == nil || !strings.Contains(err.Error(), "without a token") {
			t.Errorf("body %q: error = %v", body, err)
		}
	}
}

// TestParseMaxAge verifies Cache-Control max-age parsing.
func TestParseMaxAge(t *testing.T) {
	tests := []struct {
		input    string
		expected int64
		ok       bool
	}{
		{"max-age=3600", 3600, true},
		{"public, max-age=7200", 7200, true},
		{"max-age=1800, must-revalidate", 1800, true},
		{"no-cache", 0, false},
		{"max-age=invalid", 0, false},
		{"", 0, false},
	}

	for _, tt := range tests {
		got, ok := parseMaxAge(tt.input)
		if got != tt.expected || ok != tt.ok {
			t.Errorf("parseMaxAge(%q) = (%d, %v), want (%d, %v)",
				tt.input, got, ok, tt.expected, tt.ok)
		}
	}
}
