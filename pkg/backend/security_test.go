package backend

// Security regression tests. They come from the security audit before 1.4.0;
//
// TestSec_* failed on the code before 1.4.0, TestSafe_* already passed there.
// The finding numbers (F1 to F9) are those of the audit.

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	log "github.com/grafana/grafana-plugin-sdk-go/backend/log"
	"github.com/grafana/grafana-plugin-sdk-go/data"
)

// ---- helpers ----

type secLogger struct {
	mu    sync.Mutex
	lines []string
}

func (l *secLogger) add(lvl, msg string, args ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lines = append(l.lines, lvl+" "+msg+" "+fmt.Sprint(args...))
}
func (l *secLogger) Debug(m string, a ...any)               { l.add("DEBUG", m, a...) }
func (l *secLogger) Info(m string, a ...any)                { l.add("INFO", m, a...) }
func (l *secLogger) Warn(m string, a ...any)                { l.add("WARN", m, a...) }
func (l *secLogger) Error(m string, a ...any)               { l.add("ERROR", m, a...) }
func (l *secLogger) With(...any) log.Logger                 { return l }
func (l *secLogger) Level() log.Level                       { return log.Debug }
func (l *secLogger) FromContext(context.Context) log.Logger { return l }
func (l *secLogger) find(s string) string {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, x := range l.lines {
		if strings.Contains(x, s) {
			return x
		}
	}
	return ""
}

func secCaptureLogs(t *testing.T) *secLogger {
	old := log.DefaultLogger
	l := &secLogger{}
	log.DefaultLogger = l
	t.Cleanup(func() { log.DefaultLogger = old })
	return l
}

func secPC(org int64, id int64, uid, base string, skip bool, secure map[string]string) backend.PluginContext {
	jd, _ := json.Marshal(map[string]any{"baseUrl": base, "insecureSkipVerify": skip, "allowInsecureHttp": true})
	return backend.PluginContext{OrgID: org, DataSourceInstanceSettings: &backend.DataSourceInstanceSettings{
		ID: id, UID: uid, JSONData: jd, DecryptedSecureJSONData: secure, Updated: time.Unix(id, 0)}}
}

var secCreds = map[string]string{"username": "svc", "password": "S3cretPw"}

func secQuery(ctx context.Context, ds *Datasource, pc backend.PluginContext, q string) backend.DataResponse {
	r, err := ds.QueryData(ctx, &backend.QueryDataRequest{PluginContext: pc,
		Queries: []backend.DataQuery{{RefID: "A", TimeRange: fakeTimeRange, JSON: []byte(q)}}})
	if err != nil {
		return backend.DataResponse{Error: err}
	}
	return r.Responses["A"]
}

func secResource(ctx context.Context, ds *Datasource, pc backend.PluginContext, method, path, rawURL string) *backend.CallResourceResponse {
	s := &mockResourceSender{}
	_ = ds.CallResource(ctx, &backend.CallResourceRequest{PluginContext: pc, Method: method, Path: path, URL: rawURL}, s)
	return s.resp
}

type seen struct {
	mu   sync.Mutex
	reqs []*http.Request
}

func (s *seen) add(r *http.Request) { s.mu.Lock(); s.reqs = append(s.reqs, r); s.mu.Unlock() }
func (s *seen) header(k string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range s.reqs {
		if v := r.Header.Get(k); v != "" {
			return v
		}
	}
	return ""
}

// secSink records everything it receives and answers like an empty Catalyst Center.
func secSink(t *testing.T) (*httptest.Server, *seen) {
	s := &seen{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.add(r)
		fmt.Fprint(w, `{"response":[]}`)
	}))
	t.Cleanup(srv.Close)
	return srv, s
}

// ---- F1: caches keyed by UID only ----

// Org 2 creates a datasource with org 1's UID, its own baseUrl and NO credentials.
func TestSec_F1_CrossOrgTokenTheft(t *testing.T) {
	cc := newFakeCC(t)
	evil, got := secSink(t)
	ds := NewDatasource()
	org1 := cc.pluginContext("shared-uid")
	org1.OrgID = 1
	org1.DataSourceInstanceSettings.ID = 1
	if dr := secQuery(context.Background(), ds, org1, `{"queryType":"assuranceIssues"}`); dr.Error != nil {
		t.Fatal(dr.Error)
	}
	org2 := secPC(2, 2, "shared-uid", evil.URL, false, nil)
	dr := secQuery(context.Background(), ds, org2, `{"queryType":"assuranceIssues"}`)
	if tok := got.header("X-Auth-Token"); tok != "" {
		t.Errorf("org 2's server received org 1's Catalyst Center token %q (query error: %v)", tok, dr.Error)
	}
}

