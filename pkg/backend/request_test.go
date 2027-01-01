package backend

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
)

// callPaths are all ways in which a user can cause Catalyst Center requests.
var callPaths = map[string]func(ds *Datasource, pc backend.PluginContext) error{
	"issues query": func(ds *Datasource, pc backend.PluginContext) error { return queryErr(ds, pc, `{}`) },
	"site health query": func(ds *Datasource, pc backend.PluginContext) error {
		return queryErr(ds, pc, `{"queryType":"siteHealth"}`)
	},
	"site health summaries query": func(ds *Datasource, pc backend.PluginContext) error {
		return queryErr(ds, pc, `{"queryType":"siteHealth","siteType":"floor"}`)
	},
	"sites resource":  func(ds *Datasource, pc backend.PluginContext) error { return resourceErr(ds, pc, "sites") },
	"issues resource": func(ds *Datasource, pc backend.PluginContext) error { return resourceErr(ds, pc, "issues") },
}

func queryErr(ds *Datasource, pc backend.PluginContext, q string) error {
	return secQuery(context.Background(), ds, pc, q).Error
}

func resourceErr(ds *Datasource, pc backend.PluginContext, path string) error {
	if r := secResource(context.Background(), ds, pc, "GET", path, path); r.Status != http.StatusOK {
		return fmt.Errorf("%d %s", r.Status, r.Body)
	}
	return nil
}

func health(t *testing.T, ds *Datasource, pc backend.PluginContext) *backend.CheckHealthResult {
	t.Helper()
	res, err := ds.CheckHealth(context.Background(), &backend.CheckHealthRequest{PluginContext: pc})
	if err != nil {
		t.Fatal(err)
	}
	return res
}

// ---- token handling ----

func TestRevokedToken_OneNewLoginPerCall(t *testing.T) {
	for name, call := range callPaths {
		f := newFakeCC(t)
		ds, pc := NewDatasource(), noCache(f.pluginContext("u"))
		if err := queryErr(ds, pc, `{}`); err != nil {
			t.Fatal(err)
		}
		f.RevokeTokens()
		if err := call(ds, pc); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if n := len(f.Requests(epToken)); n != 2 {
			t.Errorf("%s: %d logins, want 2", name, n)
		}
	}
}

// A 403 is a missing permission. A new login does not help.
func TestForbidden_NoNewLogin(t *testing.T) {
	f := newFakeCC(t)
	f.SetStatus(epIssues, http.StatusForbidden)
	ds, pc := NewDatasource(), f.pluginContext("u")
	for range 3 {
		if err := queryErr(ds, pc, `{}`); err == nil || !strings.Contains(err.Error(), "assurance issues API returned 403 Forbidden") {
			t.Errorf("error = %v", err)
		}
	}
	if logins, issues := len(f.Requests(epToken)), len(f.Requests(epIssues)); logins != 1 || issues != 3 {
		t.Errorf("%d logins and %d requests, want 1 and 3", logins, issues)
	}
}

// A system that rejects every token must not cause a login per query.
func TestTokenAlwaysRejected_LoginsAreBounded(t *testing.T) {
	f := newFakeCC(t)
	f.SetStatus(epIssues, http.StatusUnauthorized)
	ds, pc := NewDatasource(), f.pluginContext("u")
	for range 10 {
		if err := queryErr(ds, pc, `{}`); err == nil {
			t.Fatal("expected an error")
		}
	}
	if n := len(f.Requests(epToken)); n != 2 {
		t.Errorf("%d logins, want 2", n)
	}
}

func TestManualToken_RejectedOnce(t *testing.T) {
	f := newFakeCC(t)
	pc := f.pluginContext("u")
	pc.DataSourceInstanceSettings.DecryptedSecureJSONData = map[string]string{"apiToken": "expired", "username": "admin", "password": "secret"}
	err := queryErr(NewDatasource(), pc, `{}`)
	if err == nil || !strings.Contains(err.Error(), "API token was rejected or has expired") {
		t.Errorf("error = %v", err)
	}
	if logins, issues := len(f.Requests(epToken)), len(f.Requests(epIssues)); logins != 0 || issues != 1 {
		t.Errorf("%d logins and %d requests, want 0 and 1", logins, issues)
	}
}

