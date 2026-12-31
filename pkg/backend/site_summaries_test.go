package backend

// Tests of the findings F1 to F12 of the review of 1.6.0, for metrics that only
// siteHealthSummaries has. Saved queries: site_health_saved_test.go.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
)

const (
	savedHealth = `{"queryType":"siteHealth","metrics":["clientCount","healthyNetworkDevicePercentage"]`
	newHealth   = `{"queryType":"siteHealth","metrics":["issueCount","clientCount"]`
)

// refreshes runs panels at the same time and then an issues panel, once per minute, and
// counts the successful ones.
func (c *healthCC) refreshes(t *testing.T, panels []string) (healthOK, issuesOK int, lastErr error) {
	t.Helper()
	ds := NewDatasource()
	// All panels of a dashboard have the same time range. A fixed one, because the start is
	// rounded.
	to := time.Now().Truncate(time.Minute)
	for range 4 {
		c.newMinute()
		results := make([]backend.DataResponse, len(panels))
		var wg sync.WaitGroup
		for n, q := range panels {
			wg.Go(func() { results[n] = c.askRange(context.Background(), ds, q, to.Add(-6*time.Hour), to) })
		}
		wg.Wait()
		for _, dr := range results {
			if dr.Error != nil {
				lastErr = dr.Error
				continue
			}
			healthOK++
		}
		if c.ask(ds, `{"limit":25}`).Error == nil {
			issuesOK++
		}
	}
	return healthOK, issuesOK, lastErr
}

// F1, the setup of the review: 50 requests per minute for all panels together. The counts
// for saved panels are those that the review measured with 1.5.0.
func TestSiteHealth_RateLimit(t *testing.T) {
	for _, c := range []struct {
		name             string
		sites            int
		panels           []string
		health, issues   int
		perRefresh       int // health and issues requests of one refresh, 0: not checked
		tooMany, maxNews bool
	}{
		{"saved", 200, slices.Repeat([]string{savedHealth + `}`}, 3), 12, 4, 3*5 + 1, false, false},
		{"saved", 500, slices.Repeat([]string{savedHealth + `}`}, 3), 12, 4, 3*12 + 1, false, false},
		{"saved", 1020, []string{savedHealth + `}`}, 4, 4, 0, false, false},
		{"saved", 2400, []string{savedHealth + `}`}, 4, 4, 0, false, false},
		// Equal filters share one read, whatever the metrics are.
		{"new", 500, []string{newHealth + `}`, newHealth + `}`, `{"queryType":"siteHealth","metrics":["p1IssueCount"]}`}, 12, 4, 0, false, true},
		// Too many sites: no request, so the other panels go on.
		{"new", 1020, slices.Repeat([]string{newHealth + `}`}, 3), 0, 4, 1, true, false},
		{"new and saved", 1020, []string{newHealth + `}`, savedHealth + `}`}, 4, 4, 0, true, false},
	} {
		t.Run(fmt.Sprint(c.name, " ", c.sites), func(t *testing.T) {
			f := newHealthCC(t, c.sites/5, c.sites-c.sites/5, 0)
			f.perMinute, f.noCache = 50, true
			health, issues, err := f.refreshes(t, c.panels)
			counts := f.take()
			if health != c.health || issues != c.issues || c.tooMany != (err != nil) {
				t.Errorf("health %d, issues %d, error %v; want %d, %d; requests %v", health, issues, err, c.health, c.issues, counts)
			}
			if err != nil && !strings.Contains(err.Error(), "needs 1020 sites from the site health summaries API, the maximum is 800") {
				t.Errorf("error %v", err)
			}
			if n := counts["site-health"] + counts["siteHealthSummaries"] + counts["assuranceIssues"]; c.perRefresh > 0 && n != 4*c.perRefresh {
				t.Errorf("%d requests, want %d", n, 4*c.perRefresh)
			}
			// 500 sites: 25 full pages and an empty one, once per refresh.
			if c.maxNews && counts["siteHealthSummaries"] != 4*26 {
				t.Errorf("%d requests to siteHealthSummaries, want %d", counts["siteHealthSummaries"], 4*26)
			}
		})
	}
}

