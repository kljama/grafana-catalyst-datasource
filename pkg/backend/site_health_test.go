package backend

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
)

// healthQuery runs a site health query against f.
func healthQuery(t *testing.T, f *fakeCC, q map[string]any) backend.DataResponse {
	t.Helper()
	q["queryType"] = "siteHealth"
	return f.runQuery(t, NewDatasource(), "u", q)
}

// healthPaths returns the full paths of the rows, sorted.
func healthPaths(t *testing.T, f *fakeCC, dr backend.DataResponse) []string {
	t.Helper()
	if frameRows(dr) == 0 {
		return nil
	}
	var out []string
	for _, id := range fieldValues(t, dr, "siteId") {
		out = append(out, strings.TrimPrefix(f.nameHierarchy(f.siteWithID(id.(string))), "Global/Österreich"))
	}
	slices.Sort(out)
	return out
}

func columnNames(dr backend.DataResponse) []string {
	var out []string
	for _, f := range dr.Frames[0].Fields {
		out = append(out, f.Name)
	}
	return out
}

// newMetric is only in siteHealthSummaries, oldMetric only in site-health (ADR-0015).
var newMetric, oldMetric = []string{"issueCount"}, []string{"networkHealthAverage"}

// Which API answers a query, and with which site types.
func TestSiteHealth_Source(t *testing.T) {
	both := []string{"area", "building"}
	for _, c := range []struct {
		name  string
		query map[string]any
		types []string // of the summaries request; nil: the older API is used
	}{
		{"all metrics", map[string]any{}, nil},
		{"metric with the same meaning in both", map[string]any{"metrics": []string{"clientCount", "numberOfWiredClients", "siteType", "parentSiteName"}}, both},
		{"any case", map[string]any{"metrics": []string{"NUMBEROFWIREDCLIENTS"}}, both},
		{"new metric", map[string]any{"metrics": newMetric}, both},
		{"health score", map[string]any{"metrics": oldMetric}, nil},
		{"new and old", map[string]any{"metrics": []string{"issueCount", "networkHealthAverage"}}, nil},
		{"unknown metric", map[string]any{"metrics": []string{"somethingElse"}}, nil},
		{"type", map[string]any{"metrics": newMetric, "siteType": "BUILDING"}, []string{"building"}},
		{"types", map[string]any{"metrics": newMetric, "siteType": []string{"Area", "floor"}}, []string{"area", "floor"}},
		{"types as text", map[string]any{"metrics": newMetric, "siteType": "BUILDING, AREA"}, both},
		{"all value", map[string]any{"metrics": newMetric, "siteType": []string{"*"}}, both},
		{"floors, all metrics", map[string]any{"siteType": "floor"}, []string{"floor"}},
		{"floors, health score", map[string]any{"siteType": "floor", "metrics": oldMetric}, []string{"floor"}},
		{"total row", map[string]any{"metrics": newMetric, "siteName": []string{"All Sites"}}, nil},
	} {
		f := newFakeCC(t)
		dr := healthQuery(t, f, c.query)
		if dr.Error != nil {
			// The default data of the fake has no total row.
			if c.name != "total row" {
				t.Errorf("%s: %v", c.name, dr.Error)
			}
		}
		reqs, old := f.Requests(epSiteHealthSummaries), f.Requests(epSiteHealthV1)
		if (len(reqs) > 0) != (c.types != nil) || (len(old) > 0) != (c.types == nil) {
			t.Errorf("%s: %d new and %d old requests", c.name, len(reqs), len(old))
			continue
		}
		for _, r := range reqs {
			got := slices.Sorted(slices.Values(r.Query["siteType"]))
			if !slices.Equal(got, c.types) || r.Query.Get("sortBy") != "siteHierarchy" || r.Query.Get("order") != "asc" || r.Query.Get("limit") != "20" {
				t.Errorf("%s: request %v, want types %v", c.name, r.Query, c.types)
			}
		}
	}
}