// ---- rate limit ----

func TestRateLimit(t *testing.T) {
	cases := []struct {
		name, retryAfter string
		limited          int
		wantErr          string // "" = success
		requests         int
	}{
		{"short wait, then success", "1", 1, "", 2},
		{"no wait", "0", 1, "", 2},
		{"only one retry", "0", 2, "429 Too Many Requests", 2},
		{"long wait", "60", 1, "rate limit reached, try again in 60 seconds", 1},
		{"no header", "", 1, "rate limit reached", 1},
		{"unknown header", "soon", 1, "rate limit reached", 1},
	}
	for _, c := range cases {
		f := newFakeCC(t)
		f.RateLimit(epIssues, c.limited, c.retryAfter)
		err := queryErr(NewDatasource(), f.pluginContext("u"), `{}`)
		if (c.wantErr == "") != (err == nil) || err != nil && !strings.Contains(err.Error(), c.wantErr) {
			t.Errorf("%s: error = %v, want %q", c.name, err, c.wantErr)
		}
		if n := len(f.Requests(epIssues)); n != c.requests {
			t.Errorf("%s: %d requests, want %d", c.name, n, c.requests)
		}
	}
}

func TestRateLimit_DoesNotWaitPastTheDeadline(t *testing.T) {
	f := newFakeCC(t)
	f.RateLimit(epIssues, 1, "5")
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	start := time.Now()
	err := secQuery(ctx, NewDatasource(), f.pluginContext("u"), `{}`).Error
	if err == nil || !strings.Contains(err.Error(), "rate limit reached") || time.Since(start) > 900*time.Millisecond {
		t.Errorf("error = %v after %v, want the rate limit error at once", err, time.Since(start))
	}
}

func TestRetryAfter(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	for in, want := range map[string]time.Duration{
		"7":                             7 * time.Second,
		"Fri, 02 Jan 2026 03:04:15 GMT": 10 * time.Second,
		"Fri, 02 Jan 2026 03:04:00 GMT": 0,
	} {
		if d, ok := retryAfter(http.Header{"Retry-After": {in}}, now); !ok || d != want {
			t.Errorf("%q: %v, %v; want %v", in, d, ok, want)
		}
	}
	if _, ok := retryAfter(http.Header{"Retry-After": {"-1"}}, now); ok {
		t.Error("a negative value was accepted")
	}
}

// ---- answers that are not API data ----

// Catalyst Center answers unknown paths with 200 and HTML. That must not look
// like "no issues" or a passed check.
func TestHTMLAnswerIsAnError(t *testing.T) {
	for name, call := range callPaths {
		f := newFakeCC(t)
		for _, ep := range []fakeEndpoint{epIssues, epSites, epSiteHealthV1, epSiteHealthSummaries} {
			f.SetHTML(ep, true)
		}
		if err := call(NewDatasource(), f.pluginContext("u")); err == nil || !strings.Contains(err.Error(), "something else than API data") {
			t.Errorf("%s: error = %v", name, err)
		}
	}
	f := newFakeCC(t)
	f.SetHTML(epIssues, true)
	if h := health(t, NewDatasource(), f.pluginContext("u")); h.Status != backend.HealthStatusError || !strings.Contains(h.Message, "check the base URL") {
		t.Errorf("health check: %v %s", h.Status, h.Message)
	}

	// The case found on the real system: a wrong prefix in the base URL.
	pc := secPC(1, 1, "u", f.srv.URL+"/foo/dna", false, map[string]string{"apiToken": "garbage"})
	if h := health(t, NewDatasource(), pc); h.Status != backend.HealthStatusError {
		t.Errorf("health check with a wrong prefix: %v %s", h.Status, h.Message)
	}
	if err := queryErr(NewDatasource(), pc, `{}`); err == nil {
		t.Error("query with a wrong prefix: no error")
	}
}