// F2, rule 3: a failure is an error for every query that needs the new API. The older API
// is not asked, and a column is never empty because of a failure.
func TestSiteHealth_FailureIsAnError(t *testing.T) {
	for _, status := range []int{400, 401, 403, 404, 405, 414, 429, 431, 500, 501, 502, 503, 504} {
		c := newHealthCC(t, 1, 2, 1)
		c.fail = failing("siteHealthSummaries", status)
		for _, q := range []string{newHealth + `}`, newHealth + `,"siteId":["` + fakeUUID(3) + `"]}`, `{"queryType":"siteHealth","siteType":["building","floor"]}`} {
			dr := c.ask(NewDatasource(), q)
			if dr.Error == nil || len(dr.Frames) > 0 || dr.Status != backend.StatusBadGateway || !strings.Contains(dr.Error.Error(), fmt.Sprint(status)) {
				t.Errorf("%d, %s: %d rows, error %v", status, q, frameRows(dr), dr.Error)
			}
		}
		if n := c.take()["site-health"]; n != 0 {
			t.Errorf("%d: %d requests to the older API", status, n)
		}
		// Saved queries do not notice the failure.
		if dr := c.ask(NewDatasource(), savedHealth+`}`); dr.Error != nil || frameRows(dr) != 3 || c.take()["siteHealthSummaries"] != 0 {
			t.Errorf("%d: saved query: %d rows, error %v", status, frameRows(dr), dr.Error)
		}
	}
	// A failure on the last page: no partial result.
	c := newHealthCC(t, 10, 40, 0)
	c.fail = func(api string, r *http.Request) int {
		if api == "siteHealthSummaries" && r.URL.Query().Get("offset") == "41" {
			return 500
		}
		return 0
	}
	if dr := c.ask(NewDatasource(), newHealth+`}`); dr.Error == nil || len(dr.Frames) > 0 {
		t.Errorf("last page: %d rows, error %v", frameRows(dr), dr.Error)
	}
	f := newFakeCC(t)
	f.SetHTML(epSiteHealthSummaries, true)
	if dr := healthQuery(t, f, map[string]any{"metrics": newMetric}); dr.Error == nil || len(f.Requests(epSiteHealthV1)) != 0 {
		t.Errorf("HTML: %v", dr.Error)
	}
}

// Rule 4: only an answer that means "this API does not exist" is remembered for all.
func TestSiteHealth_OnlyAbsenceIsShared(t *testing.T) {
	for status, want := range map[int]int{404: 1, 405: 1, 501: 1, 400: 5, 403: 5, 414: 5, 429: 5, 431: 5, 500: 5, 503: 5} {
		c := newHealthCC(t, 1, 2, 0)
		c.fail = failing("siteHealthSummaries", status)
		ds := NewDatasource()
		for range 5 {
			if dr := c.ask(ds, newHealth+`}`); dr.Error == nil || !strings.Contains(dr.Error.Error(), fmt.Sprint("returned ", status)) {
				t.Errorf("%d: error %v", status, dr.Error)
			}
		}
		if n := c.take()["siteHealthSummaries"]; n != want {
			t.Errorf("%d: %d requests, want %d", status, n, want)
		}
		// It works again: at once, except after an absence.
		c.fail = nil
		if dr := c.ask(ds, newHealth+`}`); (dr.Error != nil) != (want == 1) {
			t.Errorf("%d, works again: error %v", status, dr.Error)
		}
	}
}

