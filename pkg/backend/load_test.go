package backend

// Request budget of whole dashboards: several panels, viewers and alert rules against a
// Catalyst Center that enforces a rate limit. The time is simulated (testing/synctest), so
// minutes of dashboard use take a moment. The file has to compile with the code of 1.6.0
// too: the numbers "before" in docs/adr/0019 come from there.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/backend/instancemgmt"
)

// loadCC is a Catalyst Center in the process. It has issues, the sites of healthCC and a
// rate limit for all requests together.
type loadCC struct {
	perMinute  int  // 0: no limit
	fixed      bool // the limit counts per clock minute, not for the last 60 seconds
	perAPI     bool // the limit counts for each API
	retryAfter bool // a 429 has the header Retry-After
	latency    time.Duration
	issues     int
	health     *healthCC
	fail       func(r *http.Request) int

	mu        sync.Mutex
	accepted  map[string][]time.Time
	sent      int
	refused   int
	running   int
	perMinMax int // most accepted requests within 60 seconds
	log       []string
}

func newLoadCC(areas, buildings, issues, perMinute int) *loadCC {
	h := &healthCC{counts: map[string]int{}}
	h.add(0, "Global", "global")
	for i := range areas {
		h.add(1, fmt.Sprintf("Area %05d", i), "area")
	}
	for i := range buildings {
		h.add(2+i%areas, fmt.Sprintf("Building %05d", i), "building")
	}
	return &loadCC{perMinute: perMinute, latency: 300 * time.Millisecond, issues: issues, health: h, accepted: map[string][]time.Time{}}
}