func TestDecodeList(t *testing.T) {
	for body, want := range map[string]int{ // -1: error
		`{"response":[{"issueId":"1"},{"issueId":"2"}]}`: 2,
		`[{"issueId":"1"}]`:                      1,
		"  \n[{}] ":                              1,
		`{"response":[]}`:                        0,
		`{"response":null}`:                      0,
		`[]`:                                     0,
		`{}`:                                     -1,
		`{"message":"Unauthorized"}`:             -1,
		`{"response":{"errorCode":"NCND10307"}}`: -1,
		`{"response":"x"}`:                       -1,
		`<html></html>`:                          -1,
		``:                                       -1,
		`null`:                                   -1,
		`"text"`:                                 -1,
		`{"response":[{"issueId":"1"}`:           -1,
	} {
		list, err := decodeList(apiIssues, &response{status: 200, body: []byte(body)}, 10, fieldDecoder())
		if (want < 0) != (err != nil) || want >= 0 && len(list.items) != want {
			t.Errorf("%q: %d items, %v; want %d", body, len(list.items), err, want)
		}
	}
}

// ---- error texts ----

// Bodies recorded on a real system.
func TestNumericErrorCode(t *testing.T) {
	for body, want := range map[string]string{
		`{"response":[{"errorCode":2007,"message":"Time range (1764088847516, 1798648847516) exceeds 180 days.","detail":null}],"version":"1.0"}`: "2007",
		`{"response":{"errorCode":"NCND10307","message":"NCND10307: ...","href":"/dna/intent/api/v1/sites"},"version":"1.0"}`:                     "",
		`{"response":[{"errorCode":"1005"}]}`:   "1005",
		`{"response":[{"errorCode":12345678}]}`: "", // no known code is that long
		`{"response":[{"errorCode":-1}]}`:       "",
		`{"response":[{"errorCode":"0x1f"}]}`:   "",
		`{"response":[{}]}`:                     "",
		`{"response":[]}`:                       "",
		`{"message":"Bad token; invalid JSON"}`: "",
		`Http Error Code:404`:                   "",
		``:                                      "",
	} {
		if got := numericErrorCode([]byte(body)); got != want {
			t.Errorf("%s: %q, want %q", body, got, want)
		}
	}
}

func TestErrorShowsNumericCodeOnly(t *testing.T) {
	f := newFakeCC(t)
	err := queryErr(NewDatasource(), f.pluginContext("u"), `{"networkDeviceIpAddress":"notanip"}`)
	if want := "assurance issues API returned 400 Bad Request (errorCode 2059)"; err == nil || err.Error() != want {
		t.Errorf("error = %v, want %q", err, want)
	}
}

func TestRangeOver180Days(t *testing.T) {
	f := newFakeCC(t)
	run := func(days int) error {
		to := time.UnixMilli(fakeIssueTime)
		r, err := NewDatasource().QueryData(context.Background(), &backend.QueryDataRequest{PluginContext: f.pluginContext("u"), Queries: []backend.DataQuery{{
			RefID: "A", JSON: []byte(`{}`), TimeRange: backend.TimeRange{From: to.Add(-time.Duration(days) * 24 * time.Hour), To: to}}}})
		if err != nil {
			t.Fatal(err)
		}
		return r.Responses["A"].Error
	}
	if err := run(180); err != nil {
		t.Errorf("180 days: %v", err)
	}
	err := run(181)
	if err == nil || !strings.Contains(err.Error(), "longer than 180 days") || strings.Contains(err.Error(), "exceeds") {
		t.Errorf("181 days: %v", err)
	}
	r := secResource(context.Background(), NewDatasource(), f.pluginContext("u"), "GET", "issues", fmt.Sprintf("issues?startTime=1&endTime=%d", fakeIssueTime))
	if r.Status != http.StatusBadGateway || !strings.Contains(string(r.Body), "longer than 180 days") {
		t.Errorf("resource: %d %s", r.Status, r.Body)
	}
}

func TestExcerpt(t *testing.T) {
	long := strings.Repeat("ö", 300)
	if got := excerpt(long); got != strings.Repeat("ö", maxLogExcerpt) {
		t.Errorf("not cut to %d characters: %d bytes", maxLogExcerpt, len(got))
	}
	jwt := strings.Repeat("J", 898)
	if got := excerpt(strings.Repeat(jwt+" ", 200), jwt); strings.Contains(got, "J") {
		t.Errorf("token in the excerpt: %q", got)
	}
}