// F4: a query that is too long is refused before it is sent and changes nothing for others.
func TestSec_SiteHealthLongQueryDoesNotAffectOthers(t *testing.T) {
	c := newHealthCC(t, 2, 3, 2)
	c.maxQuery = 7000 // the sandbox answers 431 there
	ds := NewDatasource()
	list := func(n, length int) string {
		var values []string
		for i := range n {
			values = append(values, fmt.Sprintf("%d%s", i, strings.Repeat("x", length)))
		}
		b, _ := json.Marshal(values)
		return string(b)
	}
	for _, length := range []int{100, 400, 505} {
		for _, q := range []string{newHealth + `,"siteId":` + list(50, length) + `}`, `{"siteId":` + list(50, length) + `}`} {
			c.take()
			dr := c.ask(ds, q)
			sent := c.take()
			if fits := length == 100; fits != (dr.Error == nil) || !fits && (sent["siteHealthSummaries"]+sent["assuranceIssues"] != 0 ||
				dr.Status != backend.StatusBadRequest || !strings.Contains(dr.Error.Error(), "too long for one request")) {
				t.Errorf("%d characters, %.60s: error %v, requests %v", length, q, dr.Error, sent)
			}
			for _, other := range []string{newHealth + `}`, newHealth + `,"siteType":"floor"}`, savedHealth + `}`} {
				if dr := c.ask(ds, other); dr.Error != nil || frameRows(dr) == 0 {
					t.Errorf("%s after a long query: %d rows, error %v", other, frameRows(dr), dr.Error)
				}
			}
		}
	}
	// The largest selections of the editor fit.
	uuids := func(n int) string {
		var values []string
		for i := range n {
			values = append(values, fakeUUID(1000+i))
		}
		b, _ := json.Marshal(values)
		return string(b)
	}
	for _, q := range []string{`{"networkDeviceId":` + uuids(125) + `}`, newHealth + `,"siteId":` + uuids(50) + `}`} {
		if dr := c.ask(ds, q); dr.Error != nil {
			t.Errorf("%.60s: %v", q, dr.Error)
		}
	}
}

// F5: a clear error long before the limit of a query (2 minutes).
func TestSiteHealth_LargeSystemFailsAtOnce(t *testing.T) {
	c := newHealthCC(t, 1000, 5000, 0)
	c.latency = 20 * time.Millisecond
	start := time.Now()
	dr := c.ask(NewDatasource(), newHealth+`}`)
	if n := c.take(); dr.Error == nil || dr.Status != backend.StatusBadRequest || !strings.Contains(dr.Error.Error(), "needs 6000 sites") || n["siteHealthSummaries"] != 0 || time.Since(start) > 10*time.Second {
		t.Errorf("error %v after %s, requests %v", dr.Error, time.Since(start), n)
	}
	// A part of it works: one area with five buildings.
	if dr := c.ask(NewDatasource(), newHealth+`,"siteId":["`+fakeUUID(2)+`"]}`); dr.Error != nil || frameRows(dr) != 6 {
		t.Errorf("one area: %d rows, error %v", frameRows(dr), dr.Error)
	}
	// Without the site list nobody knows the number: the pages are bounded.
	c.fail = failing("sites", 502)
	c.take()
	dr = c.ask(NewDatasource(), newHealth+`}`)
	if n := c.take()["siteHealthSummaries"]; dr.Error == nil || !strings.Contains(dr.Error.Error(), "more than 800 sites") || n != maxSummaryPages+1 {
		t.Errorf("no site list: error %v, %d requests", dr.Error, n)
	}
}

// F11: exactly the maximum is complete.
func TestSiteHealth_LargestResult(t *testing.T) {
	for _, list := range []int{0, 502} {
		c := newHealthCC(t, 100, maxSummaryRows-100, 0)
		c.fail = failing("sites", list)
		if dr := c.ask(NewDatasource(), newHealth+`}`); dr.Error != nil || frameRows(dr) != maxSummaryRows || frameHasNotice(dr, "complete") {
			t.Errorf("site list %d: %d rows, error %v", list, frameRows(dr), dr.Error)
		}
	}
}

