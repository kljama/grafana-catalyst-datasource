package backend

// Tests of the independent review of 1.4.0. TestRevOK_* are bypass attempts that
// failed there and must keep failing. TestRev_* were findings (R3 to R9).

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
)

func TestRevOK_RedirectMatrix(t *testing.T) {
	for _, code := range []int{301, 302, 303, 307, 308} {
		for _, login := range []bool{false, true} {
			evil, got := secSink(t)
			eu, _ := url.Parse(evil.URL)
			for _, loc := range []string{
				evil.URL + "/x", "//" + eu.Host + "/x", "http://LOCALHOST:" + eu.Port() + "/", "http://user:pw@" + eu.Host + "/",
				"http://127.0.0.1.:" + eu.Port() + "/", "http://[::ffff:127.0.0.1]:" + eu.Port() + "/", "http://2130706433:" + eu.Port() + "/", "HTTP://" + eu.Host + "/",
			} {
				srv := revServer(t, func(w http.ResponseWriter, r *http.Request) {
					if isLogin(r) && !login {
						fmt.Fprint(w, `{"Token":"cc-token"}`)
						return
					}
					w.Header().Set("Location", loc)
					w.WriteHeader(code)
				})
				dr := secQuery(context.Background(), NewDatasource(), secPC(1, 1, "u", srv.URL, false, secCreds), `{}`)
				if len(got.reqs) != 0 {
					t.Errorf("code %d login %v location %q was followed", code, login, loc)
				}
				if dr.Error == nil || strings.Contains(dr.Error.Error(), "pw") {
					t.Errorf("code %d location %q: error %v", code, loc, dr.Error)
				}
			}
		}
	}
}

// Two hops: http -> https (allowed) -> http or another port (must be refused).
func TestRevOK_RedirectSecondHop(t *testing.T) {
	plain, got := secSink(t)
	var hits atomic.Int64
	tlsSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		http.Redirect(w, r, plain.URL+"/x", 307)
	}))
	defer tlsSrv.Close()
	first := revServer(t, func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, tlsSrv.URL+"/y", 307) })
	dr := secQuery(context.Background(), NewDatasource(), secPC(1, 1, "u", first.URL, true, secCreds), `{}`)
	t.Logf("tls hop reached: %d, err %v", hits.Load(), dr.Error)
	if len(got.reqs) != 0 {
		t.Error("second hop back to http was followed")
	}
}

func TestRevOK_BaseURLTricks(t *testing.T) {
	for _, c := range []struct {
		u    string
		want error // nil: accepted
	}{
		{"https://u:p@h", errBaseURLUserinfo}, {"https://@h", errBaseURLUserinfo}, {"https://u@h", errBaseURLUserinfo}, {"HTTPS://u:p@h", errBaseURLUserinfo},
		{"https://:@h", errBaseURLUserinfo}, {"https://u%40x:p@h", errBaseURLUserinfo}, {`https://good\@evil`, errBaseURLInvalid}, {"https:///x", errBaseURLInvalid},
		{"https:h", errBaseURLInvalid}, {"//h", errBaseURLInvalid}, {"h:443", errBaseURLInvalid}, {"file:///etc/passwd", errBaseURLInvalid}, {"https://:443", errBaseURLInvalid},
		{"HTTP://h", errBaseURLHTTP}, {" http://h", errBaseURLHTTP}, {"hTTp://h/", errBaseURLHTTP}, {"http+unix://x", errBaseURLInvalid}, {"https://h\tx", errBaseURLInvalid},
		{"https://h:99999x", errBaseURLInvalid}, {"", errBaseURLMissing}, {"///", errBaseURLMissing}, {"https://h/p@x", nil}, {"https://h", nil}, {"https://h#@evil", nil}, {"https://h?@evil", nil},
	} {
		s, err := ParseInstanceSettings([]byte(fmt.Sprintf(`{"baseUrl":%q}`, c.u)), nil)
		if !errors.Is(err, c.want) {
			t.Errorf("%q: got %v, want %v", c.u, err, c.want)
		}
		if err == nil {
			e, _ := TokenURL(s.BaseURL)
			if p, _ := url.Parse(e); p.Host != "h" {
				t.Errorf("%q -> %q", c.u, e)
			}
		}
	}
	for _, v := range []string{`"true"`, `1`, `"1"`, `[true]`, `{}`, `null`, `false`, `"yes"`} {
		if _, err := ParseInstanceSettings([]byte(`{"allowInsecureHttp":`+v+`,"baseUrl":"http://h"}`), nil); !errors.Is(err, errBaseURLHTTP) {
			t.Errorf("allowInsecureHttp=%s: %v", v, err)
		}
		// A wrong type is refused (R8); it never turns verification off.
		wrongType := v != `null` && v != `false`
		if s, err := ParseInstanceSettings([]byte(`{"insecureSkipVerify":`+v+`,"baseUrl":"https://h"}`), nil); (err != nil) != wrongType || err == nil && s.InsecureSkipVerify {
			t.Errorf("insecureSkipVerify=%s: %v", v, err)
		}
	}
}