func TestSec_F1_CrossOrgSiteData(t *testing.T) {
	cc := newFakeCC(t)
	ds := NewDatasource()
	org1 := cc.pluginContext("shared-uid")
	org1.OrgID = 1
	secResource(context.Background(), ds, org1, "GET", "sites", "sites")
	org2 := secPC(2, 2, "shared-uid", "http://127.0.0.1:1", false, nil)
	if r := secResource(context.Background(), ds, org2, "GET", "sites", "sites"); r.Status == 200 && strings.Contains(string(r.Body), "Wien") {
		t.Errorf("org 2 without credentials or a reachable server got org 1's site list (%d bytes)", len(r.Body))
	}
}

// ---- F2: settings change ----

func TestSec_F2_OldTokenSentToNewHost(t *testing.T) {
	cc := newFakeCC(t)
	newHost, got := secSink(t)
	ds := NewDatasource()
	secQuery(context.Background(), ds, cc.pluginContext("u"), `{}`)
	secQuery(context.Background(), ds, secPC(1, 1, "u", newHost.URL, false, map[string]string{"username": "x", "password": "y"}), `{}`)
	if tok := got.header("X-Auth-Token"); tok != "" {
		t.Errorf("token of the old Catalyst Center (%q) was sent to the new baseUrl", tok)
	}
}

func TestSec_F2_RemovedCredentialsKeepWorking(t *testing.T) {
	cc := newFakeCC(t)
	ds := NewDatasource()
	secQuery(context.Background(), ds, cc.pluginContext("u"), `{}`)
	dr := secQuery(context.Background(), ds, secPC(1, 1, "u", cc.URL(), false, nil), `{}`)
	if dr.Error == nil {
		t.Errorf("query still returns %d issues after the credentials were removed", frameRows(dr))
	}
}

// Turning "Skip TLS verification" off must stop unverified connections.
func TestSec_F2_SkipVerifyStaysOnAfterDisable(t *testing.T) {
	var basic atomic.Value
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if u, p, ok := r.BasicAuth(); ok {
			basic.Store(u + ":" + p)
			fmt.Fprint(w, `{"Token":"t"}`)
			return
		}
		fmt.Fprint(w, `{"response":[{"id":"1","name":"S"}]}`)
	}))
	defer srv.Close()
	ds := NewDatasource()
	secResource(context.Background(), ds, secPC(1, 1, "u", srv.URL, true, secCreds), "GET", "sites", "sites")
	// Same datasource ID and same update time: only the settings differ.
	basic.Store("")
	r := secResource(context.Background(), ds, secPC(1, 1, "u", srv.URL, false, secCreds), "GET", "sites", "sites")
	if r.Status == 200 || basic.Load() != "" {
		t.Errorf("insecureSkipVerify=false, but the untrusted certificate was accepted (status %d) and it received credentials %q", r.Status, basic.Load())
	}
}

// ---- F3: redirects ----

func secRedirector(t *testing.T, code int, target string, redirectToken bool) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/auth/token") && !redirectToken {
			fmt.Fprint(w, `{"Token":"cc-token"}`)
			return
		}
		http.Redirect(w, r, target+r.URL.Path, code)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestSec_F3_TokenFollowsRedirectToOtherHost(t *testing.T) {
	evil, got := secSink(t)
	target := strings.Replace(evil.URL, "127.0.0.1", "localhost", 1) // a different host name
	cc := secRedirector(t, http.StatusFound, target, false)
	secResource(context.Background(), NewDatasource(), secPC(1, 1, "u", cc.URL, false, secCreds), "GET", "issues", "issues")
	if tok := got.header("X-Auth-Token"); tok != "" {
		t.Errorf("X-Auth-Token %q followed a 302 from 127.0.0.1 to host %q", tok, got.reqs[0].Host)
	}
}