func TestSummaryState_SharesRunningReads(t *testing.T) {
	c := newHealthCC(t, 10, 40, 0)
	c.latency, c.noCache = 50*time.Millisecond, true
	ds := NewDatasource()
	to := time.Now()
	ask := func(ctx context.Context, q string) backend.DataResponse {
		return c.askRange(ctx, ds, q, to.Add(-6*time.Hour), to)
	}
	c.ask(ds, newHealth+`,"siteId":["`+fakeUUID(2)+`"]}`) // loads the site list
	c.take()

	// 20 panels at once, also with other filters for the rows and other metrics.
	var wg sync.WaitGroup
	rows := make([]int, 20)
	for n := range rows {
		q := newHealth + `}`
		if n%2 == 1 {
			q = `{"queryType":"siteHealth","metrics":["p1IssueCount","siteType"]}`
		}
		wg.Go(func() { rows[n] = frameRows(ask(context.Background(), q)) })
	}
	wg.Wait()
	if n := c.take()["siteHealthSummaries"]; n != 3 || slices.ContainsFunc(rows, func(n int) bool { return n != 50 }) {
		t.Errorf("%d requests, want 3; rows %v", n, rows)
	}
	// Other filters and other times do not share.
	wg.Go(func() { ask(context.Background(), newHealth+`,"siteType":"area"}`) })
	wg.Go(func() { ask(context.Background(), newHealth+`,"siteType":"building"}`) })
	wg.Go(func() { c.askRange(context.Background(), ds, newHealth+`,"siteType":"area"}`, to.Add(-time.Hour), to) })
	wg.Wait()
	if n := c.take()["siteHealthSummaries"]; n != 1+3+1 {
		t.Errorf("different queries: %d requests, want 5", n)
	}

	// The first caller gives up: the second one still gets its rows.
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Millisecond)
	defer cancel()
	wg.Go(func() {
		if dr := ask(ctx, newHealth+`}`); dr.Error == nil {
			t.Error("cancelled query: no error")
		}
	})
	wg.Go(func() {
		time.Sleep(20 * time.Millisecond)
		if dr := ask(context.Background(), newHealth+`}`); dr.Error != nil || frameRows(dr) != 50 {
			t.Errorf("second caller: %d rows, error %v", frameRows(dr), dr.Error)
		}
	})
	wg.Wait()

	// All callers give up: the read stops, and a new query starts its own.
	c.take()
	ctx, cancel = context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	ask(ctx, newHealth+`}`)
	time.Sleep(200 * time.Millisecond)
	if n := c.take()["siteHealthSummaries"]; n != 1 {
		t.Errorf("after the only caller left: %d requests, want 1", n)
	}
	if dr := ask(context.Background(), newHealth+`}`); dr.Error != nil || frameRows(dr) != 50 {
		t.Errorf("after a cancelled read: %d rows, error %v", frameRows(dr), dr.Error)
	}
}

func TestSummaryState_TimeoutAndPanic(t *testing.T) {
	c := newHealthCC(t, 1, 1, 0)
	inst, err := newInstance(context.Background(), *c.pluginContext().DataSourceInstanceSettings)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	if _, err := inst.(*dsInstance).readSummaries(ctx, nil); err == nil || !strings.Contains(err.Error(), "did not return all sites within 60 seconds") {
		t.Errorf("deadline: %v", err)
	}
	var s summaryState
	_, _, err = s.fetch(context.Background(), "k", func(context.Context) ([]map[string]any, error) { panic("x") })
	if err == nil || !strings.Contains(err.Error(), "internal error") || len(s.running) != 0 {
		t.Errorf("panic: %v", err)
	}
}

// Rule 2 and 3: what no single API has is an error, with a way out.
func TestSiteHealth_MetricsOfDifferentAPIs(t *testing.T) {
	for q, want := range map[string]string{
		`"metrics":["networkHealthAverage","issueCount"]`:             "both the metric issueCount (site health summaries API) and the metric networkHealthAverage (site health API)",
		`"metrics":["networkHealthAverage"],"siteType":["floor"]`:     "both the site type floor (site health summaries API) and the metric networkHealthAverage (site health API)",
		`"metrics":["issueCount"],"siteName":["All Sites"]`:           "both the metric issueCount (site health summaries API) and the site All Sites (site health API)",
		`"metrics":["dnacInfo","ISSUECOUNT"],"siteType":["building"]`: "the metric ISSUECOUNT",
	} {
		c := newHealthCC(t, 1, 1, 1)
		dr := c.ask(NewDatasource(), `{"queryType":"siteHealth",`+q+`}`)
		if dr.Error == nil || dr.Status != backend.StatusBadRequest || !strings.Contains(dr.Error.Error(), want) || !strings.Contains(dr.Error.Error(), "two queries") || len(c.take()) != 0 {
			t.Errorf("%s: error %v", q, dr.Error)
		}
	}
}