func TestRevOK_TLSPrecedence(t *testing.T) {
	var hits atomic.Int64
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1); fmt.Fprint(w, `{"response":[]}`) }))
	defer srv.Close()
	for _, extra := range []string{`"tlsSkipVerify":true`, `"tlsSkipVerify":true,"insecureSkipVerify":false`, `"tlsAuth":true,"tlsSkipVerify":true`,
		`"tlsAuthWithCACert":"true"`, `"tlsAuthWithCACert":true`, `"serverName":"example.com"`} {
		pc := backend.PluginContext{DataSourceInstanceSettings: &backend.DataSourceInstanceSettings{UID: "u",
			JSONData: []byte(`{"baseUrl":"` + srv.URL + `",` + extra + `}`), DecryptedSecureJSONData: tokenOnly}}
		if e := secQuery(context.Background(), NewDatasource(), pc, `{}`).Error; e == nil {
			t.Errorf("%s: unverified connection", extra)
		}
	}
	if hits.Load() != 0 {
		t.Errorf("%d requests reached the untrusted server", hits.Load())
	}
}

// Two orgs with the same UID and the same (zero) ID and update time, at once.
func TestRevOK_SameKeyTwoOrgsConcurrent(t *testing.T) {
	mk := func(name string) (*httptest.Server, *atomic.Int64) {
		var bad atomic.Int64
		return revServer(t, func(w http.ResponseWriter, r *http.Request) {
			if isLogin(r) {
				if u, _, _ := r.BasicAuth(); u != name {
					bad.Add(1)
				}
				fmt.Fprintf(w, `{"Token":%q}`, name)
				return
			}
			if r.Header.Get("X-Auth-Token") != name {
				bad.Add(1)
			}
			fmt.Fprintf(w, `{"response":[{"issueId":%q,"id":%q,"name":%q}]}`, name, name, name)
		}), &bad
	}
	a, badA := mk("a")
	b, badB := mk("b")
	ds := NewDatasource()
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		name, base := "a", a.URL
		if i%2 == 1 {
			name, base = "b", b.URL
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 25; j++ {
				pc := secPC(int64(i%2+1), 0, "u", base, false, map[string]string{"username": name, "password": "p"})
				if body := string(secResource(context.Background(), ds, pc, "GET", "sites", "sites").Body); !strings.Contains(body, `"`+name+`"`) {
					t.Errorf("%s got %s", name, body)
				}
				if dr := secQuery(context.Background(), ds, pc, `{}`); dr.Error != nil || fieldValues(t, dr, "Issue ID")[0] != name {
					t.Errorf("%s: %v", name, dr.Error)
				}
			}
		}()
	}
	wg.Wait()
	if badA.Load()+badB.Load() != 0 {
		t.Errorf("credentials crossed: %d %d", badA.Load(), badB.Load())
	}
}