// ---- limits ----

func TestIssues_NewestFirstInOneSeriesForAllSites(t *testing.T) {
	f := newFakeCC(t)
	a, b, c := f.Sites[3], f.Sites[6], f.Sites[5]
	f.Issues = nil
	f.addIssues(150, a)
	f.addIssues(10, b) // newer than those of a
	dr := f.runQuery(t, NewDatasource(), "u", map[string]any{"limit": 50, "siteId": []string{a.ID, b.ID, c.ID, a.ID, " " + b.ID}})
	if dr.Error != nil || frameRows(dr) != 50 {
		t.Fatalf("rows = %d, error = %v", frameRows(dr), dr.Error)
	}
	reqs := f.Requests(epIssues)
	if len(reqs) != 2 {
		t.Errorf("%d requests, want 2 pages", len(reqs))
	}
	for _, r := range reqs {
		if len(r.Query["siteHierarchyId"]) != 3 || r.Query.Get("sortBy") != "mostRecentOccurredTime" || r.Query.Get("order") != "desc" {
			t.Errorf("request %v", r.Query)
		}
	}
	if ids := fieldValues(t, dr, "Issue ID"); ids[0] != fakeUUID(1160) || ids[10] != fakeUUID(1150) {
		t.Errorf("not sorted by time: first %v, eleventh %v", ids[0], ids[10])
	}
}

func TestIssueLimit(t *testing.T) {
	cases := []struct {
		query  string
		issues int
		rows   int
		notice string
	}{
		{`{}`, 250, 100, "default limit"},
		{`{}`, 20, 20, ""},
		{`{"limit":0}`, 250, 100, "default limit"},
		{`{"limit":-5}`, 250, 100, "default limit"},
		{`{"limit":30}`, 250, 30, ""}, // the user chose it
		{`{"limit":5000}`, 1100, 1000, "maximum per query"},
		{`{"limit":5000}`, 250, 250, ""}, // nothing was cut
	}
	for _, c := range cases {
		f := newFakeCC(t)
		f.Issues = nil
		f.addIssues(c.issues, f.Sites[3])
		dr := secQuery(context.Background(), NewDatasource(), f.pluginContext("u"), c.query)
		if dr.Error != nil || frameRows(dr) != c.rows {
			t.Errorf("%s with %d issues: %d rows, %v; want %d", c.query, c.issues, frameRows(dr), dr.Error, c.rows)
			continue
		}
		if c.notice == "" && dr.Frames[0].Meta != nil {
			t.Errorf("%s with %d issues: unexpected notices %v", c.query, c.issues, dr.Frames[0].Meta.Notices)
		}
		if c.notice != "" && !frameHasNotice(dr, c.notice) {
			t.Errorf("%s with %d issues: no notice %q", c.query, c.issues, c.notice)
		}
	}
}

func TestQueryValidation(t *testing.T) {
	list := func(n int) string {
		var ids []string
		for i := range n {
			ids = append(ids, fmt.Sprintf(`"s%d"`, i))
		}
		return "[" + strings.Join(ids, ",") + "]"
	}
	for q, want := range map[string]string{
		`{"siteId":` + list(50) + `}`:                                "",
		`{"siteId":` + list(51) + `}`:                                "selects 51 sites, the maximum is 50",
		`{"queryType":"siteHealth","siteId":` + list(51) + `}`:       "selects 51 sites",
		`{"queryType":"siteHealth","siteName":` + list(51) + `}`:     "selects 51 site names",
		`{"queryType":"siteHealth","metrics":` + list(201) + `}`:     "selects 201 metrics",
		`{"issueName":"` + strings.Repeat("x", 513) + `"}`:           "too long",
		`{"deviceId":"` + strings.Repeat("x", 513) + `"}`:            "too long",
		`{"siteId":["` + strings.Repeat("x", 513) + `"]}`:            "too long",
		`{"priority":["P1","p1","P1"],"status":["ACTIVE","active"]}`: "",
	} {
		f := newFakeCC(t)
		err := queryErr(NewDatasource(), f.pluginContext("u"), q)
		if (want == "") != (err == nil) || err != nil && !strings.Contains(err.Error(), want) {
			t.Errorf("%.60s: error = %v, want %q", q, err, want)
		}
		if want != "" && f.total() != 0 {
			t.Errorf("%.60s: %d upstream requests for an invalid query", q, f.total())
		}
		for _, r := range f.Requests(epIssues) {
			if len(r.Query["priority"]) > 1 || len(r.Query["status"]) > 1 {
				t.Errorf("repeated values sent: %v", r.Query)
			}
		}
	}
}