// F3: a selected floor does not change what a saved query shows.
func TestSiteHealth_FloorSelectedWithScore(t *testing.T) {
	c := newHealthCC(t, 1, 1, 1) // 2 area, 3 building, 4 floor
	for _, metrics := range []string{`["networkHealthAverage"]`, `[]`, `["networkHealthAverage","clientCount"]`} {
		dr := c.ask(NewDatasource(), `{"queryType":"siteHealth","metrics":`+metrics+`,"siteId":["`+fakeUUID(3)+`","`+fakeUUID(4)+`"]}`)
		if dr.Error != nil || frameRows(dr) != 1 || fieldValues(t, dr, "networkHealthAverage")[0] != 77.0 {
			t.Errorf("%s: %d rows, error %v", metrics, frameRows(dr), dr.Error)
		}
	}
	if n := c.take()["siteHealthSummaries"]; n != 0 {
		t.Errorf("%d requests to siteHealthSummaries", n)
	}
	// Only a floor: nothing, as before, but with the reason.
	dr := c.ask(NewDatasource(), savedHealth+`,"siteId":["`+fakeUUID(4)+`"]}`)
	if dr.Error != nil || frameRows(dr) != 0 || !frameHasNotice(dr, "areas and buildings only") {
		t.Errorf("floor alone: %d rows, error %v", frameRows(dr), dr.Error)
	}
}

// F7: more than 50 selected sites show the same as fewer, also the floors among them.
func TestSiteHealth_ManySitesKeepFloors(t *testing.T) {
	c := newHealthCC(t, 1, 45, 6) // 2 area, 3-47 buildings, 48-53 floors
	for _, first := range []int{1, 2} {
		for _, last := range []int{50, 53} {
			var ids []string
			for n := first; n <= last; n++ {
				ids = append(ids, fakeUUID(n))
			}
			b, _ := json.Marshal(ids)
			for q, want := range map[string]int{
				newHealth + `,"siteId":` + string(b) + `,"siteName":` + string(b) + `}`: last - 1,
				savedHealth + `,"siteId":` + string(b) + `}`:                            46, // no floors
			} {
				if dr := c.ask(NewDatasource(), q); dr.Error != nil || frameRows(dr) != want {
					t.Errorf("sites %d to %d, %.70s: %d rows, error %v; want %d", first, last, q, frameRows(dr), dr.Error, want)
				}
			}
		}
	}
}

// F8: the parent site as a path, with both APIs.
func TestSiteHealth_ParentPath(t *testing.T) {
	c := newHealthCC(t, 2, 4, 0)
	for _, metric := range []string{"clientCount", "issueCount"} {
		for parent, want := range map[string]int{"Area 00000": 2, "Global/Area 00000": 2, "global/area 00001": 2, "Global/Nowhere": 0, "Global": 2} {
			dr := c.ask(NewDatasource(), fmt.Sprintf(`{"queryType":"siteHealth","metrics":[%q],"parentSiteName":%q}`, metric, parent))
			if dr.Error != nil || frameRows(dr) != want {
				t.Errorf("%s, parent %s: %d rows, error %v; want %d", metric, parent, frameRows(dr), dr.Error, want)
			}
		}
	}
	c.fail = failing("sites", 502)
	if dr := c.ask(NewDatasource(), savedHealth+`,"parentSiteName":"Global/Area 00000"}`); dr.Error == nil {
		t.Error("no site list: the path cannot be found, but there is no error")
	}
}