// Dispose while queries run, cancellation, slot reuse and goroutine leaks.
func TestRevOK_DisposeCancelNoLeak(t *testing.T) {
	before := runtime.NumGoroutine()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isLogin(r) {
			fmt.Fprint(w, `{"Token":"t"}`)
			return
		}
		select {
		case <-r.Context().Done():
		case <-time.After(20 * time.Millisecond):
		}
		fmt.Fprint(w, `{"response":[]}`)
	}))
	ds, pc := NewDatasource(), secPC(1, 1, "u", srv.URL, false, secCreds)
	inst, err := ds.instance(context.Background(), pc)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	var failed atomic.Int64
	for i := 0; i < 60; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx := context.Background()
			if i%3 == 0 {
				c, cancel := context.WithTimeout(ctx, time.Duration(i)*time.Millisecond)
				defer cancel()
				ctx = c
			}
			if i%10 == 5 {
				inst.Dispose()
			}
			dr := inst.query(ctx, backend.DataQuery{RefID: "A", TimeRange: fakeTimeRange, JSON: []byte(`{}`)}, false)
			if dr.Error != nil && i%3 != 0 {
				failed.Add(1)
				t.Logf("query %d: %v", i, dr.Error)
			}
		}()
	}
	wg.Wait()
	if failed.Load() > 0 {
		t.Errorf("%d queries without deadline failed", failed.Load())
	}
	if n := len(inst.client.up.slots); n != 0 {
		t.Errorf("%d slots leaked", n)
	}
	inst.Dispose()
	srv.Close()
	time.Sleep(300 * time.Millisecond)
	if after := runtime.NumGoroutine(); after > before+5 {
		t.Errorf("goroutines %d -> %d", before, after)
	}
}

// The first caller of a shared login gives up: the second still succeeds.
func TestRevOK_FirstCallerCancels(t *testing.T) {
	srv := revServer(t, func(w http.ResponseWriter, r *http.Request) {
		if isLogin(r) {
			time.Sleep(300 * time.Millisecond)
			fmt.Fprint(w, `{"Token":"t"}`)
			return
		}
		fmt.Fprint(w, `{"response":[]}`)
	})
	ds, pc := NewDatasource(), secPC(1, 1, "u", srv.URL, false, secCreds)
	c, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	go secQuery(c, ds, pc, `{}`)
	time.Sleep(20 * time.Millisecond)
	if e := secQuery(context.Background(), ds, pc, `{}`).Error; e != nil {
		t.Error(e)
	}
}

func TestRevOK_LimitAndSiteCaps(t *testing.T) {
	cc := newFakeCC(t)
	cc.addIssues(3000, cc.Sites[4])
	ids := make([]string, 51)
	for i := range ids {
		ids[i] = fmt.Sprintf("%q", fakeUUID(i+100)) // none includes another one
	}
	many := "[" + strings.Join(ids, ",") + "]"
	for q, maxReq := range map[string]int{
		`{"limit":2147483648}`: 41, `{"limit":-9223372036854775808}`: 5, `{"limit":1e3}`: 0, `{"limit":"5"}`: 0, `{"limit":1.5}`: 0, `{"limit":null}`: 5, `{"limit":[1]}`: 0,
		`{"siteId":` + many + `}`: 0, `{"siteName":` + many + `}`: 0, `{"SITEID":` + many + `}`: 0, `{"siteId":["x"],"siteId":` + many + `}`: 0,
		`{"siteId":"` + strings.Repeat("a,", 300) + `"}`: 0, `{"priority":["` + strings.Repeat(`P1","`, 5000) + `P2"]}`: 5,
	} {
		n := len(cc.Requests(epIssues))
		dr := secQuery(context.Background(), NewDatasource(), cc.pluginContext("u"), q)
		if got := len(cc.Requests(epIssues)) - n; got > maxReq {
			t.Errorf("%.60s: %d requests (max %d), err %v", q, got, maxReq, dr.Error)
		}
	}
}