// Both APIs give the same rows for the same filter.
func TestSiteHealth_SiteFilter(t *testing.T) {
	const missing = "99d370e2-dad1-41c2-9730-e08f62cb53a0"
	all := []string{"", "/Graz", "/Graz/HQ", "/Wien", "/Wien/HQ"}
	for _, c := range []struct {
		name  string
		query map[string]any
		want  []string
	}{
		{"none", map[string]any{}, all},
		{"Global", map[string]any{"siteId": []string{fakeUUID(1)}}, all},
		{"Global by name", map[string]any{"siteName": []string{"Global"}}, all},
		{"all value", map[string]any{"siteId": []string{"*"}}, all},
		{"country: all levels below", map[string]any{"siteId": []string{fakeUUID(2)}}, all},
		{"area", map[string]any{"siteId": []string{fakeUUID(3)}}, []string{"/Wien", "/Wien/HQ"}},
		// The picker saves the names too. The other HQ has the same name.
		{"building with its name", map[string]any{"siteId": []string{fakeUUID(4)}, "siteName": []string{"HQ"}}, []string{"/Wien/HQ"}},
		{"upper case", map[string]any{"siteId": []string{strings.ToUpper(fakeUUID(4))}}, []string{"/Wien/HQ"}},
		{"two sites", map[string]any{"siteId": []string{fakeUUID(4), fakeUUID(6)}}, []string{"/Graz", "/Graz/HQ", "/Wien/HQ"}},
		{"names", map[string]any{"siteName": []string{"HQ"}}, []string{"/Graz/HQ", "/Wien/HQ"}},
		{"a part of a path", map[string]any{"siteName": []string{"Graz/HQ"}}, []string{"/Graz/HQ"}},
		{"type", map[string]any{"siteId": []string{fakeUUID(3)}, "siteType": "AREA"}, []string{"/Wien"}},
		{"parent name", map[string]any{"parentSiteName": "Wien"}, []string{"/Wien/HQ"}},
		{"parent is not a grandparent", map[string]any{"parentSiteName": "Österreich"}, []string{"/Graz", "/Wien"}},
		{"parent ID", map[string]any{"parentSiteId": fakeUUID(6)}, []string{"/Graz/HQ"}},
		{"site and parent", map[string]any{"siteName": []string{"HQ"}, "parentSiteName": "Graz"}, []string{"/Graz/HQ"}},
		{"deleted site", map[string]any{"siteId": []string{missing}}, nil},
	} {
		for source, metrics := range map[string][]string{"new": newMetric, "old": oldMetric} {
			if source == "old" && c.name == "a part of a path" {
				continue // its rows have no path
			}
			f := newFakeCC(t)
			q := map[string]any{"metrics": metrics}
			for k, v := range c.query {
				q[k] = v
			}
			dr := healthQuery(t, f, q)
			if got := healthPaths(t, f, dr); dr.Error != nil || !slices.Equal(got, c.want) {
				t.Errorf("%s, %s API: %q, error %v; want %q", c.name, source, got, dr.Error, c.want)
			}
			if c.name == "deleted site" && !frameHasNotice(dr, "1 of 1 selected sites are not in the site list") {
				t.Errorf("%s, %s API: no notice", c.name, source)
			}
		}
	}
}

// The server filters by site, so a large system needs few requests.
func TestSiteHealth_FilterIsSentToTheServer(t *testing.T) {
	for query, want := range map[string][]string{
		`"siteId":["` + fakeUUID(3) + `"]`:         {"*" + fakeUUID(3) + "*"},
		`"siteName":["HQ"]`:                        {"*" + fakeUUID(4) + "*", "*" + fakeUUID(7) + "*"},
		`"parentSiteName":"Graz"`:                  {"*" + fakeUUID(6) + "*"},
		`"parentSiteId":"` + fakeUUID(6) + `"`:     {"*" + fakeUUID(6) + "*"},
		`"siteId":["$missing"]`:                    {"$missing"},
		`"siteName":["Österreich/Graz"]`:           nil, // compared with the rows
		`"siteId":["` + fakeUUID(1) + `","x y&z"]`: nil,
	} {
		f := newFakeCC(t)
		dr := secQuery(context.Background(), NewDatasource(), f.pluginContext("u"), `{"queryType":"siteHealth","metrics":["issueCount"],`+query+`}`)
		reqs := f.Requests(epSiteHealthSummaries)
		if dr.Error != nil || len(reqs) != 1 || !slices.Equal(reqs[0].Query["siteHierarchyId"], want) {
			t.Errorf("%s: error %v, requests %v; want %q", query, dr.Error, reqs, want)
		}
	}
}

