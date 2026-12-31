package backend

// Login findings of the review of 1.4.0: rejected tokens (R3), logins that were
// never sent (R4) and the health check (R6).

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
)

func sourceOf(t *testing.T, ds *Datasource, pc backend.PluginContext) *tokenSource {
	t.Helper()
	inst, err := ds.instance(context.Background(), pc)
	if err != nil {
		t.Fatal(err)
	}
	return inst.client.tokens
}

// passTime makes everything that the token source remembers d older.
func (ts *tokenSource) passTime(d time.Duration) {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	for _, p := range []*time.Time{&ts.expiresAt, &ts.failedUntil, &ts.renewedAt, &ts.checkedAt} {
		if !p.IsZero() {
			*p = p.Add(-d)
		}
	}
	for api, r := range ts.rejected {
		r.until = r.until.Add(-d)
		ts.rejected[api] = r
	}
}

// Every API refuses every token. Whatever users do, there is at most one login in
// 30 seconds, after the first login and the one that renews its token.
func TestSec_R3_RejectedTokenLoginsAreBounded(t *testing.T) {
	f := newFakeCC(t)
	for _, ep := range []fakeEndpoint{epIssues, epSites, epSiteHealthV1, epSiteHealthSummaries} {
		f.SetStatus(ep, http.StatusUnauthorized)
	}
	ds, pc := NewDatasource(), f.pluginContext("u")
	everything := func() {
		for range 5 {
			for name, call := range callPaths {
				if err := call(ds, pc); err == nil || !strings.Contains(err.Error(), "401 Unauthorized") {
					t.Errorf("%s: error %v", name, err)
				}
			}
			if h := health(t, ds, pc); h.Status != backend.HealthStatusError {
				t.Errorf("health: %s", h.Message)
			}
		}
	}
	if err := queryErr(ds, pc, `{}`); err == nil {
		t.Fatal("no error")
	}
	everything()
	if n := len(f.Requests(epToken)); n != 2 {
		t.Errorf("%d logins at the start, want 2", n)
	}
	for i := range 4 {
		before := len(f.Requests(epToken))
		sourceOf(t, ds, pc).passTime(failureCacheTime + time.Second)
		everything()
		if n := len(f.Requests(epToken)) - before; n != 1 {
			t.Errorf("period %d: %d logins, want 1", i, n)
		}
	}
}

// One API refuses the token for a long time, with a panel that keeps asking. The
// others never notice, and a token that is revoked meanwhile is still renewed.
func TestSec_R3_OneRejectingAPIDoesNotAffectOthers(t *testing.T) {
	for _, broken := range []struct {
		ep    fakeEndpoint
		query string
	}{{epSiteHealthV1, `{"queryType":"siteHealth"}`}, {epSiteHealthSummaries, `{"queryType":"siteHealth","siteType":"floor"}`}, {epSites, `{"siteName":["Wien"]}`}} {
		f := newFakeCC(t)
		f.SetStatus(broken.ep, http.StatusUnauthorized)
		ds, pc := NewDatasource(), f.pluginContext("u")
		for i := range 5 {
			if err := queryErr(ds, pc, broken.query); err == nil || !strings.Contains(err.Error(), "401 Unauthorized") {
				t.Errorf("%s, round %d: error %v", broken.ep, i, err)
			}
			if err := queryErr(ds, pc, `{}`); err != nil {
				t.Errorf("%s, round %d: issues query fails: %v", broken.ep, i, err)
			}
			if h := health(t, ds, pc); h.Status != backend.HealthStatusOk {
				t.Errorf("%s, round %d: Save & test fails: %s", broken.ep, i, h.Message)
			}
			sourceOf(t, ds, pc).passTime(failureCacheTime + time.Second)
		}
		f.RevokeTokens()
		if err := queryErr(ds, pc, `{}`); err != nil {
			t.Errorf("%s: revoked token is not renewed: %v", broken.ep, err)
		}
	}
}