func TestRevOK_ResourceTricks(t *testing.T) {
	cc := newFakeCC(t)
	ds, pc := NewDatasource(), cc.pluginContext("u")
	for _, m := range []string{"HEAD", "get", "PUT", "PATCH", "OPTIONS", ""} {
		if r := secResource(context.Background(), ds, pc, m, "issues", "issues"); r.Status != 405 {
			t.Errorf("method %q: %d", m, r.Status)
		}
	}
	for u, want := range map[string]int{
		"issues?limit=25&limit=9999": 200, "issues?LIMIT=9999": 200, "issues?limit=0x10": 400, "issues?limit=1e9": 400, "issues?limit=99999999999999999999": 400,
		"issues?limit=+5": 400, "issues?limit=": 400, "issues?offset=-5": 200, "issues?limit=5;offset=1": 400, "issues?siteId=x&%6Cimit=77": 200, "issues?limit=%00": 400,
	} {
		n := len(cc.Requests(epIssues))
		r := secResource(context.Background(), ds, pc, "GET", "issues", u)
		if r.Status != want {
			t.Errorf("%s: %d want %d", u, r.Status, want)
		}
		for _, q := range cc.Requests(epIssues)[n:] {
			for k := range q.Query {
				if fixed := map[string]string{"sortBy": "mostRecentOccurredTime", "order": "desc"}[k]; fixed != "" && slices.Equal(q.Query[k], []string{fixed}) {
					continue // the plugin sorts, not the user
				}
				if k != "limit" && k != "offset" && k != "startTime" && k != "endTime" {
					t.Errorf("%s forwarded %s", u, k)
				}
			}
			if l := q.Query["limit"]; len(l) != 1 || len(l[0]) > 2 || l[0] > "25" && len(l[0]) == 2 {
				t.Errorf("%s: limit %v", u, l)
			}
		}
	}
}

// The userinfo tests with a real password in the URL.
func TestRevOK_UserinfoRealPassword(t *testing.T) {
	l := secCaptureLogs(t)
	srv, got := secSink(t)
	pw := "Proxy" + "Pw1"
	for _, base := range []string{
		strings.Replace(srv.URL, "http://", "http://proxyuser:"+pw+string(rune(64)), 1),
		"https://proxyuser:Proxy%Pw1" + string(rune(64)) + "cc.example",
		"https://proxyuser:" + pw + "/x" + string(rune(64)) + "cc.example",
	} {
		pc := secPC(1, 1, "u", base, false, tokenOnly)
		out := ""
		if e := secQuery(context.Background(), NewDatasource(), pc, `{}`).Error; e != nil {
			out += e.Error()
		}
		out += string(secResource(context.Background(), NewDatasource(), pc, "GET", "sites", "sites").Body)
		if strings.Contains(out, "Pw1") || l.find("Pw1") != "" {
			t.Errorf("password shown: %s %s", out, l.find("Pw1"))
		}
	}
	if len(got.reqs) != 0 {
		t.Errorf("%d requests were sent", len(got.reqs))
	}
}