func TestSec_F3_TokenAndBasicAuthFollowDowngradeToHTTP(t *testing.T) {
	for _, code := range []int{302, 307} {
		plain, got := secSink(t)
		var target = plain.URL
		tlsSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, target+r.URL.Path, code)
		}))
		defer tlsSrv.Close()
		// skip-verify only because httptest has a self-signed certificate
		ds := NewDatasource()
		secResource(context.Background(), ds, secPC(1, 1, "u", tlsSrv.URL, true, secCreds), "GET", "issues", "issues")
		if a := got.header("Authorization"); a != "" {
			t.Errorf("code %d: Basic auth %q was sent in clear text after a redirect https -> http (same host name)", code, a)
		}
		secResource(context.Background(), NewDatasource(), secPC(1, 1, "u", tlsSrv.URL, true, map[string]string{"apiToken": "manual-token"}), "GET", "issues", "issues")
		if a := got.header("X-Auth-Token"); a != "" {
			t.Errorf("code %d: X-Auth-Token %q was sent in clear text after a redirect https -> http", code, a)
		}
	}
}

func TestSec_F3_RedirectReadsInternalService(t *testing.T) {
	internal := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "INTERNAL-ONLY "+r.URL.Path)
	}))
	defer internal.Close()
	cc := secRedirector(t, http.StatusFound, internal.URL+"/admin", false)
	r := secResource(context.Background(), NewDatasource(), secPC(1, 1, "u", cc.URL, false, secCreds), "GET", "issues", "issues")
	if strings.Contains(string(r.Body), "INTERNAL-ONLY") {
		t.Errorf("caller received the body of another service: %q", r.Body)
	}
}

// A redirect to another host name is not followed at all (ADR-0006), so nothing
// can reach it. Before 1.4.0 it was followed, without the Authorization header.
func TestSafe_BasicAuthNotSentToOtherHostName(t *testing.T) {
	for _, code := range []int{302, 307, 308} {
		evil, got := secSink(t)
		cc := secRedirector(t, code, strings.Replace(evil.URL, "127.0.0.1", "localhost", 1), true)
		secResource(context.Background(), NewDatasource(), secPC(1, 1, "u", cc.URL, false, secCreds), "GET", "issues", "issues")
		if len(got.reqs) != 0 {
			t.Errorf("code %d: a redirect to another host was followed", code)
		}
		if a := got.header("Authorization"); a != "" {
			t.Errorf("code %d: Authorization %q reached another host", code, a)
		}
	}
}

// ---- F4: a Viewer can exhaust the rate limit / memory ----

func TestSec_F4_UnboundedLimit(t *testing.T) {
	cc := newFakeCC(t)
	cc.addIssues(20000, cc.Sites[4])
	secQuery(context.Background(), NewDatasource(), cc.pluginContext("u"), `{"limit":9000000000000000000}`)
	if n := len(cc.Requests(epIssues)); n > 41 { // 1000 rows, the maximum of ADR-0007, need 40
		t.Errorf("one query with limit=9e18 caused %d upstream requests", n)
	}
}

func TestSec_F4_UnboundedSiteIDs(t *testing.T) {
	cc := newFakeCC(t)
	ids := strings.TrimSuffix(strings.Repeat(`"x",`, 2000), ",") // the same ID 2000 times
	secQuery(context.Background(), NewDatasource(), cc.pluginContext("u"), `{"limit":1,"siteId":[`+ids+`]}`)
	if n := len(cc.Requests(epIssues)); n != 1 {
		t.Errorf("one query with limit=1 and one repeated siteId caused %d upstream requests", n)
	}
}

func TestSec_F4_LoginStorm(t *testing.T) {
	cc := newFakeCC(t)
	pc := cc.pluginContext("u")
	pc.DataSourceInstanceSettings.DecryptedSecureJSONData["password"] = "wrong"
	var qs []backend.DataQuery
	for i := 0; i < 50; i++ {
		qs = append(qs, backend.DataQuery{RefID: fmt.Sprint(i), TimeRange: fakeTimeRange, JSON: []byte(`{}`)})
	}
	_, _ = NewDatasource().QueryData(context.Background(), &backend.QueryDataRequest{PluginContext: pc, Queries: qs})
	if n := len(cc.Requests(epToken)); n > 2 {
		t.Errorf("one request with 50 queries caused %d failed logins of the service account", n)
	}
}