func TestConcurrentRequestsAreLimited(t *testing.T) {
	var now, peak atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := now.Add(1)
		for p := peak.Load(); n > p && !peak.CompareAndSwap(p, n); p = peak.Load() {
		}
		time.Sleep(20 * time.Millisecond)
		now.Add(-1)
		fmt.Fprint(w, `{"response":[]}`)
	}))
	defer srv.Close()
	ds, pc := NewDatasource(), noCache(secPC(1, 1, "u", srv.URL, false, map[string]string{"apiToken": "t"}))
	var wg sync.WaitGroup
	for range 30 {
		wg.Go(func() { _ = queryErr(ds, pc, `{}`) })
	}
	wg.Wait()
	if peak.Load() != maxConcurrentRequests {
		t.Errorf("up to %d requests at once, want %d", peak.Load(), maxConcurrentRequests)
	}
}

// Pages of a server that ignores the limit, and that never ends.
func TestPagingIsBounded(t *testing.T) {
	var n, summaries atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n.Add(1)
		if strings.HasSuffix(r.URL.Path, "/siteHealthSummaries") {
			summaries.Add(1)
		}
		items := make([]string, 600)
		for i := range items {
			items[i] = fmt.Sprintf(`{"id":"%d-%d","siteId":"%d-%d","name":"S","siteHierarchy":"S"}`, n.Load(), i, n.Load(), i)
		}
		fmt.Fprint(w, `{"response":[`+strings.Join(items, ",")+`]}`)
	}))
	defer srv.Close()
	pc := secPC(1, 1, "u", srv.URL, false, map[string]string{"apiToken": "t"})
	dr := secQuery(context.Background(), NewDatasource(), pc, `{"queryType":"siteHealth","siteType":"AREA"}`)
	if n.Load() != maxListPages || frameRows(dr) != maxListPages*siteHealthPageSize || !frameHasNotice(dr, "not complete") {
		t.Errorf("site health: %d requests, %d rows, error %v", n.Load(), frameRows(dr), dr.Error)
	}
	n.Store(0)
	dr = secQuery(context.Background(), NewDatasource(), pc, `{"queryType":"siteHealth","metrics":["issueCount"]}`)
	// The site list never ends either, until its limit. An incomplete result would be a
	// wrong number for an alert rule, so it is an error.
	if summaries.Load() != maxSummaryPages+1 || n.Load() > maxListPages+maxSummaryPages+1 || dr.Error == nil || !strings.Contains(dr.Error.Error(), "more than 800 sites") || len(dr.Frames) > 0 {
		t.Errorf("site health summaries: %d requests, %d rows, error %v", n.Load(), frameRows(dr), dr.Error)
	}
	n.Store(0)
	dr = secQuery(context.Background(), NewDatasource(), pc, `{"limit":60}`)
	if n.Load() > 4 || frameRows(dr) != 60 {
		t.Errorf("issues: %d requests, %d rows, error %v", n.Load(), frameRows(dr), dr.Error)
	}
}

// ---- site list ----