// F9: a site name with "/".
func TestSiteHealth_NameWithSlash(t *testing.T) {
	c := newHealthCC(t, 1, 1, 0)
	n := c.add(2, "Lab/East", "building")
	for _, metric := range []string{"clientCount", "issueCount"} {
		dr := c.ask(NewDatasource(), fmt.Sprintf(`{"queryType":"siteHealth","metrics":[%q,"parentSiteName"],"siteId":[%q],"parentSiteName":"Area 00000"}`, metric, fakeUUID(n)))
		if dr.Error != nil || frameRows(dr) != 1 || fieldValues(t, dr, "siteName")[0] != "Lab/East" || fieldValues(t, dr, "parentSiteName")[0] != "Area 00000" {
			t.Errorf("%s: %d rows, error %v", metric, frameRows(dr), dr.Error)
		}
	}
}

// F10: a site list that hangs delays saved queries not at all, and new ones once.
func TestSiteHealth_HangingSiteList(t *testing.T) {
	c := newHealthCC(t, 1, 2, 0)
	c.hangSites = true
	ds := NewDatasource()
	for n, step := range []struct {
		query string
		most  time.Duration
	}{
		{savedHealth, time.Second},
		{newHealth, siteLookupTimeout + time.Second},
		{newHealth, time.Second},
		{savedHealth, time.Second},
	} {
		start := time.Now()
		dr := c.ask(ds, step.query+`,"siteId":["`+fakeUUID(3)+`"]}`)
		if d := time.Since(start); dr.Error != nil || frameRows(dr) != 1 || d > step.most {
			t.Errorf("query %d: %d rows, error %v after %s", n, frameRows(dr), dr.Error, d)
		}
	}
	// A name still works, compared with the rows.
	if dr := c.ask(ds, newHealth+`,"siteName":["Building 00001"]}`); dr.Error != nil || frameRows(dr) != 1 {
		t.Errorf("name: %d rows, error %v", frameRows(dr), dr.Error)
	}
}

// The path column needs the site list. Without it the column would be empty.
func TestSiteHealth_PathColumnOfOlderAPI(t *testing.T) {
	c := newHealthCC(t, 1, 1, 0)
	c.totals = true
	const q = `{"queryType":"siteHealth","metrics":["siteHierarchy","networkHealthAverage"]}`
	if dr := c.ask(NewDatasource(), q); dr.Error != nil || frameRows(dr) != 4 || !slices.Contains(fieldValues(t, dr, "siteHierarchy"), any("Global/Area 00000/Building 00000")) {
		t.Errorf("%d rows, error %v", frameRows(dr), dr.Error)
	}
	c.fail = failing("sites", 502)
	if dr := c.ask(NewDatasource(), q); dr.Error == nil || !strings.Contains(dr.Error.Error(), "siteHierarchy needs the site list") {
		t.Errorf("no site list: error %v", dr.Error)
	}
}

// summariesServer answers siteHealthSummaries with body and has no site list.
func summariesServer(t *testing.T, body func(offset int) string) backend.PluginContext {
	srv := revServer(t, func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/siteHealthSummaries") {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		var offset int
		_, _ = fmt.Sscan(r.URL.Query().Get("offset"), &offset)
		_, _ = fmt.Fprint(w, body(offset))
	})
	return secPC(1, 1, "u", srv.URL, false, tokenOnly)
}

// summaryRows returns n rows, the first one with the number from.
func summaryRows(from, n int, fields string) string {
	var out []string
	for i := from; i < from+n; i++ {
		out = append(out, fmt.Sprintf(`{"id":%q,"siteHierarchy":"Global/B%d","siteHierarchyId":"%s/%s","siteType":"building"%s}`, fakeUUID(i), i, fakeUUID(1), fakeUUID(i), fields))
	}
	return strings.Join(out, ",")
}