func TestSec_F4_ConnectionLeak(t *testing.T) {
	var open atomic.Int64
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"Token":"t","response":[]}`)
	}))
	srv.Config.ConnState = func(_ net.Conn, s http.ConnState) {
		switch s {
		case http.StateNew:
			open.Add(1)
		case http.StateClosed:
			open.Add(-1)
		}
	}
	srv.Start()
	defer srv.Close()
	ds := NewDatasource()
	for i := 0; i < 200; i++ {
		secResource(context.Background(), ds, secPC(1, 1, "u", srv.URL, false, secCreds), "GET", "issues", "issues")
	}
	time.Sleep(200 * time.Millisecond)
	if n := open.Load(); n > 10 {
		t.Errorf("%d connections stay open after 200 finished sequential requests", n)
	}
}

// ---- F5: resource route ----

func TestSec_F5_UnknownParametersForwarded(t *testing.T) {
	cc := newFakeCC(t)
	secResource(context.Background(), NewDatasource(), cc.pluginContext("u"), "GET", "issues", "issues?view=all&attribute=x&evil=1&limit=5")
	for _, r := range cc.Requests(epIssues) {
		for _, k := range []string{"view", "attribute", "evil"} {
			if r.Query.Has(k) {
				t.Errorf("parameter %q was forwarded with the service account token", k)
			}
		}
	}
}

func TestSec_F5_PagingClampBypass(t *testing.T) {
	for _, raw := range []string{"limit=100000&x=%zz", "limit=100000&a;b"} {
		var got string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			got = r.URL.RawQuery
			fmt.Fprint(w, `{"response":[]}`)
		}))
		secResource(context.Background(), NewDatasource(), secPC(1, 1, "u", srv.URL, false, map[string]string{"apiToken": "t"}), "GET", "issues", "issues?"+raw)
		srv.Close()
		if strings.Contains(got, "limit=100000") {
			t.Errorf("clamp bypassed: upstream received raw query %q", got)
		}
	}
}

func TestSec_F5_AnyMethodAccepted(t *testing.T) {
	cc := newFakeCC(t)
	for _, m := range []string{"POST", "DELETE"} {
		if r := secResource(context.Background(), NewDatasource(), cc.pluginContext("u"), m, "issues", "issues"); r.Status != http.StatusMethodNotAllowed {
			t.Errorf("%s issues: status %d, want 405", m, r.Status)
		}
	}
}

func TestSafe_ResourcePathIsExactAndHostFixed(t *testing.T) {
	cc := newFakeCC(t)
	ds := NewDatasource()
	for _, p := range []string{"", "/issues", "issues/", "issues/../sites", "../issues", "issues%2f..", "ISSUES", "issues/x", "http://evil/"} {
		if r := secResource(context.Background(), ds, cc.pluginContext("u"), "GET", p, p); r.Status != 404 {
			t.Errorf("path %q: status %d", p, r.Status)
		}
	}
	for _, u := range []string{"http://evil.example/other?limit=1", "//evil.example/x?limit=1", "issues?limit=1#/../x", "../../system/api?limit=1"} {
		secResource(context.Background(), ds, cc.pluginContext("u"), "GET", "issues", u)
	}
	if n := len(cc.Requests(epIssues)); n != 4 {
		t.Errorf("want all 4 requests on the issues endpoint, got %d", n)
	}
}

// Query fields are URL-encoded: they cannot add or replace parameters.
func TestSafe_QueryFieldsCannotInjectParameters(t *testing.T) {
	inj := `x&limit=999&isGlobal=true#\r\nX-Evil: 1/../..?a=b`
	cc := newFakeCC(t)
	q := fmt.Sprintf(`{"macAddress":"%[1]s","networkDeviceId":"%[1]s","networkDeviceIpAddress":"%[1]s","issueName":"%[1]s","siteId":["%[1]s"],"priority":["%[1]s"],"status":["%[1]s"]}`, inj)
	secQuery(context.Background(), NewDatasource(), cc.pluginContext("u"), q)
	secQuery(context.Background(), NewDatasource(), cc.pluginContext("u"), fmt.Sprintf(`{"queryType":"siteHealth","metrics":["issueCount"],"siteId":["%[1]s"],"parentSiteId":"%[1]s"}`, inj))
	for _, r := range append(cc.Requests(epIssues), cc.Requests(epSiteHealthSummaries)...) {
		if r.Query.Has("isGlobal") || r.Query.Has("a") || r.Query.Get("limit") == "999" || r.Query.Has("priority") || r.Query.Has("status") {
			t.Errorf("injected: %v", r.Query)
		}
	}
	if len(cc.Requests(epIssues)) == 0 || len(cc.Requests(epSiteHealthSummaries)) == 0 {
		t.Fatal("no upstream request; test proves nothing")
	}
}