func TestSiteHealth_Floors(t *testing.T) {
	floor := fakeUUID(5)
	for _, c := range []struct {
		name  string
		query map[string]any
		want  []string
	}{
		{"type", map[string]any{"siteType": []string{"floor"}}, []string{"/Graz/HQ/Floor 1", "/Wien/HQ/Floor 1"}},
		{"a selected floor needs no type", map[string]any{"siteId": []string{floor}}, []string{"/Wien/HQ/Floor 1"}},
		{"floor by path", map[string]any{"siteName": []string{"Global/Österreich/Wien/HQ/Floor 1"}}, []string{"/Wien/HQ/Floor 1"}},
		// Without a type, only selected floors are shown: sums stay as they were.
		{"floor and another building", map[string]any{"siteId": []string{floor, fakeUUID(7)}}, []string{"/Graz/HQ", "/Wien/HQ/Floor 1"}},
		{"floors of an area", map[string]any{"siteId": []string{fakeUUID(3)}, "siteType": []string{"floor"}}, []string{"/Wien/HQ/Floor 1"}},
	} {
		f := newFakeCC(t)
		c.query["metrics"] = newMetric
		dr := healthQuery(t, f, c.query)
		if got := healthPaths(t, f, dr); dr.Error != nil || !slices.Equal(got, c.want) {
			t.Errorf("%s: %q, error %v; want %q", c.name, got, dr.Error, c.want)
		}
	}
	// The site list is down: nobody knows that the ID is a floor.
	f := newFakeCC(t)
	f.SetStatus(epSites, 502)
	dr := healthQuery(t, f, map[string]any{"siteId": []string{floor}, "metrics": newMetric})
	if got := healthPaths(t, f, dr); dr.Error != nil || !slices.Equal(got, []string{"/Wien/HQ/Floor 1"}) {
		t.Errorf("site list is down: %q, %v", got, dr.Error)
	}
}

// Saved metric names keep their column and get the value of the new API.
func TestSiteHealth_SavedNamesKeepTheirColumns(t *testing.T) {
	f := newFakeCC(t)
	metrics := []string{"clientCount", "numberOfClients", "numberOfWiredClients", "totalNumberOfActiveWirelessClients", "healthyNetworkDevicePercentage",
		"healthyClientsPercentage", "numberOfNetworkDevice", "wiredClientCount", "siteType", "parentSiteName", "siteHierarchy"}
	dr := healthQuery(t, f, map[string]any{"metrics": metrics, "siteId": []string{fakeUUID(4)}})
	if dr.Error != nil || frameRows(dr) != 1 {
		t.Fatalf("%d rows, error %v", frameRows(dr), dr.Error)
	}
	if got, want := columnNames(dr), append([]string{"siteName", "siteId"}, metrics...); !slices.Equal(got, want) {
		t.Errorf("columns %v, want %v", got, want)
	}
	for name, want := range map[string]any{
		"siteName": "HQ", "clientCount": 120.0, "numberOfClients": 120.0, "numberOfWiredClients": 40.0, "totalNumberOfActiveWirelessClients": 80.0,
		"healthyNetworkDevicePercentage": 83.0, "healthyClientsPercentage": 87.0, "numberOfNetworkDevice": 8.0, "wiredClientCount": 40.0,
		"siteType": "building", "parentSiteName": "Wien", "siteHierarchy": "Global/Österreich/Wien/HQ",
	} {
		if got := fieldValues(t, dr, name)[0]; got != want {
			t.Errorf("%s = %v, want %v", name, got, want)
		}
	}
	if dr.Frames[0].Meta != nil {
		t.Errorf("notices %+v", dr.Frames[0].Meta.Notices)
	}
}