// One Viewer, many parallel queries: concurrency stays at the limit.
func TestRevOK_ConcurrencyLimit(t *testing.T) {
	var mu sync.Mutex
	cur, peak := 0, 0
	srv := revServer(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		cur++
		peak = max(peak, cur)
		mu.Unlock()
		for i := 0; i < 1000; i++ {
			_, _ = io.WriteString(w, " ")
		}
		_, _ = io.WriteString(w, `{"Token":"t","response":[]}`)
		mu.Lock()
		cur--
		mu.Unlock()
	})
	ds, pc := NewDatasource(), secPC(1, 1, "u", srv.URL, false, secCreds)
	var wg sync.WaitGroup
	for i := 0; i < 200; i++ {
		wg.Go(func() { secQuery(context.Background(), ds, pc, `{"queryType":"siteHealth"}`) })
	}
	wg.Wait()
	t.Logf("peak %d", peak)
	if peak > maxConcurrentRequests {
		t.Errorf("peak %d", peak)
	}
}
func TestRev_SettingsOfWrongTypePanic(t *testing.T) {
	for _, extra := range []string{`"access":1`, `"url":1`, `"tlsAuthWithCACert":true,"serverName":1`, `"httpHeaderName1":1`} {
		func() {
			defer func() {
				if p := recover(); p != nil {
					t.Errorf("jsonData {%s}: panic %v", extra, p)
				}
			}()
			pc := backend.PluginContext{DataSourceInstanceSettings: &backend.DataSourceInstanceSettings{UID: "u",
				JSONData: []byte(`{"baseUrl":"https://127.0.0.1:1",` + extra + `}`), DecryptedSecureJSONData: map[string]string{"apiToken": "t", "tlsCACert": "x", "httpHeaderValue1": "v"}}}
			secQuery(context.Background(), NewDatasource(), pc, `{}`)
		}()
	}
}

func TestRev_CaseVariantTurnsVerificationOff(t *testing.T) {
	s, err := ParseInstanceSettings([]byte(`{"baseUrl":"https://h","insecureSkipVerify":false,"INSECURESKIPVERIFY":true}`), nil)
	if err == nil && s.InsecureSkipVerify {
		t.Error("jsonData.insecureSkipVerify is false, a second key in another case turns verification off")
	}
}
func TestRev_401OfOneAPIBlocksOthers(t *testing.T) {
	cc := newFakeCC(t)
	cc.SetStatus(epSiteHealthV1, 401)
	ds, pc, ctx := NewDatasource(), cc.pluginContext("u"), context.Background()
	if e := secQuery(ctx, ds, pc, `{}`).Error; e != nil {
		t.Fatal(e)
	}
	e := secQuery(ctx, ds, pc, `{"queryType":"siteHealth","siteType":"AREA"}`).Error
	t.Logf("site health: %v", e)
	if e := secQuery(ctx, ds, pc, `{}`).Error; e != nil {
		t.Errorf("issues panel fails although its API works: %v", e)
	}
	if h, _ := ds.CheckHealth(ctx, &backend.CheckHealthRequest{PluginContext: pc}); h.Status != backend.HealthStatusOk {
		t.Errorf("Save & test fails: %s", h.Message)
	}
}

func TestRev_HealthCheckLoginsUnbounded(t *testing.T) {
	cc := newFakeCC(t)
	ds, pc := NewDatasource(), cc.pluginContext("u")
	for i := 0; i < 30; i++ {
		_, _ = ds.CheckHealth(context.Background(), &backend.CheckHealthRequest{PluginContext: pc})
	}
	if n := len(cc.Requests(epToken)); n > 5 {
		t.Errorf("30 health checks: %d logins and %d issue requests", n, len(cc.Requests(epIssues)))
	}
}
func TestRev_RedirectTargetTextReachesUser(t *testing.T) {
	srv := revServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Location", "https://"+r.Header.Get("X-Auth-Token")+".example/x")
		w.WriteHeader(302)
	})
	l := secCaptureLogs(t)
	e := fmt.Sprint(secQuery(context.Background(), NewDatasource(), secPC(1, 1, "u", srv.URL, false, map[string]string{"apiToken": "SECRETTOKEN"}), `{}`).Error)
	if strings.Contains(e, "SECRETTOKEN") {
		t.Errorf("user sees the token echoed in Location: %s", e)
	}
	if x := l.find("SECRETTOKEN"); x != "" {
		t.Errorf("log: %s", x)
	}
}

