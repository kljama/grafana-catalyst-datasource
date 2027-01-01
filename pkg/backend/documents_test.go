package backend

// Differences between the plugin and Cisco's documents (ADR-0022).

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
)

// The documents name 403 for a missing permission.
func TestForbidden_NamesTheRole(t *testing.T) {
	for name, call := range callPaths {
		f := newFakeCC(t)
		for _, ep := range []fakeEndpoint{epIssues, epSites, epSiteHealthV1, epSiteHealthSummaries} {
			f.SetStatus(ep, http.StatusForbidden)
		}
		err := call(NewDatasource(), f.pluginContext("u"))
		if err == nil || !strings.Contains(err.Error(), "returned 403 Forbidden: the account lacks the permission for this API; check its role in Catalyst Center") {
			t.Errorf("%s: error = %v", name, err)
		}
	}
}

// Catalyst Center can be set to take AES-encrypted credentials only. The plugin cannot send them.
func TestLogin_RefusedNamesBasicAuthentication(t *testing.T) {
	f := newFakeCC(t)
	pc := f.pluginContext("u")
	f.Password = "changed"
	h := health(t, NewDatasource(), pc)
	if h.Status != backend.HealthStatusError || !strings.Contains(h.Message, "401 Unauthorized: check the user name and password") || !strings.Contains(h.Message, "only Basic authentication") {
		t.Errorf("health check: %v %s", h.Status, h.Message)
	}
}

// The documents require the header although the request has no body.
func TestLogin_ContentType(t *testing.T) {
	var got http.Header
	var length int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/token") {
			got, length = r.Header.Clone(), r.ContentLength
			_, _ = w.Write([]byte(`{"Token":"some-token"}`))
			return
		}
		_, _ = w.Write([]byte(`{"response":[]}`))
	}))
	defer srv.Close()
	if err := queryErr(NewDatasource(), secPC(1, 1, "u", srv.URL, false, map[string]string{"username": "user", "password": "a-password"}), `{}`); err != nil {
		t.Fatal(err)
	}
	if got.Get("Content-Type") != "application/json" || length != 0 {
		t.Errorf("Content-Type %q, %d bytes", got.Get("Content-Type"), length)
	}
}