// ---- F6: hostile or broken upstream ----

func TestSec_F6_GzipBombIsReadCompletely(t *testing.T) {
	const size = 128 << 20
	var wire atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Encoding", "gzip")
		zw := gzip.NewWriter(writerFunc(func(p []byte) (int, error) { wire.Add(int64(len(p))); return w.Write(p) }))
		chunk := make([]byte, 1<<20)
		for i := 0; i < size>>20; i++ {
			_, _ = zw.Write(chunk)
		}
		_ = zw.Close()
	}))
	defer srv.Close()
	r := secResource(context.Background(), NewDatasource(), secPC(1, 1, "u", srv.URL, false, map[string]string{"apiToken": "t"}), "GET", "issues", "issues")
	if len(r.Body) >= size {
		t.Errorf("%d bytes on the wire became a %d byte body in memory; there is no size limit", wire.Load(), len(r.Body))
	}
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }

// A server that ignores offset keeps the site and site-health loops running forever.
func TestSec_F6_EndlessPagination(t *testing.T) {
	for name, call := range map[string]func(context.Context, *Datasource, backend.PluginContext){
		"sites": func(c context.Context, d *Datasource, p backend.PluginContext) {
			secResource(c, d, p, "GET", "sites", "sites")
		},
		"siteHealth": func(c context.Context, d *Datasource, p backend.PluginContext) {
			secQuery(c, d, p, `{"queryType":"siteHealth","siteType":"AREA"}`)
		},
	} {
		t.Run(name, func(t *testing.T) {
			var n atomic.Int64
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if name == "siteHealth" && strings.HasSuffix(r.URL.Path, "/sites") {
					fmt.Fprint(w, `{"response":[]}`)
					return
				}
				n.Add(1)
				var limit int
				fmt.Sscan(r.URL.Query().Get("limit"), &limit)
				fmt.Fprint(w, `{"response":[`+strings.TrimSuffix(strings.Repeat(`{"id":"1","name":"S","siteId":"1"},`, limit), ",")+`]}`)
			}))
			defer srv.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			call(ctx, NewDatasource(), secPC(1, 1, "u", srv.URL, false, map[string]string{"apiToken": "t"}))
			if ctx.Err() != nil {
				t.Errorf("loop only ended by the caller's 2 s deadline, after %d requests", n.Load())
			}
		})
	}
}

// While one request refreshes the site cache, others wait on a mutex without a deadline.
func TestSec_F6_SlowSitesBlocksEveryQueryPastItsDeadline(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/sites") {
			select {
			case <-release:
			case <-r.Context().Done():
			}
		}
		fmt.Fprint(w, `{"response":[]}`)
	}))
	defer srv.Close()
	ds := NewDatasource()
	pc := secPC(1, 1, "u", srv.URL, false, map[string]string{"apiToken": "t"})
	firstDone := make(chan struct{})
	go func() { secResource(context.Background(), ds, pc, "GET", "sites", "sites"); close(firstDone) }()
	time.Sleep(200 * time.Millisecond)
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	done := make(chan struct{})
	go func() { secQuery(ctx, ds, pc, `{}`); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Error("a query with a 200 ms deadline is still blocked after 2 s by another user's site refresh")
	}
	close(release)
	<-done
	<-firstDone
}