// An answer with status 200 that is not the full truth is an error (ADR-0018): alert rules
// do not see notices.
func TestSiteHealth_IncompleteAnswerIsAnError(t *testing.T) {
	const p1 = `,"p1IssueCount":1`
	rows := func(n int, fields, more string) func(int) string {
		return func(offset int) string {
			return `{"response":[` + summaryRows(100+offset, n, fields) + `]` + more + `}`
		}
	}
	// 20 rows on the first page, then last.
	twoPages := func(last int, more string) func(int) string {
		return func(offset int) string {
			if offset == 1 {
				return rows(20, p1, more)(offset)
			}
			return rows(last, p1, more)(offset)
		}
	}
	for _, c := range []struct {
		name    string
		metrics string
		body    func(offset int) string
		rows    int
		err     string
	}{
		{"null instead of a list", `"p1IssueCount"`, func(int) string { return `{"response":null}` }, 0, "did not return a list of sites"},
		{"empty, but more sites", `"p1IssueCount"`, rows(0, "", `,"page":{"count":60}`), 0, "complete list"},
		{"short first page", `"p1IssueCount"`, rows(10, p1, `,"page":{"limit":10,"count":60}`), 0, "complete list"},
		{"short last page", `"p1IssueCount"`, twoPages(5, `,"page":{"count":26}`), 0, "complete list"},
		{"empty last page", `"p1IssueCount"`, twoPages(0, `,"page":{"count":60}`), 0, "complete list"},
		{"page before the list", `"p1IssueCount"`, func(int) string { return `{"page":{"count":2},"response":[` + summaryRows(100, 1, p1) + `]}` }, 0, "complete list"},
		{"metric in no row", `"clientCount","p1IssueCount"`, rows(3, `,"clientCount":1`, ``), 0, "returned no p1IssueCount"},
		{"other name of a metric in no row", `"p1IssueCount","numberOfClients"`, rows(3, p1+`,"wiredClientCount":4`, ``), 0, "returned no numberOfClients"},
		{"error object in the list", `"p1IssueCount"`, func(int) string { return `{"response":[{"errorCode":5000}]}` }, 0, "returned no p1IssueCount"},

		{"complete", `"p1IssueCount"`, twoPages(5, `,"page":{"count":25}`), 25, ""},
		{"count of the page only", `"p1IssueCount"`, twoPages(5, `,"page":{"count":5}`), 25, ""},
		{"no count", `"p1IssueCount"`, twoPages(5, ``), 25, ""},
		{"count is no number", `"p1IssueCount"`, rows(3, p1, `,"page":{"count":"many"}`), 3, ""},
		{"page is no object", `"p1IssueCount"`, rows(3, p1, `,"page":[1]`), 3, ""},
		{"no sites", `"p1IssueCount"`, rows(0, "", `,"page":{"count":0}`), 0, ""},
		{"null", `"p1IssueCount"`, rows(3, `,"p1IssueCount":null`, ``), 3, ""},
		{"null next to similar values", `"p1IssueCount","clientCount"`, rows(3, p1+`,"clientCount":null,"wiredClientCount":4`, ``), 3, ""},
		// As the specification has it for areas and floors.
		{"null coordinates", `"p1IssueCount","LATITUDE"`, rows(3, p1+`,"latitude":null`, ``), 3, ""},
	} {
		dr := secQuery(context.Background(), NewDatasource(), summariesServer(t, c.body), `{"queryType":"siteHealth","metrics":[`+c.metrics+`]}`)
		if c.err != "" {
			if dr.Error == nil || len(dr.Frames) > 0 || dr.Status != backend.StatusBadGateway || !strings.Contains(dr.Error.Error(), c.err) {
				t.Errorf("%s: %d rows, error %v; want %q", c.name, frameRows(dr), dr.Error, c.err)
			}
			continue
		}
		if dr.Error != nil || frameRows(dr) != c.rows {
			t.Errorf("%s: %d rows, error %v; want %d", c.name, frameRows(dr), dr.Error, c.rows)
			continue
		}
		if strings.HasPrefix(c.name, "null") {
			names := columnNames(dr)
			if name := names[len(names)-1]; !isEmptyColumn(dr.Frames[0], name) {
				t.Errorf("%s: %s has values", c.name, name)
			}
		}
	}
}