// siteServer has n sites and answers 204 behind them, as the documents of the site list allow.
func siteServer(t *testing.T, n int) string {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		if offset > n || !strings.HasSuffix(r.URL.Path, "/sites") {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		var rows []string
		for i := offset; i < offset+limit && i <= n; i++ {
			rows = append(rows, fmt.Sprintf(`{"id":%q,"name":"S%d"}`, fakeUUID(i), i))
		}
		_, _ = w.Write([]byte(`{"response":[` + strings.Join(rows, ",") + `]}`))
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func TestSites_204EndsTheList(t *testing.T) {
	for _, n := range []int{499, 500, 1000} {
		ds, pc := NewDatasource(), secPC(1, 1, "u", siteServer(t, n), false, tokenOnly)
		r := secResource(context.Background(), ds, pc, "GET", "sites", "sites")
		if got := strings.Count(string(r.Body), `"id"`); r.Status != http.StatusOK || got != n {
			t.Errorf("%d sites: status %d, %d sites, %.200s", n, r.Status, got, r.Body)
		}
		inst, err := ds.instance(context.Background(), pc)
		if err != nil || inst.sites.Incomplete() {
			t.Errorf("%d sites: incomplete, %v", n, err)
		}
	}
	// There is always the site Global, so a list that starts with 204 is no site list. Another
	// API does not have this answer.
	pc := secPC(1, 1, "u", siteServer(t, 0), false, tokenOnly)
	for _, path := range []string{"sites", "issues"} {
		if r := secResource(context.Background(), NewDatasource(), pc, "GET", path, path); r.Status != http.StatusBadGateway || !strings.Contains(string(r.Body), "something else than API data") {
			t.Errorf("%s: status %d, %.200s", path, r.Status, r.Body)
		}
	}
}

// The API says in its error text which endTime has data. Only the number is shown.
func TestSummaries_EndTimeThatIsReady(t *testing.T) {
	end := time.UnixMilli(fakeIssueTime)
	start := end.Add(-6 * time.Hour)
	ready := end.Add(-10 * time.Minute)
	ms := func(t time.Time) string { return strconv.FormatInt(t.UnixMilli(), 10) }
	const hint = "the data for the end of the time range may not be ready yet; use a time range that ends at "
	want := hint + "2025-10-09 08:43:20 UTC (endTime " + ms(ready) + ")"
	for _, c := range []struct {
		name, body string
		status     int
		want       string // "": no hint
	}{
		{"number in a sentence", `{"response":[{"errorCode":14006,"message":"SECRETTEXT recommended endTime is ` + ms(ready) + `."}]}`, 400, want},
		{"with the limits of the request", `{"response":[{"message":"no data for startTime=` + ms(start) + `, endTime=` + ms(end) + `. Use ` + ms(ready) + `, not ` + ms(end) + `"}]}`, 400, want},
		{"twice", `{"message":"` + ms(ready) + `","detail":"` + ms(ready) + `"}`, 400, want},
		{"two numbers", `{"message":"` + ms(ready) + ` or ` + ms(ready.Add(-time.Hour)) + `"}`, 400, ""},
		{"later than asked for", `{"message":"` + ms(end.Add(time.Hour)) + `"}`, 400, ""},
		{"before the range", `{"message":"` + ms(start.Add(-time.Hour)) + `"}`, 400, ""},
		{"part of a longer number", `{"message":"1` + ms(ready) + `"}`, 400, ""},
		{"part of a word", `{"message":"id-x` + ms(ready) + `"}`, 400, ""},
		{"no number", `{"message":"SECRETTEXT not ready"}`, 400, ""},
		{"another status", `{"message":"` + ms(ready) + `"}`, 500, ""},
		{"too long", `{"message":"` + ms(ready) + strings.Repeat(" ", maxErrorBytes) + `"}`, 400, ""},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !strings.HasSuffix(r.URL.Path, "/siteHealthSummaries") {
				_, _ = w.Write([]byte(`{"response":[]}`))
				return
			}
			w.WriteHeader(c.status)
			_, _ = w.Write([]byte(c.body))
		}))
		ask := func(end time.Time, secrets map[string]string) string {
			resp, err := NewDatasource().QueryData(context.Background(), &backend.QueryDataRequest{PluginContext: secPC(1, 1, "u", srv.URL, false, secrets),
				Queries: []backend.DataQuery{{RefID: "A", JSON: []byte(`{"queryType":"siteHealth","metrics":["issueCount"]}`), TimeRange: backend.TimeRange{From: start, To: end}}}})
			if err != nil || resp.Responses["A"].Error == nil {
				t.Fatalf("%s: no error, %v", c.name, err)
			}
			return resp.Responses["A"].Error.Error()
		}
		got := ask(end, tokenOnly)
		if c.want == "" && strings.Contains(got, hint) || !strings.Contains(got, c.want) || strings.Contains(got, "SECRETTEXT") {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
		// Without an endTime in the request, the number means something else.
		if got := ask(time.Now(), tokenOnly); strings.Contains(got, hint) {
			t.Errorf("%s, a range that ends now: %q", c.name, got)
		}
		// A number that is a part of the credentials stays hidden.
		if got := ask(end, map[string]string{"apiToken": "x" + ms(ready)}); strings.Contains(got, ms(ready)) {
			t.Errorf("%s: part of the token in %q", c.name, got)
		}
		srv.Close()
	}
}

// A code such as NCND10307 is shown, but no other text of the answer.
func TestErrorCode_Letters(t *testing.T) {
	for code, ok := range map[string]bool{
		"NCND10307": true, "NCND00001": true,
		"Bad request": false, "ncnd10307": false, "NCND": false, "NCND1": false, "10307NCND": false, "NCND10307 ": false, "NCND-10307": false,
		"NCND10307\\nx": false, "ABCDEFGHI123": false, "NCND1234567": false, "NCND10307<b>": false, "ÄÖÜ10307": false, "NCND١٢٣٤": false,
	} {
		want := ""
		if ok {
			want = code
		}
		if got := errorCode([]byte(`{"response":{"errorCode":"` + code + `"}}`)); got != want {
			t.Errorf("%q: %q, want %q", code, got, want)
		}
	}
}

// A proxy can repeat credentials at any place of an answer.
func TestSec_ErrorCodeIsNoCredential(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"response":{"errorCode":"ADMIN1234"}}`))
	}))
	defer srv.Close()
	for name, secrets := range map[string]map[string]string{
		"token":     {"apiToken": "ADMIN1234"},
		"user name": {"username": "ADMIN1234", "password": "a-password"},
		"password":  {"username": "user", "password": "xADMIN1234"},
	} {
		if err := queryErr(NewDatasource(), secPC(1, 1, "u", srv.URL, false, secrets), `{}`); err == nil || strings.Contains(err.Error(), "ADMIN1234") {
			t.Errorf("%s: error = %v", name, err)
		}
	}
	// A number is no secret: a password with 2007 in it must not hide the code.
	req, _ := http.NewRequest(http.MethodGet, "https://catalyst.example.com/dna/data/api/v1/assuranceIssues", nil)
	req.Header.Set("X-Auth-Token", "x2007")
	if e := statusError(apiIssues, req, &response{status: 400, body: []byte(`{"response":[{"errorCode":2007}]}`)}); e.code != "2007" {
		t.Errorf("code %q, want 2007", e.code)
	}
}