func TestSafe_HostileJSONDoesNotPanic(t *testing.T) {
	bodies := []string{
		`null`, `[]`, `[null]`, `{}`, `{"response":null}`, `{"response":[null,null]}`, `{"response":{}}`, `{"response":"x"}`, `{"response":[[]]}`, `{"response":[1]}`,
		`{"response":[{"siteId":1,"siteName":{"a":[]},"timestamp":1e308,"name":[],"siteHierarchy":"/","id":{}}]}`,
		`{"response":[{"timestamp":-9e18,"firstOccurredTime":"x"}]}`,
		`{"response":[{"siteHierarchy":"////","siteId":"\u0000\ud800"}]}`,
		`{"response":[{"siteId":"a","m":1},{"siteId":"b","m":"NaN"},{"siteId":"c","m":{"x":1}},{"siteId":"d","m":true},{"siteId":"e","":1,"siteName":7}]}`,
		`{"response":[{"siteId":"a","m":true},{"siteId":"b","m":1}],"x":` + strings.Repeat("[", 20000) + strings.Repeat("]", 20000) + `}`,
		`<html>`, "", "\xff\xfe",
	}
	for i, b := range bodies {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, b) }))
		ds := NewDatasource()
		pc := secPC(1, 1, "u", srv.URL, false, map[string]string{"apiToken": "t"})
		func() {
			defer func() {
				if p := recover(); p != nil {
					t.Errorf("body %d %.60q: panic %v", i, b, p)
				}
			}()
			for _, q := range []string{`{}`, `{"queryType":"siteHealth"}`, `{"queryType":"siteHealth","metrics":["siteId","","m","clientCount","\u0000"]}`} {
				dr := secQuery(context.Background(), ds, pc, q)
				for _, f := range dr.Frames {
					if _, err := data.FrameToJSON(f, data.IncludeAll); err != nil {
						t.Logf("body %d: FrameToJSON: %v", i, err)
					}
					if _, err := f.MarshalArrow(); err != nil {
						t.Logf("body %d: MarshalArrow: %v", i, err)
					}
				}
			}
			secResource(context.Background(), ds, pc, "GET", "sites", "sites")
			secResource(context.Background(), ds, pc, "GET", "issues", "issues")
			_, _ = ds.CheckHealth(context.Background(), &backend.CheckHealthRequest{PluginContext: pc})
		}()
		srv.Close()
	}
}

func TestSafe_HostileQueryJSONDoesNotPanic(t *testing.T) {
	cc := newFakeCC(t)
	ds := NewDatasource()
	for _, q := range []string{``, `null`, `[]`, `"x"`, `{"limit":-1}`, `{"limit":0}`, `{"limit":1e99}`, `{"limit":"5"}`, `{"siteId":{"a":1}}`, `{"siteId":[null]}`, `{"siteId":[[]]}`,
		`{"aiDriven":{}}`, `{"timeRange":{"from":"x"}}`, `{"metrics":[1,2,"\u0000"],"queryType":"siteHealth"}`, `{"queryType":"\u0000"}`, `{"siteName":["` + strings.Repeat("/", 10000) + `"],"queryType":"siteHealth"}`,
		`{"siteId":` + strings.Repeat("[", 20000) + strings.Repeat("]", 20000) + `}`, `{"deviceId":"%s%n<script>"}`} {
		secQuery(context.Background(), ds, cc.pluginContext("u"), q)
	}
}

// ---- F7: information in errors and logs ----

const secMarker = "UPSTREAM-INTERNAL-DETAIL"

func TestSec_F7_UpstreamBodyShownToUsers(t *testing.T) {
	// The upstream answers like a proxy debug page: it echoes the request headers.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(500)
		fmt.Fprintf(w, "%s token=%s", secMarker, r.Header.Get("X-Auth-Token"))
	}))
	defer srv.Close()
	pc := secPC(1, 1, "u", srv.URL, false, map[string]string{"apiToken": "manual-token"})
	ctx := context.Background()
	check := func(where, s string) {
		if strings.Contains(s, "manual-token") || strings.Contains(s, secMarker) {
			t.Errorf("%s contains upstream body text: %.200q", where, s)
		}
	}
	check("issues query error", fmt.Sprint(secQuery(ctx, NewDatasource(), pc, `{}`).Error))
	check("siteHealth query error", fmt.Sprint(secQuery(ctx, NewDatasource(), pc, `{"queryType":"siteHealth","siteType":"AREA"}`).Error))
	check("sites resource", string(secResource(ctx, NewDatasource(), pc, "GET", "sites", "sites").Body))
	check("issues resource", string(secResource(ctx, NewDatasource(), pc, "GET", "issues", "issues").Body))
	h, _ := NewDatasource().CheckHealth(ctx, &backend.CheckHealthRequest{PluginContext: pc})
	check("health message", h.Message)
}