// Every pair of the table must exist in the documented fields of its API.
func TestSiteHealth_MetricTable(t *testing.T) {
	for old, name := range summaryFieldOf {
		if !slices.Contains(fakeSummaryAttributes, name) {
			t.Errorf("%s: siteHealthSummaries has no attribute %q", old, name)
		}
		if !slices.Contains(fakeSiteHealthFields, old) {
			t.Errorf("site-health has no field %q", old)
		}
	}
	for _, name := range fakeSummaryAttributes {
		if name != "id" && !isSummaryMetric(name) {
			t.Errorf("attribute %q is not known", name)
		}
	}
	for _, name := range fakeSiteHealthFields {
		if !isSiteHealthMetric(name) {
			t.Errorf("field %q is not known", name)
		}
	}
}

// A value that an API does not have is empty and has a notice. It is never replaced by
// a similar value.
func TestSiteHealth_MissingMetricIsEmptyWithNotice(t *testing.T) {
	for _, c := range []struct {
		name         string
		query        map[string]any
		empty, given string
		notice       string
	}{
		{"old and new", map[string]any{"metrics": []string{"networkHealthAverage", "issueCount", "numberOfClients"}}, "issueCount", "numberOfClients", "site health API has no metric issueCount"},
		{"floor", map[string]any{"siteType": "floor", "metrics": []string{"networkHealthAccess", "clientCount"}}, "networkHealthAccess", "clientCount", "site health summaries API has no metric networkHealthAccess"},
		{"unknown", map[string]any{"metrics": []string{"healthScore", "wiredClientCount"}}, "healthScore", "wiredClientCount", "site health API has no metric healthScore"},
	} {
		dr := healthQuery(t, newFakeCC(t), c.query)
		if dr.Error != nil || frameRows(dr) == 0 {
			t.Errorf("%s: %d rows, %v", c.name, frameRows(dr), dr.Error)
			continue
		}
		empty, _ := dr.Frames[0].FieldByName(c.empty)
		given, _ := dr.Frames[0].FieldByName(c.given)
		if empty == nil || given == nil || !empty.NilAt(0) || given.NilAt(0) || !frameHasNotice(dr, c.notice) {
			t.Errorf("%s: columns %v, meta %+v", c.name, columnNames(dr), dr.Frames[0].Meta)
		}
	}
	// An alias must not show the number of healthy clients as the number of clients.
	f := newFakeCC(t)
	f.LegacySiteHealth = []map[string]any{{"siteId": "a", "siteName": "A", "siteType": "area", "wiredGoodClients": 7.0, "numberOfWiredClients": nil, "networkHealthAverage": 1.0}}
	dr := healthQuery(t, f, map[string]any{"metrics": []string{"numberOfWiredClients", "networkHealthAverage"}})
	if v := dr.Frames[0].Fields[2]; dr.Error != nil || !v.NilAt(0) {
		t.Errorf("numberOfWiredClients = %v, want empty", v.At(0))
	}
}

// All metrics together with floors: the old names first, new columns at the end.
func TestSiteHealth_AllMetricsOfFloors(t *testing.T) {
	dr := healthQuery(t, newFakeCC(t), map[string]any{"siteType": []string{"building", "floor"}})
	if dr.Error != nil || frameRows(dr) != 4 {
		t.Fatalf("%d rows, %v", frameRows(dr), dr.Error)
	}
	names := columnNames(dr)
	old, added := slices.Index(names, "wlcDeviceTotalCount"), slices.Index(names, "accessDeviceGoodHealthPercentage")
	if names[0] != "siteName" || names[1] != "siteId" || old < 0 || added < old || !slices.Contains(names[added:], "siteHierarchy") || !slices.Contains(names[added:], "issueCount") {
		t.Errorf("columns %v", names)
	}
	if slices.Contains(names, "networkHealthAverage") {
		t.Error("a column that the API cannot fill")
	}
}