func (c *loadCC) RoundTrip(r *http.Request) (*http.Response, error) {
	api := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
	answer := func(status int, body string, header http.Header) (*http.Response, error) {
		return &http.Response{StatusCode: status, Header: header, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
	}
	c.mu.Lock()
	c.sent++
	c.log = append(c.log, api+"?"+r.URL.RawQuery)
	now, key := time.Now(), ""
	if c.perAPI {
		key = api
	}
	start := now.Add(-time.Minute)
	if c.fixed {
		start = now.Truncate(time.Minute).Add(-1)
	}
	inWindow := slices.DeleteFunc(slices.Clone(c.accepted[key]), func(t time.Time) bool { return !t.After(start) })
	if c.perMinute > 0 && len(inWindow) >= c.perMinute {
		c.refused++
		c.mu.Unlock()
		h := http.Header{}
		if c.retryAfter {
			h.Set("Retry-After", strconv.Itoa(int(inWindow[0].Sub(start)/time.Second)+1))
		}
		time.Sleep(c.latency / 10)
		return answer(http.StatusTooManyRequests, `{}`, h)
	}
	c.accepted[key] = append(inWindow, now)
	c.perMinMax = max(c.perMinMax, len(c.accepted[key]))
	c.mu.Unlock()

	select {
	case <-time.After(c.latency):
	case <-r.Context().Done():
		return nil, r.Context().Err()
	}
	if c.fail != nil {
		if status := c.fail(r); status != 0 {
			return answer(status, `{}`, http.Header{})
		}
	}
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	offset, _ := strconv.Atoi(q.Get("offset"))
	var rows []string
	switch api {
	case "token":
		return answer(http.StatusOK, `{"Token":"token-of-the-load-test"}`, http.Header{})
	case "assuranceIssues":
		for i := offset; i < offset+limit && i <= c.issues; i++ {
			rows = append(rows, fmt.Sprintf(`{"issueId":"I%d","name":"n","summary":"s","priority":"P1","status":"active","siteName":"S","siteHierarchy":"Global/S","mostRecentOccurredTime":%s}`, i, q.Get("endTime")))
		}
	default:
		rows = c.health.rows(api, q)
		rows = rows[min(offset-1, len(rows)):min(offset-1+limit, len(rows))]
	}
	return answer(http.StatusOK, `{"response":[`+strings.Join(rows, ",")+`]}`, http.Header{})
}

// loadManager holds one instance. The instance manager of the SDK has goroutines that
// never end, which synctest does not allow.
type loadManager struct{ inst *dsInstance }

func (m loadManager) Get(context.Context, backend.PluginContext) (instancemgmt.Instance, error) {
	return m.inst, nil
}
func (m loadManager) Do(context.Context, backend.PluginContext, instancemgmt.InstanceCallbackFunc) error {
	return nil
}

func (c *loadCC) datasource(t *testing.T, settings string) *Datasource {
	t.Helper()
	inst, err := newInstance(context.Background(), backend.DataSourceInstanceSettings{ID: 1, UID: "load",
		JSONData:                []byte(`{"baseUrl":"https://catalyst.example.com"` + settings + `}`),
		DecryptedSecureJSONData: map[string]string{"username": "u", "password": "a-password"}})
	if err != nil {
		t.Fatal(err)
	}
	i := inst.(*dsInstance)
	i.client.up.http.Transport = c
	return &Datasource{im: loadManager{i}}
}

const loadRange = 6 * time.Hour

func loadQuery(ctx context.Context, ds *Datasource, q string, alert bool) backend.DataResponse {
	req := &backend.QueryDataRequest{PluginContext: backend.PluginContext{DataSourceInstanceSettings: &backend.DataSourceInstanceSettings{}},
		Queries: []backend.DataQuery{{RefID: "A", JSON: []byte(q), TimeRange: backend.TimeRange{From: time.Now().Add(-loadRange), To: time.Now()}}}}
	if alert {
		req.Headers = map[string]string{"FromAlert": "true"}
	}
	resp, err := ds.QueryData(ctx, req)
	if err != nil {
		return backend.DataResponse{Error: err}
	}
	return resp.Responses["A"]
}

// loadVariables does what the frontend does for the variables sites, devices and macs.
func loadVariables(ctx context.Context, ds *Datasource) (ok bool) {
	pc := backend.PluginContext{DataSourceInstanceSettings: &backend.DataSourceInstanceSettings{}}
	get := func(path, params string) *backend.CallResourceResponse {
		s := &mockResourceSender{}
		_ = ds.CallResource(ctx, &backend.CallResourceRequest{PluginContext: pc, Method: "GET", Path: path, URL: path + params}, s)
		return s.resp
	}
	ok = true
	var mu sync.Mutex
	failed := func() { mu.Lock(); ok = false; mu.Unlock() }
	var wg sync.WaitGroup
	wg.Go(func() {
		if get("sites", "").Status != http.StatusOK {
			failed()
		}
	})
	to := time.Now()
	for range 2 { // devices and macs
		wg.Go(func() {
			for offset := 1; offset <= 101; offset += 25 {
				r := get("issues", fmt.Sprintf("?startTime=%d&endTime=%d&limit=25&offset=%d", to.Add(-24*time.Hour).UnixMilli(), to.UnixMilli(), offset))
				var body struct{ Response []any }
				if r.Status != http.StatusOK || json.Unmarshal(r.Body, &body) != nil {
					failed()
					return
				}
				if len(body.Response) < 25 {
					return
				}
			}
		})
	}
	wg.Wait()
	return ok
}

// load is what the users of one data source do.
type load struct {
	name       string
	sites      int
	issues     int
	panels     []string
	variables  bool
	viewers    []time.Duration // when each one opens the dashboard
	alerts     []string        // rules, each evaluated once per minute
	settings   string
	server     func(*loadCC)
	perMinute  int
	minPanels  int // successful panels in percent, at least
	minAlerts  int
	maxRefused int // requests with a 429, at most
	maxSent    int // 0: not checked
}

type loadResult struct {
	panels, panelsOK, alerts, alertsOK int
	variables, variablesOK             int
	slowest                            time.Duration
	total                              time.Duration
	errors                             map[string]int
}

const loadMinutes = 5

// run simulates loadMinutes minutes. The dashboards refresh once per minute. As in Grafana,
// a refresh cancels a query that still runs, and an alert rule has 30 seconds.
func (l load) run(t *testing.T) (c *loadCC, res loadResult) {
	res.errors = map[string]int{}
	synctest.Test(t, func(t *testing.T) {
		c = newLoadCC(max(1, l.sites/5), l.sites-l.sites/5, l.issues, l.perMinute)
		if l.server != nil {
			l.server(c)
		}
		ds := c.datasource(t, l.settings)
		var mu sync.Mutex
		var wg sync.WaitGroup
		done := func(kind string, start time.Time, dr backend.DataResponse) {
			mu.Lock()
			defer mu.Unlock()
			n, ok := &res.panels, &res.panelsOK
			if kind == "alert" {
				n, ok = &res.alerts, &res.alertsOK
			}
			*n++
			if dr.Error != nil {
				res.errors[kind+": "+dr.Error.Error()]++
				return
			}
			*ok++
			if kind == "panel" {
				res.slowest = max(res.slowest, time.Since(start))
				res.total += time.Since(start)
			}
		}
		for _, offset := range l.viewers {
			wg.Go(func() {
				time.Sleep(offset)
				if l.variables {
					ok := loadVariables(context.Background(), ds)
					mu.Lock()
					res.variables++
					if ok {
						res.variablesOK++
					}
					mu.Unlock()
				}
				for range loadMinutes {
					ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
					for _, q := range l.panels {
						wg.Go(func() {
							start := time.Now()
							done("panel", start, loadQuery(ctx, ds, q, false))
						})
					}
					<-ctx.Done()
					cancel()
				}
			})
		}
		for n, q := range l.alerts {
			wg.Go(func() {
				time.Sleep(time.Duration(n*10) * time.Second)
				for range loadMinutes {
					next := time.Now().Add(time.Minute)
					ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
					done("alert", time.Now(), loadQuery(ctx, ds, q, true))
					cancel()
					time.Sleep(time.Until(next))
				}
			})
		}
		wg.Wait()
		time.Sleep(10 * time.Minute) // nothing may be left in the background
		synctest.Wait()
	})
	return c, res
}

var (
	loadHealthNew  = `{"queryType":"siteHealth","metrics":["issueCount","p1IssueCount"]}`
	loadHealthSave = `{"queryType":"siteHealth","metrics":["clientCount","healthyNetworkDevicePercentage"]}`
	loadOverview   = []string{
		`{"limit":25,"priority":["P1"]}`,
		`{"limit":100}`,
		`{"limit":100,"status":["RESOLVED"]}`,
		`{"limit":100,"siteId":["` + fakeUUID(2) + `"]}`,
		loadHealthSave,
		`{"queryType":"siteHealth","metrics":["networkHealthAverage"]}`,
		loadHealthNew,
	}
	loadAlerts = []string{`{"limit":100,"priority":["P1"]}`, loadHealthNew, loadHealthSave}
)

func loadRepeated(n int) (panels []string) {
	for i := range n {
		panels = append(panels, `{"limit":25,"siteId":["`+fakeUUID(2+i)+`"]}`)
	}
	return panels
}

var (
	oneViewer   = []time.Duration{0}
	fiveViewers = []time.Duration{0, 11 * time.Second, 23 * time.Second, 37 * time.Second, 52 * time.Second}
)

func loads() []load {
	return []load{
		{name: "overview, 1 viewer", sites: 500, issues: 300, panels: loadOverview, variables: true, viewers: oneViewer, perMinute: 50},
		{name: "overview, 5 viewers", sites: 500, issues: 300, panels: loadOverview, variables: true, viewers: fiveViewers, perMinute: 50},
		{name: "overview, 1 viewer, 3 alert rules", sites: 500, issues: 300, panels: loadOverview, viewers: oneViewer, alerts: loadAlerts, perMinute: 50},
		{name: "overview, 200 sites, 5 viewers, 3 alert rules", sites: 200, issues: 300, panels: loadOverview, viewers: fiveViewers, alerts: loadAlerts, perMinute: 50},
		{name: "3 alert rules only", sites: 200, issues: 300, alerts: loadAlerts, perMinute: 50},
		{name: "issue panel repeated for 20 sites, 3 viewers", sites: 200, issues: 300, panels: loadRepeated(20), viewers: fiveViewers[:3], perMinute: 50},
		{name: "two different new-metric queries and issues", sites: 500, issues: 300, viewers: oneViewer, perMinute: 50, panels: []string{
			loadHealthNew, `{"queryType":"siteHealth","metrics":["issueCount"],"siteType":["building"]}`, `{"limit":25}`}},
		{name: "overview, 1 viewer, Retry-After", sites: 500, issues: 300, panels: loadOverview, variables: true, viewers: oneViewer, perMinute: 50, server: func(c *loadCC) { c.retryAfter = true }},
		{name: "overview, 1 viewer, limit per clock minute", sites: 500, issues: 300, panels: loadOverview, variables: true, viewers: oneViewer, perMinute: 50, server: func(c *loadCC) { c.fixed = true }},
		{name: "overview, 1 viewer, limit 100", sites: 500, issues: 300, panels: loadOverview, variables: true, viewers: oneViewer, perMinute: 100},
		{name: "overview, 1 viewer, limit 25", sites: 500, issues: 300, panels: loadOverview, variables: true, viewers: oneViewer, perMinute: 25},
		{name: "overview, 5 viewers, no limit", sites: 500, issues: 300, panels: loadOverview, variables: true, viewers: fiveViewers, perMinute: 0},
	}
}

func (l load) report(t *testing.T, c *loadCC, r loadResult) {
	mean := time.Duration(0)
	if r.panelsOK > 0 {
		mean = (r.total / time.Duration(r.panelsOK)).Round(100 * time.Millisecond)
	}
	t.Logf("LOAD | %s | %d/%d | %d/%d | %d/%d | %d | %d | %v | %v |", l.name, r.panelsOK, r.panels, r.alertsOK, r.alerts, r.variablesOK, r.variables,
		c.sent, c.refused, mean, r.slowest.Round(100*time.Millisecond))
	for e, n := range r.errors {
		t.Logf("  %3d x %s", n, e)
	}
}

// The numbers of docs/adr/0019.
func TestLoad(t *testing.T) {
	for _, l := range loads() {
		t.Run(l.name, func(t *testing.T) {
			c, r := l.run(t)
			l.report(t, c, r)
		})
	}
}