func TestSec_F7_UpstreamBodyLoggedAtError(t *testing.T) {
	l := secCaptureLogs(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(500)
		fmt.Fprint(w, r.Header.Get("X-Auth-Token"), strings.Repeat("A", 1<<20))
	}))
	defer srv.Close()
	secQuery(context.Background(), NewDatasource(), secPC(1, 1, "u", srv.URL, false, map[string]string{"apiToken": "manual-token"}), `{}`)
	for _, line := range l.lines {
		if strings.HasPrefix(line, "ERROR") && strings.Contains(line, "manual-token") {
			t.Errorf("ERROR log line of %d bytes contains the reflected token", len(line))
		}
	}
}

func TestSec_F7_URLUserinfoInLogs(t *testing.T) {
	l := secCaptureLogs(t)
	srv, _ := secSink(t)
	base := strings.Replace(srv.URL, "http://", "http://proxyuser:ProxyPw1@", 1)
	secQuery(context.Background(), NewDatasource(), secPC(1, 1, "u", base, false, map[string]string{"apiToken": "t"}), `{}`)
	if x := l.find("ProxyPw1"); x != "" {
		t.Errorf("password of the URL in the log: %.160q", x)
	}
}

func TestSec_F7_URLUserinfoInParseError(t *testing.T) {
	pc := secPC(1, 1, "u", "https://proxyuser:Proxy%Pw1@cc.example", false, secCreds)
	ctx := context.Background()
	if e := fmt.Sprint(secQuery(ctx, NewDatasource(), pc, `{}`).Error); strings.Contains(e, "Proxy%Pw1") {
		t.Errorf("query error shows the URL password: %s", e)
	}
	if b := string(secResource(ctx, NewDatasource(), pc, "GET", "sites", "sites").Body); strings.Contains(b, "Proxy%Pw1") {
		t.Errorf("sites resource shows the URL password: %s", b)
	}
}

// At every log level, with a well-behaved server, no secret is logged or returned.
func TestSafe_SecretsNotInLogsFramesOrAnswers(t *testing.T) {
	l := secCaptureLogs(t)
	cc := newFakeCC(t)
	cc.Password = "S3cretPw"
	ds := NewDatasource()
	pc := cc.pluginContext("u")
	ctx := context.Background()
	var out []string
	for _, q := range []string{`{}`, `{"queryType":"siteHealth"}`, `{"siteName":["Wien"]}`, `bad`} {
		dr := secQuery(ctx, ds, pc, q)
		b, _ := json.Marshal(dr)
		out = append(out, string(b), fmt.Sprint(dr.Error))
	}
	for _, p := range []string{"sites", "issues"} {
		r := secResource(ctx, ds, pc, "GET", p, p)
		out = append(out, string(r.Body), fmt.Sprint(r.Headers))
	}
	h, _ := ds.CheckHealth(ctx, &backend.CheckHealthRequest{PluginContext: pc})
	out = append(out, h.Message)
	cc.RevokeTokens()
	out = append(out, fmt.Sprint(secQuery(ctx, ds, pc, `{}`).Error))
	all := strings.Join(out, "\n") + strings.Join(l.lines, "\n")
	for _, s := range []string{"S3cretPw", "fake-token-", "YWRtaW46"} {
		if i := strings.Index(all, s); i >= 0 {
			t.Errorf("%q found: %.200q", s, all[max(0, i-100):])
		}
	}
}

// A base URL with user info is refused with a fixed text (ADR-0004), and an invalid
// token value is not repeated.
func TestSafe_TransportErrorsHideSecrets(t *testing.T) {
	ctx := context.Background()
	e := fmt.Sprint(secQuery(ctx, NewDatasource(), secPC(1, 1, "u", "http://pu:ProxyPw1@127.0.0.1:1", false, map[string]string{"apiToken": "t"}), `{}`).Error)
	if strings.Contains(e, "ProxyPw1") || !strings.Contains(e, errBaseURLUserinfo.Error()) {
		t.Error(e)
	}
	e = fmt.Sprint(secQuery(ctx, NewDatasource(), secPC(1, 1, "u", "http://127.0.0.1:1", false, map[string]string{"apiToken": "tok\nen"}), `{}`).Error)
	if strings.Contains(e, "tok") && strings.Contains(e, "en\"") && strings.Contains(e, `tok\n`) {
		t.Error(e)
	}
	t.Log(e)
}