// The rows " All Sites" and " All Buildings" add up the others (lab sample
// sitehealth-v1-200-*.json).
func TestSiteHealth_TotalRows(t *testing.T) {
	totals := []map[string]any{
		{"siteName": " All Sites", "siteId": "", "siteType": "area", "numberOfNetworkDevice": 4.0, "networkHealthAverage": 100.0},
		{"siteName": " All Buildings", "siteId": " All Buildings", "siteType": "building", "numberOfNetworkDevice": 4.0, "networkHealthAverage": 100.0},
	}
	f := newFakeCC(t)
	real := map[string]any{"siteName": "All Sites", "siteId": fakeUUID(77), "siteType": "area", "networkHealthAverage": 50.0}
	f.LegacySiteHealth = append(append(f.defaultLegacySiteHealth(), totals...), real)
	for query, want := range map[string]int{
		`{"queryType":"siteHealth"}`:                                  6, // 5 sites and the one that is really called so
		`{"queryType":"siteHealth","siteId":["` + fakeUUID(1) + `"]}`: 6,
		`{"queryType":"siteHealth","siteName":["All Buildings"]}`:     1,
		`{"queryType":"siteHealth","siteName":["all sites"]}`:         2,
		`{"queryType":"siteHealth","siteName":["Wien","All Sites"]}`:  4,
	} {
		dr := secQuery(context.Background(), NewDatasource(), f.pluginContext("u"), query)
		if dr.Error != nil || frameRows(dr) != want {
			t.Errorf("%s: %d rows, error %v; want %d", query, frameRows(dr), dr.Error, want)
		}
	}
	// The sandbox: devices without a site are only in the totals.
	f = newFakeCC(t)
	f.LegacySiteHealth = totals
	dr := healthQuery(t, f, map[string]any{})
	if dr.Error != nil || frameRows(dr) != 0 || !frameHasNotice(dr, "only totals for all sites") {
		t.Errorf("only totals: %d rows, error %v, %+v", frameRows(dr), dr.Error, dr.Frames)
	}
}

// If the new API fails, saved panels go on with the older one, with a notice.
func TestSiteHealth_Fallback(t *testing.T) {
	const notice = "The older site health API is used instead"
	for _, status := range []int{400, 401, 403, 404, 405, 500, 502, 503} {
		f := newFakeCC(t)
		f.SetStatus(epSiteHealthSummaries, status)
		dr := healthQuery(t, f, map[string]any{"metrics": []string{"wiredClientCount", "siteHierarchy", "issueCount"}, "siteId": []string{fakeUUID(4)}})
		if dr.Error != nil || frameRows(dr) != 1 || !frameHasNotice(dr, notice) || !frameHasNotice(dr, fmt.Sprint("returned ", status)) || !frameHasNotice(dr, "no metric issueCount") {
			t.Errorf("%d: %d rows, error %v", status, frameRows(dr), dr.Error)
			continue
		}
		if a, b := fieldValues(t, dr, "wiredClientCount")[0], fieldValues(t, dr, "siteHierarchy")[0]; a != 40.0 || b != "Global/Österreich/Wien/HQ" {
			t.Errorf("%d: %v, %v", status, a, b)
		}
	}
	f := newFakeCC(t)
	f.SetHTML(epSiteHealthSummaries, true)
	if dr := healthQuery(t, f, map[string]any{"metrics": newMetric}); dr.Error != nil || !frameHasNotice(dr, notice) {
		t.Errorf("HTML: %v", dr.Error)
	}

	// A second attempt would only add load.
	f = newFakeCC(t)
	f.RateLimit(epSiteHealthSummaries, 5, "60")
	if dr := healthQuery(t, f, map[string]any{"metrics": newMetric}); dr.Error == nil || len(f.Requests(epSiteHealthV1)) != 0 {
		t.Errorf("429: error %v, %d old requests", dr.Error, len(f.Requests(epSiteHealthV1)))
	}
	// Floors are not in the older API.
	f = newFakeCC(t)
	f.SetStatus(epSiteHealthSummaries, 500)
	if dr := healthQuery(t, f, map[string]any{"siteType": "floor"}); dr.Error == nil || len(f.Requests(epSiteHealthV1)) != 0 {
		t.Errorf("floors: error %v", dr.Error)
	}
	if dr := healthQuery(t, f, map[string]any{"siteType": []string{"building", "floor"}}); dr.Error != nil || frameRows(dr) != 2 || !frameHasNotice(dr, "Floors are missing") {
		t.Errorf("buildings and floors: %d rows, error %v", frameRows(dr), dr.Error)
	}
	// Both fail: both reasons.
	f.SetStatus(epSiteHealthV1, 403)
	dr := healthQuery(t, f, map[string]any{"metrics": newMetric})
	if dr.Error == nil || dr.Status != backend.StatusBadGateway || !strings.Contains(dr.Error.Error(), "summaries API returned 500") || !strings.Contains(dr.Error.Error(), "site health API returned 403") {
		t.Errorf("both fail: %v", dr.Error)
	}
}