func TestSiteList_FailureIsCachedAndOldListKept(t *testing.T) {
	f := newFakeCC(t)
	ds, pc := NewDatasource(), f.pluginContext("u")
	inst, err := ds.instance(context.Background(), pc)
	if err != nil {
		t.Fatal(err)
	}
	outdated := func() {
		inst.sites.mu.Lock()
		defer inst.sites.mu.Unlock()
		inst.sites.failedUntil = time.Time{}
		if !inst.sites.lastRefresh.IsZero() {
			inst.sites.lastRefresh = time.Now().Add(-time.Hour)
		}
	}

	f.SetStatus(epSites, http.StatusBadGateway)
	for range 5 {
		if err := resourceErr(ds, pc, "sites"); err == nil || !strings.Contains(err.Error(), "site list API returned 502") {
			t.Fatalf("error = %v", err)
		}
	}
	if n := len(f.Requests(epSites)); n != 3 { // page sizes 500, 100, 25
		t.Errorf("%d site requests for 5 calls, want 3", n)
	}

	f.SetStatus(epSites, 0)
	outdated()
	if err := resourceErr(ds, pc, "sites"); err != nil {
		t.Fatalf("after the failure expired: %v", err)
	}

	f.SetStatus(epSites, http.StatusInternalServerError)
	outdated()
	before := len(f.Requests(epSites))
	for range 3 {
		if err := resourceErr(ds, pc, "sites"); err != nil {
			t.Errorf("old list not used: %v", err)
		}
	}
	if n := len(f.Requests(epSites)) - before; n != 1 {
		t.Errorf("%d refresh attempts, want 1", n)
	}
}

func TestSiteList_ConcurrentCallersShareOneRequest(t *testing.T) {
	f := newFakeCC(t)
	ds, pc := NewDatasource(), f.pluginContext("u")
	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() {
			if err := resourceErr(ds, pc, "sites"); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if n := f.total(); n != 2 {
		t.Errorf("%d requests, want 1 login and 1 site list", n)
	}
}

// A caller stops waiting for a slow site list at its own deadline.
func TestSiteList_CallerDeadline(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-release
		fmt.Fprint(w, `{"response":[]}`)
	}))
	defer srv.Close()
	defer close(release)
	ds, pc := NewDatasource(), secPC(1, 1, "u", srv.URL, false, map[string]string{"apiToken": "t"})
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	r := secResource(ctx, ds, pc, "GET", "sites", "sites")
	if r.Status != http.StatusBadGateway || time.Since(start) > time.Second {
		t.Errorf("status %d after %v: %s", r.Status, time.Since(start), r.Body)
	}
}

// ---- site health ----

func TestSiteHealth_PartialAndCompleteFailure(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("siteType") != "AREA" {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		fmt.Fprint(w, `{"response":[{"siteId":"1","siteName":"Wien"}]}`)
	}))
	defer srv.Close()
	pc := secPC(1, 1, "u", srv.URL, false, map[string]string{"apiToken": "t"})
	dr := secQuery(context.Background(), NewDatasource(), pc, `{"queryType":"siteHealth"}`)
	if dr.Error != nil || frameRows(dr) != 1 || !frameHasNotice(dr, "Sites of type BUILDING are missing: site health API returned 500") {
		t.Errorf("one of two failed: %d rows, error %v", frameRows(dr), dr.Error)
	}
	if err := queryErr(NewDatasource(), pc, `{"queryType":"siteHealth","siteType":"BUILDING"}`); err == nil {
		t.Error("everything failed, but there is no error")
	}
}

// ---- instances ----

// Grafana stores the update time in seconds. A second edit in the same second
// must still take effect.
func TestInstance_ChangeWithinTheSameSecond(t *testing.T) {
	ds := NewDatasource()
	get := func(pc backend.PluginContext) *dsInstance {
		t.Helper()
		i, err := ds.instance(context.Background(), pc)
		if err != nil {
			t.Fatal(err)
		}
		return i
	}
	first := get(secPC(1, 1, "u", "https://cc", true, secCreds))
	if get(secPC(1, 1, "u", "https://cc", true, secCreds)) != first {
		t.Error("unchanged settings: a new instance was created")
	}
	second := get(secPC(1, 1, "u", "https://cc", false, secCreds))
	if second == first || second.Settings.InsecureSkipVerify {
		t.Error("TLS verification was turned on, but the old instance is still used")
	}
	if get(secPC(1, 1, "u", "https://cc", false, map[string]string{"apiToken": "t"})) == second {
		t.Error("changed credentials: the old instance is still used")
	}
}

