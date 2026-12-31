package backend

// healthCC is a small fake for site health queries on large, slow or rate-limited
// systems. Unlike fakeCC it counts all requests against one limit per minute, adds the
// total rows of the older API and can be slow or hang. The file has to compile with the
// code of 1.5.0 too: site_health_saved_test.go records what that version answers.

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
)

type healthSite struct {
	id, parent, parentName, name, typ, path, ids string
}

type healthCC struct {
	// Change these before the first request.
	perMinute int // requests per minute, 0: no limit
	latency   time.Duration
	hangSites bool
	maxQuery  int // bytes of the query string, beyond it 431
	fail      func(api string, r *http.Request) int
	extra     string // more fields of a row
	totals    bool   // the older API has the rows "All Sites" and "All Buildings"
	noCache   bool   // finished lists are not shared

	sites  []healthSite
	srv    *httptest.Server
	closed chan struct{}

	mu     sync.Mutex
	counts map[string]int
	log    []string // API and parameters, without times
	window int      // requests in this minute
}

func (c *healthCC) add(parent int, name, typ string) int {
	n := len(c.sites) + 1
	s := healthSite{id: fakeUUID(n), name: name, typ: typ, path: name, ids: fakeUUID(n)}
	if parent > 0 {
		p := c.sites[parent-1]
		s.parent, s.parentName, s.path, s.ids = p.id, p.name, p.path+"/"+name, p.ids+"/"+s.id
	}
	c.sites = append(c.sites, s)
	return n
}

// newHealthCC has Global (site 1), then areas, buildings and floors.
func newHealthCC(t *testing.T, areas, buildings, floors int) *healthCC {
	c := &healthCC{counts: map[string]int{}}
	c.add(0, "Global", "global")
	for i := range areas {
		c.add(1, fmt.Sprintf("Area %05d", i), "area")
	}
	for i := range buildings {
		c.add(2+i%areas, fmt.Sprintf("Building %05d", i), "building")
	}
	for i := range floors {
		c.add(2+areas+i%buildings, fmt.Sprintf("Floor %05d", i), "floor")
	}
	c.srv = httptest.NewServer(c)
	c.closed = make(chan struct{})
	t.Cleanup(func() { close(c.closed); c.srv.Close() })
	return c
}

// failing makes one API answer with status.
func failing(api string, status int) func(string, *http.Request) int {
	return func(name string, _ *http.Request) int {
		if name == api {
			return status
		}
		return 0
	}
}

func (c *healthCC) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	api := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
	q := r.URL.Query()
	logged := r.URL.Query()
	for _, name := range []string{"startTime", "endTime", "timestamp"} {
		if logged.Has(name) {
			logged.Set(name, "T")
		}
	}
	c.mu.Lock()
	c.counts[api]++
	c.window++
	over := c.perMinute > 0 && c.window > c.perMinute
	c.log = append(c.log, api+"?"+logged.Encode())
	c.mu.Unlock()
	time.Sleep(c.latency)
	status := 0
	switch {
	case over:
		status = http.StatusTooManyRequests
	case c.maxQuery > 0 && len(r.URL.RawQuery) > c.maxQuery:
		status = http.StatusRequestHeaderFieldsTooLarge
	case c.fail != nil:
		status = c.fail(api, r)
	}
	if status != 0 {
		w.WriteHeader(status)
		return
	}
	if api == "sites" && c.hangSites {
		select { // the server cannot close while a request hangs
		case <-r.Context().Done():
		case <-c.closed:
		}
		return
	}
	var limit, offset int
	_, _ = fmt.Sscan(q.Get("limit"), &limit)
	_, _ = fmt.Sscan(q.Get("offset"), &offset)
	largest := map[string]int{"sites": 500, "siteHealthSummaries": 20, "site-health": 50, "assuranceIssues": 25}[api]
	if limit < 1 || limit > largest || offset < 1 {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	rows := c.rows(api, q)
	rows = rows[min(offset-1, len(rows)):min(offset-1+limit, len(rows))]
	_, _ = fmt.Fprintf(w, `{"response":[%s]}`, strings.Join(rows, ","))
}