// A broken API is not asked again with every query. A 400 can depend on the query.
func TestSiteHealth_FallbackIsRemembered(t *testing.T) {
	for status, want := range map[int]int{404: 1, 500: 1, 400: 5} {
		f := newFakeCC(t)
		f.SetStatus(epSiteHealthSummaries, status)
		ds := NewDatasource()
		for range 5 {
			dr := f.runQuery(t, ds, "u", map[string]any{"queryType": "siteHealth", "metrics": newMetric})
			if dr.Error != nil || !frameHasNotice(dr, fmt.Sprint("returned ", status)) {
				t.Errorf("%d: %v", status, dr.Error)
			}
		}
		if n := len(f.Requests(epSiteHealthSummaries)); n != want {
			t.Errorf("%d: %d requests, want %d", status, n, want)
		}
	}
}

func TestSiteHealth_Time(t *testing.T) {
	now := time.Now()
	day := 24 * time.Hour
	for _, c := range []struct {
		name       string
		from, to   time.Time
		start, end time.Time // zero: not sent
		notice     bool
	}{
		{"until now", now.Add(-6 * time.Hour), now, now.Add(-6 * time.Hour), time.Time{}, false},
		{"history", now.Add(-10 * day), now.Add(-9 * day), now.Add(-10 * day), now.Add(-9 * day), false},
		{"long history", now.Add(-400 * day), now.Add(-day), now.Add(-day).Add(-maxIssueRange), now.Add(-day), true},
		{"a year until now", now.Add(-365 * day), now, now.Add(-maxIssueRange), time.Time{}, true},
	} {
		f := newFakeCC(t)
		q := []byte(`{"queryType":"siteHealth","metrics":["issueCount"]}`)
		resp, err := NewDatasource().QueryData(context.Background(), &backend.QueryDataRequest{PluginContext: f.pluginContext("u"),
			Queries: []backend.DataQuery{{RefID: "A", TimeRange: backend.TimeRange{From: c.from, To: c.to}, JSON: q}}})
		if err != nil {
			t.Fatal(err)
		}
		reqs := f.Requests(epSiteHealthSummaries)
		if len(reqs) != 1 {
			t.Errorf("%s: %d requests", c.name, len(reqs))
			continue
		}
		for name, want := range map[string]time.Time{"startTime": c.start, "endTime": c.end} {
			var ms int64
			_, _ = fmt.Sscan(reqs[0].Query.Get(name), &ms)
			if want.IsZero() != !reqs[0].Query.Has(name) || !want.IsZero() && time.UnixMilli(ms).Sub(want).Abs() > 5*time.Second {
				t.Errorf("%s: %s = %q, want %v", c.name, name, reqs[0].Query.Get(name), want.UnixMilli())
			}
		}
		if got := frameHasNotice(resp.Responses["A"], "last 180 days"); got != c.notice {
			t.Errorf("%s: notice %v", c.name, got)
		}
	}
}