func TestInstance_InvalidSettings(t *testing.T) {
	ds, pc := NewDatasource(), secPC(1, 1, "u", "ftp://cc", false, nil)
	r := secQuery(context.Background(), ds, pc, `{}`)
	if !errors.Is(r.Error, errBaseURLInvalid) || r.Status != backend.StatusBadRequest {
		t.Errorf("query: %v (status %d)", r.Error, r.Status)
	}
	if res := secResource(context.Background(), ds, pc, "GET", "sites", "sites"); res.Status != http.StatusBadRequest {
		t.Errorf("resource: status %d", res.Status)
	}
	if h := health(t, ds, pc); h.Status != backend.HealthStatusError || !strings.Contains(h.Message, "base URL is not valid") {
		t.Errorf("health: %s", h.Message)
	}
}

// ---- TLS, proxy, redirects ----

// tlsPC returns settings with the standard Grafana TLS fields.
func tlsPC(base string, jsonData map[string]any, ca string) backend.PluginContext {
	pc := secPC(1, 1, "u", base, false, map[string]string{"apiToken": "t", "tlsCACert": ca})
	jsonData["baseUrl"] = base
	pc.DataSourceInstanceSettings.JSONData, _ = json.Marshal(jsonData)
	return pc
}

// The certificate of httptest is valid for example.com and 127.0.0.1. Factory
// certificates of Catalyst Center are not valid for the public host name, so the
// server name must be configurable.
func TestTLS_PrivateCAAndServerName(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `{"response":[]}`) }))
	defer srv.Close()
	ca := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}))
	byName := strings.Replace(srv.URL, "127.0.0.1", "localhost", 1)
	for _, c := range []struct {
		name, base string
		json       map[string]any
		ca, want   string
	}{
		{"system roots", srv.URL, map[string]any{}, "", "unknown authority"},
		{"CA", srv.URL, map[string]any{"tlsAuthWithCACert": true}, ca, ""},
		{"CA, other host name", byName, map[string]any{"tlsAuthWithCACert": true}, ca, "not valid for this host name"},
		{"CA and server name", byName, map[string]any{"tlsAuthWithCACert": true, "serverName": "example.com"}, ca, ""},
		{"CA and wrong server name", srv.URL, map[string]any{"tlsAuthWithCACert": true, "serverName": "other.test"}, ca, "not valid for this host name"},
		{"CA stored, but option off", srv.URL, map[string]any{}, ca, "unknown authority"},
		{"skip verify", byName, map[string]any{"insecureSkipVerify": true}, "", ""},
		{"skip verify of the SDK is not used", srv.URL, map[string]any{"tlsSkipVerify": true}, "", "unknown authority"},
		{"CA is not PEM", srv.URL, map[string]any{"tlsAuthWithCACert": true}, "nonsense", "CA certificate is a PEM file"},
	} {
		err := queryErr(NewDatasource(), tlsPC(c.base, c.json, c.ca), `{}`)
		if (c.want == "") != (err == nil) || err != nil && !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: error = %v, want %q", c.name, err, c.want)
		}
	}
}

func TestHTTPClient_UsesProxyFromEnvironment(t *testing.T) {
	i, err := newInstance(context.Background(), *secPC(1, 1, "u", "https://cc", false, secCreds).DataSourceInstanceSettings)
	if err != nil {
		t.Fatal(err)
	}
	if i.(*dsInstance).transport.Proxy == nil {
		t.Error("the transport ignores HTTP_PROXY and HTTPS_PROXY")
	}
}

func TestCheckRedirect(t *testing.T) {
	for _, c := range []struct {
		from, to string
		ok       bool
	}{
		{"https://cc/a", "https://cc/b", true},
		{"https://cc/a", "https://CC:443/b", true},
		{"http://cc/a", "https://cc/a", true},
		{"http://cc:8080/a", "https://cc:8443/a", true},
		{"https://cc/a", "http://cc/a", false},
		{"https://cc/a", "https://cc:8443/a", false},
		{"https://cc/a", "https://cc.evil.example/a", false},
		{"http://cc/a", "https://evil.example/a", false},
		{"http://cc/a", "http://cc:81/a", false},
		{"https://cc/a", "ftp://cc/a", false},
	} {
		from, _ := http.NewRequest("GET", c.from, nil)
		to, _ := http.NewRequest("GET", c.to, nil)
		err := checkRedirect(to, []*http.Request{from})
		if (err == nil) != c.ok {
			t.Errorf("%s -> %s: %v, want allowed = %v", c.from, c.to, err, c.ok)
		}
	}
}