func TestRev_EscapedPasswordInDebugExcerpt(t *testing.T) {
	l := secCaptureLogs(t)
	srv := revServer(t, func(w http.ResponseWriter, r *http.Request) {
		_, p, _ := r.BasicAuth()
		w.WriteHeader(500)
		_ = json.NewEncoder(w).Encode(map[string]string{"password": p})
	})
	secQuery(context.Background(), NewDatasource(), secPC(1, 1, "u", srv.URL, false, map[string]string{"username": "svc", "password": `Pa"ss&W0rd`}), `{}`)
	if x := l.find("W0rd"); x != "" {
		t.Errorf("password in JSON escaping is not removed: %s", x)
	}
}

func TestRev_SlowRequestsBecomeFailedLogin(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	var logins atomic.Int64
	var slow atomic.Bool
	srv := revServer(t, func(w http.ResponseWriter, r *http.Request) {
		if isLogin(r) {
			logins.Add(1)
			fmt.Fprint(w, `{"Token":"t"}`)
			return
		}
		if slow.Load() {
			select {
			case <-r.Context().Done():
			case <-time.After(40 * time.Second):
			}
			return
		}
		fmt.Fprint(w, `{"response":[]}`)
	})
	ds, ctx := NewDatasource(), context.Background()
	pc := secPC(1, 1, "u", srv.URL, false, secCreds)
	if e := secQuery(ctx, ds, pc, `{}`).Error; e != nil {
		t.Fatal(e)
	}
	slow.Store(true)
	// Two waves, so that the slots are taken again when the first wave times out.
	for i := 0; i < 10; i++ {
		go secQuery(ctx, ds, pc, `{}`)
	}
	time.Sleep(time.Second)
	inst, _ := ds.instance(ctx, pc)
	inst.client.tokens.mu.Lock()
	inst.client.tokens.expiresAt = time.Now() // the token expires now
	inst.client.tokens.mu.Unlock()
	e1 := secQuery(ctx, ds, pc, `{}`).Error
	slow.Store(false)
	time.Sleep(500 * time.Millisecond)
	inst.client.tokens.mu.Lock()
	failedFor := time.Until(inst.client.tokens.failedUntil)
	inst.client.tokens.mu.Unlock()
	t.Logf("query during the load: %v; logins the server saw: %d; failure cached for %v", e1, logins.Load(), failedFor)
	if failedFor > 0 && logins.Load() == 1 {
		t.Errorf("no login was sent, but a login failure is cached for %v and every query gets it", failedFor.Round(time.Second))
	}
}

func TestRev_RepeatedPagesWithoutIDs(t *testing.T) {
	var n atomic.Int64
	srv := revServer(t, func(w http.ResponseWriter, r *http.Request) {
		n.Add(1)
		var limit int
		fmt.Sscan(r.URL.Query().Get("limit"), &limit)
		fmt.Fprint(w, `{"response":[`+strings.TrimSuffix(strings.Repeat(`{"x":1},`, limit), ",")+`]}`)
	})
	dr := secQuery(context.Background(), NewDatasource(), secPC(1, 1, "u", srv.URL, false, tokenOnly), `{"queryType":"siteHealth"}`)
	t.Logf("requests: %d, rows: %d, err: %v", n.Load(), frameRows(dr), dr.Error)
	if n.Load() > 4 {
		t.Errorf("a server that repeats a page without IDs caused %d requests for one query", n.Load())
	}
}

func TestRev_UnresolvedSiteNameShowsEverything(t *testing.T) {
	cc := newFakeCC(t)
	dr := secQuery(context.Background(), NewDatasource(), cc.pluginContext("u"), `{"siteName":["No such site"]}`)
	var notices []string
	if len(dr.Frames) > 0 && dr.Frames[0].Meta != nil {
		for _, x := range dr.Frames[0].Meta.Notices {
			notices = append(notices, x.Text)
		}
	}
	if frameRows(dr) > 0 && len(notices) == 0 {
		t.Errorf("site filter was dropped: %d rows of all sites, no notice", frameRows(dr))
	}
}