func (c *healthCC) rows(api string, q map[string][]string) (rows []string) {
	first := func(name string) string { return strings.Join(q[name][:min(1, len(q[name]))], "") }
	if api == "site-health" && c.totals {
		// As in the lab samples: most values are null, and the name starts with a space.
		row := `{"siteName":" All Sites","siteId":"","parentSiteId":null,"parentSiteName":null,"siteType":"area"`
		if strings.EqualFold(first("siteType"), "building") {
			row = `{"siteName":" All Buildings","siteId":" All Buildings","parentSiteId":null,"parentSiteName":null,"siteType":"building"`
		}
		rows = append(rows, row+`,"numberOfNetworkDevice":999,"numberOfClients":null,"numberOfWiredClients":null,"wiredGoodClients":7,"networkHealthAverage":50}`)
	}
	for i, s := range c.sites {
		switch api {
		case "sites":
			if s.parent == "" {
				rows = append(rows, fmt.Sprintf(`{"id":%q,"name":%q,"type":%q}`, s.id, s.name, s.typ))
				continue
			}
			rows = append(rows, fmt.Sprintf(`{"id":%q,"parentId":%q,"name":%q,"nameHierarchy":%q,"type":%q,"siteHierarchyId":%q}`, s.id, s.parent, s.name, s.path, s.typ, s.ids))
		case "siteHealthSummaries":
			filter := q["siteHierarchyId"]
			if s.typ == "global" || !slices.Contains(q["siteType"], s.typ) ||
				len(filter) > 0 && !slices.ContainsFunc(filter, func(p string) bool { return fakeWildcardMatch(p, s.ids) }) {
				continue
			}
			rows = append(rows, fmt.Sprintf(`{"id":%q,"siteHierarchy":%q,"siteHierarchyId":%q,"siteType":%q,"clientCount":%d,"networkDeviceGoodHealthPercentage":90,"p1IssueCount":3,"issueCount":3%s}`, s.id, s.path, s.ids, s.typ, i, c.extra))
		case "site-health":
			if strings.EqualFold(first("siteType"), s.typ) {
				rows = append(rows, fmt.Sprintf(`{"siteId":%q,"siteName":%q,"parentSiteId":%q,"parentSiteName":%q,"siteType":%q,"numberOfClients":%d,"numberOfWiredClients":%d,"numberOfNetworkDevice":%d,"healthyNetworkDevicePercentage":90,"networkHealthAverage":77,"applicationHealth":null,"accessGoodCount":5%s}`,
					s.id, s.name, s.parent, s.parentName, s.typ, i*10, i*4, i, c.extra))
			}
		}
	}
	return rows
}

// take returns the number of requests per API since the last call.
func (c *healthCC) take() map[string]int {
	c.mu.Lock()
	defer c.mu.Unlock()
	counts := c.counts
	c.counts, c.log = map[string]int{}, nil
	return counts
}

// requests returns the logged requests since the last take, without logins.
func (c *healthCC) requests() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.log)
}

func (c *healthCC) newMinute() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.window = 0
}

func (c *healthCC) pluginContext() backend.PluginContext {
	pc := secPC(1, 1, "u", c.srv.URL, false, tokenOnly)
	if c.noCache {
		pc = noCache(pc)
	}
	return pc
}

// noCache turns the sharing of finished lists off (ADR-0019), for tests that count the
// requests of repeated queries. Older versions ignore the setting.
func noCache(pc backend.PluginContext) backend.PluginContext {
	ds := *pc.DataSourceInstanceSettings
	ds.JSONData = append([]byte(`{"cacheSeconds":0,`), ds.JSONData[1:]...)
	pc.DataSourceInstanceSettings = &ds
	return pc
}

// ask runs one query for the last six hours.
func (c *healthCC) ask(ds *Datasource, q string) backend.DataResponse {
	to := time.Now()
	return c.askRange(context.Background(), ds, q, to.Add(-6*time.Hour), to)
}

func (c *healthCC) askRange(ctx context.Context, ds *Datasource, q string, from, to time.Time) backend.DataResponse {
	resp, err := ds.QueryData(ctx, &backend.QueryDataRequest{PluginContext: c.pluginContext(), Queries: []backend.DataQuery{{
		RefID: "A", JSON: []byte(q), TimeRange: backend.TimeRange{From: from, To: to}}}})
	if err != nil {
		return backend.DataResponse{Error: err}
	}
	return resp.Responses["A"]
}