func TestSiteHealth_SummariesPaging(t *testing.T) {
	f := newFakeCC(t)
	for n := 100; n < 145; n++ {
		f.Sites = append(f.Sites, fakeSite{ID: fakeUUID(n), ParentID: fakeUUID(6), Name: fmt.Sprint("B", n), Type: "building"})
	}
	dr := healthQuery(t, f, map[string]any{"metrics": newMetric})
	if n := len(f.Requests(epSiteHealthSummaries)); dr.Error != nil || frameRows(dr) != 50 || n != 3 {
		t.Errorf("%d rows, %d requests, error %v; want 50 and 3", frameRows(dr), n, dr.Error)
	}
}

func TestSec_SiteTypeIsValidated(t *testing.T) {
	for _, v := range []string{`"$type"`, `["area","x&limit=1"]`, `"global"`, `"` + strings.Repeat("a", 600) + `"`} {
		f := newFakeCC(t)
		dr := secQuery(context.Background(), NewDatasource(), f.pluginContext("u"), `{"queryType":"siteHealth","siteType":`+v+`}`)
		if dr.Error == nil || dr.Status != backend.StatusBadRequest || f.total() != 0 {
			t.Errorf("%.40s: error %v, %d requests", v, dr.Error, f.total())
		}
	}
}

// ---- multi-value variables ----

// "All" of a sites variable selects every site. Sites below another selected site add
// nothing, so the limit counts the others.
func TestSites_ManySelectedSites(t *testing.T) {
	f := newFakeCC(t)
	for n := 100; n < 300; n++ {
		f.Sites = append(f.Sites, fakeSite{ID: fakeUUID(n), ParentID: fakeUUID(6), Name: fmt.Sprint("B", n), Type: "building"})
	}
	ids := func(skip ...int) []string {
		var out []string
		for _, s := range f.Sites {
			if !slices.ContainsFunc(skip, func(n int) bool { return s.ID == fakeUUID(n) }) {
				out = append(out, s.ID)
			}
		}
		return out
	}
	for _, c := range []struct {
		name string
		ids  []string
		sent []string
		err  string
	}{
		{"all", ids(), nil, ""},
		{"without Global", ids(1), []string{"*" + fakeUUID(2) + "*"}, ""},
		{"without the areas above", ids(1, 2), []string{"*" + fakeUUID(3) + "*", "*" + fakeUUID(6) + "*"}, ""},
		{"200 sites next to each other", ids(1, 2, 3, 4, 5, 6, 7, 8), nil, "selects 200 sites, the maximum is 50"},
	} {
		for _, q := range []map[string]any{{}, {"queryType": "siteHealth", "metrics": newMetric}} {
			ep := epIssues
			if len(q) > 0 {
				ep = epSiteHealthSummaries
			}
			before := len(f.Requests(ep))
			q["siteId"] = c.ids
			dr := f.runQuery(t, NewDatasource(), "u", q)
			reqs := f.Requests(ep)[before:]
			if c.err != "" {
				if dr.Error == nil || !strings.Contains(dr.Error.Error(), c.err) || len(reqs) != 0 {
					t.Errorf("%s, %s: error %v", c.name, ep, dr.Error)
				}
				continue
			}
			if dr.Error != nil || len(reqs) == 0 || !slices.Equal(reqs[0].Query["siteHierarchyId"], c.sent) {
				t.Errorf("%s, %s: error %v, sent %q; want %q", c.name, ep, dr.Error, reqs, c.sent)
			}
		}
	}
	f.SetStatus(epSites, 502)
	dr := f.runQuery(t, NewDatasource(), "u", map[string]any{"siteId": ids()})
	if dr.Error == nil || !strings.Contains(dr.Error.Error(), "selects 208 sites") || !strings.Contains(dr.Error.Error(), "502") {
		t.Errorf("site list is down: %v", dr.Error)
	}
}