// http -> https on the same host keeps the token, and the way back is refused.
func TestRedirect_UpgradeWorksAndErrorNamesHostOnly(t *testing.T) {
	tlsSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Auth-Token") != "tok-1" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		fmt.Fprint(w, `{"response":[{"issueId":"1"}]}`)
	}))
	defer tlsSrv.Close()
	target := tlsSrv.URL
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target+r.URL.RequestURI(), http.StatusMovedPermanently)
	}))
	defer plain.Close()
	pc := secPC(1, 1, "u", plain.URL, true, map[string]string{"apiToken": "tok-1"})
	if dr := secQuery(context.Background(), NewDatasource(), pc, `{}`); dr.Error != nil || frameRows(dr) != 1 {
		t.Errorf("upgrade: %d rows, %v", frameRows(dr), dr.Error)
	}

	l := secCaptureLogs(t)
	target = "https://other.example/secret-path?token=x"
	err := queryErr(NewDatasource(), pc, `{}`)
	if err == nil || !strings.Contains(err.Error(), `redirects to another host`) || strings.Contains(err.Error(), "other.example") || strings.Contains(err.Error(), "secret-path") {
		t.Errorf("other host: %v", err)
	}
	if l.find("https://other.example") == "" || l.find("secret-path") != "" {
		t.Errorf("the log must name the target host and nothing more: %q", l.lines)
	}
}

func TestIssuesResourceParams(t *testing.T) {
	for raw, want := range map[string]string{
		"issues": "limit=25&offset=1",
		"issues?limit=5&offset=26&startTime=1&endTime=2": "endTime=2&limit=5&offset=26&startTime=1",
		"issues?limit=0&offset=0":                        "limit=1&offset=1",
		"issues?limit=9999&offset=99999999999":           "limit=25&offset=2147483647",
		"issues?limit=5&limit=6":                         "limit=5&offset=1",
		"issues?priority=P1&siteId=x":                    "limit=25&offset=1",
		"issues?limit=abc":                               "",
		"issues?limit=":                                  "",
		"issues?offset=1.5":                              "",
		"issues?startTime=2026-01-01":                    "",
		"issues?x=%zz":                                   "",
		"issues?a;b":                                     "",
	} {
		got, err := issuesResourceParams(raw)
		if want == "" {
			if err == nil {
				t.Errorf("%s: no error, got %v", raw, got)
			}
			continue
		}
		if err != nil || got.Encode() != want {
			t.Errorf("%s: %s, %v; want %s", raw, got.Encode(), err, want)
		}
	}
	f := newFakeCC(t)
	if r := secResource(context.Background(), NewDatasource(), f.pluginContext("u"), "GET", "issues", "issues?limit=abc"); r.Status != http.StatusBadRequest || f.total() != 0 {
		t.Errorf("parse error: status %d after %d requests, want 400 and none", r.Status, f.total())
	}
}

// Grafana would show an upstream 401 as "you are logged out".
func TestResource_UpstreamErrorsAre502(t *testing.T) {
	for _, status := range []int{400, 401, 403, 404, 500} {
		f := newFakeCC(t)
		f.SetStatus(epIssues, status)
		if r := secResource(context.Background(), NewDatasource(), f.pluginContext("u"), "GET", "issues", "issues"); r.Status != http.StatusBadGateway {
			t.Errorf("upstream %d: status %d, want 502", status, r.Status)
		}
	}
}

func TestHealth_WrongPasswordAfterGoodLogin(t *testing.T) {
	f := newFakeCC(t)
	ds, pc := NewDatasource(), f.pluginContext("u")
	if h := health(t, ds, pc); h.Status != backend.HealthStatusOk {
		t.Fatalf("health: %s", h.Message)
	}
	f.Password = "changed"
	sourceOf(t, ds, pc).passTime(healthLoginInterval + time.Second) // see TestSec_R6
	if h := health(t, ds, pc); h.Status != backend.HealthStatusError || !strings.Contains(h.Message, "check the user name and password") {
		t.Errorf("the check passes with a cached token: %s", h.Message)
	}
}