// ---- F8: transport settings ----

func TestSec_F8_PlainHTTPNeedsOptIn(t *testing.T) {
	var basic atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, _, ok := r.BasicAuth(); ok {
			basic.Store(true)
		}
		fmt.Fprint(w, `{"Token":"t","response":[]}`)
	}))
	defer srv.Close()
	pc := secPC(1, 1, "u", srv.URL, false, secCreds)
	pc.DataSourceInstanceSettings.JSONData = []byte(`{"baseUrl":"` + srv.URL + `"}`) // without allowInsecureHttp
	dr := secQuery(context.Background(), NewDatasource(), pc, `{}`)
	if basic.Load() {
		t.Errorf("Basic auth was sent over http:// without an explicit setting or a warning (error=%v)", dr.Error)
	}
}

func TestSafe_TLSVerifiedByDefault(t *testing.T) {
	var hits atomic.Int64
	srv := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits.Add(1) }))
	defer srv.Close()
	for _, jd := range []string{`{"baseUrl":"` + srv.URL + `"}`, `{"baseUrl":"` + srv.URL + `","insecureSkipVerify":"true"}`} {
		pc := backend.PluginContext{DataSourceInstanceSettings: &backend.DataSourceInstanceSettings{UID: "u", JSONData: []byte(jd), DecryptedSecureJSONData: secCreds}}
		if e := secQuery(context.Background(), NewDatasource(), pc, `{}`).Error; e == nil || !strings.Contains(e.Error(), "certificate") && !strings.Contains(e.Error(), "x509") {
			t.Errorf("want certificate error, got %v", e)
		}
	}
	if hits.Load() != 0 {
		t.Error("request reached the untrusted server")
	}
}

// Found by the fuzz test below: url.Parse accepts this base URL, but its String()
// form does not parse again. The request error was ignored.
func TestSec_F9_NilRequestPanic(t *testing.T) {
	defer func() {
		if p := recover(); p != nil {
			t.Errorf("panic: %v", p)
		}
	}()
	secQuery(context.Background(), NewDatasource(), secPC(1, 1, "u", "https://[fe80::1%25ö]", false, map[string]string{"apiToken": "t"}), `{}`)
}

// Every other http(s) base URL that parses also gives a valid request
// (ParseInstanceSettings checks this as well).
func FuzzSafe_BaseURLNeverGivesNilRequest(f *testing.F) {
	for _, s := range []string{"https://h", "h:1", "foo:bar", "http://[fe80::1%25en0]/dna", "//h", "", "http://h/%2f/dna", "http://h?x#y", "http://a%20b", `http://a"b`} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, base string) {
		if b, err := url.Parse(base); err != nil || (b.Scheme != "http" && b.Scheme != "https") || b.Host == "" || strings.Contains(b.Host, "[") {
			t.Skip("not an http(s) URL with a host, or an IPv6 zone (see TestSec_F9_NilRequestPanic)")
		}
		for _, fn := range []func(string) (string, error){IssuesURL, SiteURL, TokenURL} {
			u, err := fn(strings.TrimRight(base, "/"))
			if err != nil {
				continue
			}
			if _, err := http.NewRequest("GET", u+"?a=b", nil); err != nil {
				t.Errorf("base %q -> %q: %v", base, u, err)
			}
		}
		if u, err := url.Parse(base); err == nil {
			u.Path = "/dna/intent/api/v1/site-health"
			if _, err := http.NewRequest("GET", u.String()+"?a=b", nil); err != nil {
				t.Errorf("site-health base %q: %v", base, err)
			}
		}
	})
}

// ---- F9: 32-bit builds (run with GOARCH=386; BuildAll ships linux/arm) ----

func TestSec_F9_LimitPanicsOn32Bit(t *testing.T) {
	defer func() {
		if p := recover(); p != nil {
			t.Errorf("limit=2147483648 panics: %v", p)
		}
	}()
	secQuery(context.Background(), NewDatasource(), newFakeCC(t).pluginContext("u"), `{"limit":2147483648}`)
}