func TestIssues_ListsForDeviceAndMAC(t *testing.T) {
	for query, want := range map[string]map[string][]string{
		`{"networkDeviceId":["a","b","a"],"macAddress":"68:ca:e4:79:3f:20, a0:b1:c2:d3:e4:f5"}`: {"networkDeviceId": {"a", "b"}, "macAddress": {"68:ca:e4:79:3f:20", "a0:b1:c2:d3:e4:f5"}},
		`{"networkDeviceIpAddress":["10.0.0.1","10.0.0.2"],"issueName":["x","y"]}`:              {"networkDeviceIpAddress": {"10.0.0.1", "10.0.0.2"}, "name": {"x", "y"}},
		`{"networkDeviceId":"*","macAddress":["*"],"priority":["*"],"status":"*"}`:              {"networkDeviceId": nil, "macAddress": nil, "priority": nil, "status": nil},
		`{"networkDeviceId":[""],"macAddress":null}`:                                            {"networkDeviceId": nil, "macAddress": nil},
	} {
		f := newFakeCC(t)
		dr := secQuery(context.Background(), NewDatasource(), f.pluginContext("u"), query)
		reqs := f.Requests(epIssues)
		if dr.Error != nil || len(reqs) != 1 {
			t.Errorf("%s: %v, %d requests", query, dr.Error, len(reqs))
			continue
		}
		for name, values := range want {
			if !slices.Equal(reqs[0].Query[name], values) {
				t.Errorf("%s: %s = %q, want %q", query, name, reqs[0].Query[name], values)
			}
		}
	}
}

func TestSec_DeviceListsAreBounded(t *testing.T) {
	list := func(n int) string {
		v := make([]string, n)
		for i := range v {
			v[i] = fmt.Sprint("d", i)
		}
		b, _ := json.Marshal(v)
		return string(b)
	}
	for q, ok := range map[string]bool{
		`{"networkDeviceId":` + list(125) + `}`:                           true,
		`{"networkDeviceId":` + list(126) + `}`:                           false,
		`{"macAddress":"` + strings.Repeat("a,b", 200) + `"}`:             true, // three values after removing duplicates
		`{"issueName":"` + strings.Repeat("x", 513) + `"}`:                false,
		`{"networkDeviceIpAddress":["` + strings.Repeat("1", 513) + `"]}`: false,
	} {
		f := newFakeCC(t)
		dr := secQuery(context.Background(), NewDatasource(), f.pluginContext("u"), q)
		if !ok && (dr.Error == nil || f.total() != 0) || ok && f.total() == 0 {
			t.Errorf("%.60s: error %v, %d requests", q, dr.Error, f.total())
		}
	}
}

// A priority or status that does not exist filters nothing. The panel must say so.
func TestIssues_IgnoredFilterValueHasNotice(t *testing.T) {
	for q, want := range map[string]string{
		`{"priority":["$prio"]}`:       "priority",
		`{"status":["open","ACTIVE"]}`: "status",
		`{"priority":["p1"]}`:          "",
		`{"priority":["*"]}`:           "",
	} {
		f := newFakeCC(t)
		dr := secQuery(context.Background(), NewDatasource(), f.pluginContext("u"), q)
		if got := frameHasNotice(dr, "Ignored the unknown "+want); dr.Error != nil || got != (want != "") {
			t.Errorf("%s: notice %v, error %v", q, got, dr.Error)
		}
	}
}

// Variables read the first pages of this route, so the newest issues must come first.
func TestResource_IssuesNewestFirst(t *testing.T) {
	f := newFakeCC(t)
	r := secResource(context.Background(), NewDatasource(), f.pluginContext("u"), "GET", "issues", "issues?limit=2&sortBy=name&order=asc")
	reqs := f.Requests(epIssues)
	if r.Status != http.StatusOK || len(reqs) != 1 || reqs[0].Query.Get("sortBy") != "mostRecentOccurredTime" || reqs[0].Query.Get("order") != "desc" || len(reqs[0].Query["sortBy"]) != 1 {
		t.Errorf("status %d, requests %v", r.Status, reqs)
	}
}