// A server that repeats a page never says that the list ends.
func TestSiteHealth_RepeatedPageIsAnError(t *testing.T) {
	pc := summariesServer(t, func(int) string { return `{"response":[` + summaryRows(100, 20, `,"p1IssueCount":1`) + `]}` })
	dr := secQuery(context.Background(), NewDatasource(), pc, `{"queryType":"siteHealth","metrics":["p1IssueCount"]}`)
	if dr.Error == nil || len(dr.Frames) > 0 || !strings.Contains(dr.Error.Error(), "complete list") {
		t.Errorf("%d rows, error %v", frameRows(dr), dr.Error)
	}
}

// A new caller must not wait for a read that was cancelled because its callers left.
func TestSummaryState_DoesNotJoinACancelledRead(t *testing.T) {
	var s summaryState
	started, stop := make(chan struct{}), make(chan struct{})
	defer close(stop)
	ctx, cancel := context.WithCancel(context.Background())
	go func() { <-started; cancel() }()
	// This read notices the cancellation late.
	_, _, err := s.fetch(ctx, "k", func(context.Context) ([]map[string]any, error) {
		close(started)
		<-stop
		return nil, context.Canceled
	})
	if err == nil {
		t.Fatal("the caller that left got no error")
	}
	ctx, cancel = context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	rows, _, err := s.fetch(ctx, "k", func(context.Context) ([]map[string]any, error) { return []map[string]any{{"siteId": "x"}}, nil })
	if err != nil || len(rows) != 1 {
		t.Errorf("%d rows, error %v", len(rows), err)
	}
}

// "*" selects no site, as with the older API (TestFilters_StarOf150).
func TestSiteHealth_StarWithSummaries(t *testing.T) {
	c := newSavedCC(t)
	for q, want := range map[string]int{
		`"siteId":["*"]`:                             0,
		`"siteId":["*"],"siteName":["*"]`:            -1, // an error: no such name
		`"siteId":["*"],"siteName":["HQ"]`:           2,
		`"siteId":["` + fakeUUID(4) + `","*"]`:       1,
		`"siteId":["*","` + fakeUUID(3) + `"]`:       2, // Wien and its HQ
		`"siteName":["*"]`:                           -1,
		`"siteId":["*"],"parentSiteName":"Graz"`:     0,
		`"parentSiteName":"*"`:                       0,
		`"siteId":["*"],"siteType":["floor","area"]`: 0,
	} {
		dr := c.ask(NewDatasource(), newHealth+`,`+q+`}`)
		if (dr.Error != nil) != (want < 0) || frameRows(dr) != max(want, 0) {
			t.Errorf("%s: %d rows, error %v; want %d", q, frameRows(dr), dr.Error, want)
		}
	}
}

// F12: the frame says which API answered.
func TestSiteHealth_FrameNamesTheAPI(t *testing.T) {
	c := newHealthCC(t, 1, 1, 0)
	for q, want := range map[string]string{
		savedHealth + `}`:                               "/dna/intent/api/v1/site-health",
		savedHealth + `,"siteId":["` + "x" + `"]}`:      "/dna/intent/api/v1/site-health",
		newHealth + `}`:                                 "/dna/data/api/v1/siteHealthSummaries",
		newHealth + `,"parentSiteName":"Nowhere"}`:      "/dna/data/api/v1/siteHealthSummaries",
		`{"queryType":"siteHealth","siteType":"floor"}`: "/dna/data/api/v1/siteHealthSummaries",
	} {
		dr := c.ask(NewDatasource(), q)
		if dr.Error != nil || dr.Frames[0].Meta == nil || !strings.HasSuffix(dr.Frames[0].Meta.ExecutedQueryString, want) {
			t.Errorf("%s: error %v, frames %+v", q, dr.Error, dr.Frames)
		}
	}
}