// The error of one API must name that API, and end when the API works again.
func TestSec_R3_RejectionEnds(t *testing.T) {
	f := newFakeCC(t)
	f.SetStatus(epIssues, http.StatusUnauthorized)
	ds, pc := NewDatasource(), f.pluginContext("u")
	if err := queryErr(ds, pc, `{}`); err == nil || !strings.Contains(err.Error(), "assurance issues API returned 401") {
		t.Errorf("error %v", err)
	}
	f.SetStatus(epIssues, 0)
	sourceOf(t, ds, pc).passTime(failureCacheTime + time.Second)
	if err := queryErr(ds, pc, `{}`); err != nil {
		t.Errorf("30 seconds later: %v", err)
	}
}

// All request slots are taken by slow requests: a login must not wait for one.
func TestSec_R4_LoginNeedsNoSlot(t *testing.T) {
	f := newFakeCC(t)
	ds, pc := NewDatasource(), f.pluginContext("u")
	inst, err := ds.instance(context.Background(), pc)
	if err != nil {
		t.Fatal(err)
	}
	for range maxConcurrentRequests {
		inst.client.up.slots <- struct{}{}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if tok, err := inst.client.tokens.Get(ctx); err != nil || tok == "" {
		t.Errorf("login while all slots are taken: %q, %v", tok, err)
	}
}

// Nothing was sent, so there is nothing to remember: neither for the login nor for
// the site list.
func TestSec_R4_FailureWithoutARequestIsNotCached(t *testing.T) {
	var up atomic.Bool
	f := newFakeCC(t)
	ds, pc := NewDatasource(), f.pluginContext("u")
	inst, err := ds.instance(context.Background(), pc)
	if err != nil {
		t.Fatal(err)
	}
	transport := inst.client.up.http.Transport
	inst.client.up.http.Transport = roundTripper(func(r *http.Request) (*http.Response, error) {
		if !up.Load() {
			return nil, fmt.Errorf("connection refused")
		}
		return transport.RoundTrip(r)
	})
	for range 2 {
		if err := queryErr(ds, pc, `{"siteName":["Wien"]}`); err == nil {
			t.Fatal("no error")
		}
	}
	up.Store(true)
	if err := queryErr(ds, pc, `{"siteName":["Wien"]}`); err != nil {
		t.Errorf("the server is back: %v", err)
	}

	// The site list waits for a slot until its time is over.
	ds, pc = NewDatasource(), f.pluginContext("v")
	if inst, err = ds.instance(context.Background(), pc); err != nil {
		t.Fatal(err)
	}
	for range maxConcurrentRequests {
		inst.client.up.slots <- struct{}{}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if err := inst.sites.load(ctx); err == nil {
		t.Fatal("no error")
	}
	for range maxConcurrentRequests {
		<-inst.client.up.slots
	}
	if err := resourceErr(ds, pc, "sites"); err != nil {
		t.Errorf("a slot is free again: %v", err)
	}
}

type roundTripper func(*http.Request) (*http.Response, error)

func (f roundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// Viewers can call the health check.
func TestSec_R6_HealthChecksShareALogin(t *testing.T) {
	f := newFakeCC(t)
	ds, pc := NewDatasource(), f.pluginContext("u")
	logins := func() int { return len(f.Requests(epToken)) }
	check := func(pc backend.PluginContext, want backend.HealthStatus) {
		t.Helper()
		if h := health(t, ds, pc); h.Status != want {
			t.Errorf("health: %s", h.Message)
		}
	}
	for range 30 {
		check(pc, backend.HealthStatusOk)
	}
	if n := logins(); n != 1 {
		t.Errorf("30 health checks: %d logins, want 1", n)
	}
	sourceOf(t, ds, pc).passTime(healthLoginInterval + time.Second)
	check(pc, backend.HealthStatusOk)
	if n := logins(); n != 2 {
		t.Errorf("10 seconds later: %d logins, want 2", n)
	}

	// Also if the check fails after the login.
	f.SetStatus(epIssues, http.StatusForbidden)
	for range 10 {
		check(pc, backend.HealthStatusError)
	}
	if n := logins(); n != 2 {
		t.Errorf("failing checks: %d logins, want 2", n)
	}
	f.SetStatus(epIssues, 0)

	// A settings change logs in at once.
	changed := f.pluginContext("u")
	changed.DataSourceInstanceSettings.DecryptedSecureJSONData["password"] = "wrong"
	check(changed, backend.HealthStatusError)
	if n := logins(); n != 3 {
		t.Errorf("changed password: %d logins, want 3", n)
	}
}
