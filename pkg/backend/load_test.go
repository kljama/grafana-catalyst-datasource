package backend

// Whole dashboards: several panels, viewers and alert rules against a Catalyst Center that
// enforces a limit. The time is simulated.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
)

// loadVariables does what the frontend does for the variables sites, devices and macs.
func loadVariables(ctx context.Context, ds *Datasource) {
	pc := backend.PluginContext{DataSourceInstanceSettings: &backend.DataSourceInstanceSettings{}}
	get := func(path, params string) *backend.CallResourceResponse {
		s := &mockResourceSender{}
		_ = ds.CallResource(ctx, &backend.CallResourceRequest{PluginContext: pc, Method: "GET", Path: path, URL: path + params}, s)
		return s.resp
	}
	var wg sync.WaitGroup
	wg.Go(func() { get("sites", "") })
	to := time.Now()
	for range 2 { // devices and macs
		wg.Go(func() {
			for offset := 1; offset <= 101; offset += 25 {
				r := get("issues", fmt.Sprintf("?startTime=%d&endTime=%d&limit=25&offset=%d", to.Add(-24*time.Hour).UnixMilli(), to.UnixMilli(), offset))
				var body struct{ Response []any }
				if r.Status != http.StatusOK || json.Unmarshal(r.Body, &body) != nil || len(body.Response) < 25 {
					return
				}
			}
		})
	}
	wg.Wait()
}

// load is what the users of one data source do.
type load struct {
	name       string
	sites      int
	panels     []string
	viewers    []time.Duration // when each one opens the dashboard, with variables
	alerts     []string        // rules, each evaluated once per minute, 10 seconds apart
	alertStart time.Duration   // when the first one is evaluated
	checks     bool            // a Viewer runs Save & test every 11 seconds
	perMinute  int
	server     func(*loadCC)
	split      bool // rules have their own instance, as in Grafana 13.4.1
	issues     int  // 0: 300
}

type loadResult struct {
	panels, panelsOK, alerts, alertsOK int
	half                               int // results with half of the sites
	sent, refused                      int
	slowest                            time.Duration
	slowestError                       time.Duration
	errors                             map[string]int
}

// loadMinutes is the simulated time.
var loadMinutes = 5

func init() {
	if n, err := strconv.Atoi(os.Getenv("LOAD_MINUTES")); err == nil {
		loadMinutes = n
	}
}

// run simulates loadMinutes minutes. The dashboards refresh once per minute. As in Grafana,
// a refresh cancels a query that still runs, and an alert rule has 30 seconds.
func (l load) run(t *testing.T, settings string) (res loadResult) {
	res.errors = map[string]int{}
	synctest.Test(t, func(t *testing.T) {
		issues := l.issues
		if issues == 0 {
			issues = 300
		}
		c := newLoadCC(max(1, l.sites/5), l.sites-l.sites/5, issues, l.perMinute)
		if l.server != nil {
			l.server(c)
		}
		ds := c.datasource(t, settings)
		rules := ds
		if l.split {
			rules = c.datasource(t, settings)
		}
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
			switch {
			case dr.Error != nil:
				res.errors[kind+": "+dr.Error.Error()]++
				res.slowestError = max(res.slowestError, time.Since(start))
			case frameHasNotice(dr, "are missing"): // 1.6.0 after a 429: no success
				res.half++
			default:
				*ok++
				res.slowest = max(res.slowest, time.Since(start))
			}
		}
		for _, offset := range l.viewers {
			wg.Go(func() {
				time.Sleep(offset)
				loadVariables(context.Background(), ds)
				for range loadMinutes {
					ctx, cancel := context.WithCancel(context.Background())
					for _, q := range l.panels {
						wg.Go(func() { start := time.Now(); done("panel", start, loadQuery(ctx, ds, q, false)) })
					}
					time.Sleep(time.Minute)
					cancel()
				}
			})
		}
		for n, q := range l.alerts {
			wg.Go(func() {
				time.Sleep(l.alertStart + time.Duration(n*10)*time.Second)
				for range loadMinutes {
					next := time.Now().Add(time.Minute)
					ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
					start := time.Now()
					done("alert", start, loadQuery(ctx, rules, q, true))
					cancel()
					time.Sleep(time.Until(next))
				}
			})
		}
		if l.checks {
			wg.Go(func() {
				for range loadMinutes * 60 / 11 {
					time.Sleep(11 * time.Second)
					_, _ = ds.CheckHealth(context.Background(), &backend.CheckHealthRequest{PluginContext: backend.PluginContext{DataSourceInstanceSettings: &backend.DataSourceInstanceSettings{}}})
				}
			})
		}
		wg.Wait()
		res.sent, res.refused = c.sent, c.refused
		time.Sleep(10 * time.Minute) // synctest fails if something is left in the background
	})
	return res
}

var (
	loadHealthNew  = `{"queryType":"siteHealth","metrics":["issueCount","p1IssueCount"]}`
	loadHealthSave = `{"queryType":"siteHealth","metrics":["clientCount","healthyNetworkDevicePercentage"]}`
	// loadHealthBuildings is a second, different query of the site health summaries.
	loadHealthBuildings = `{"queryType":"siteHealth","siteType":["building"],"metrics":["p1IssueCount"]}`
	loadOverview        = []string{
		`{"limit":25,"priority":["P1"]}`,
		`{"limit":100}`,
		`{"limit":100,"status":["RESOLVED"]}`,
		`{"limit":100,"siteId":["` + fakeUUID(2) + `"]}`,
		loadHealthSave,
		`{"queryType":"siteHealth","metrics":["networkHealthAverage"]}`,
		loadHealthNew,
	}
	loadAlerts = []string{`{"limit":100,"priority":["P1"]}`, loadHealthNew, loadHealthSave}

	oneViewer   = []time.Duration{0}
	fiveViewers = []time.Duration{0, 11 * time.Second, 23 * time.Second, 37 * time.Second, 52 * time.Second}
)

func loads() (all []load) {
	var repeated []string
	for i := range 20 {
		repeated = append(repeated, `{"limit":25,"siteId":["`+fakeUUID(2+i)+`"]}`)
	}
	perSecond := func(n int, retryAfter bool) func(*loadCC) {
		return func(c *loadCC) { c.perMinute, c.window, c.fixed, c.retryAfter = n, time.Second, true, retryAfter }
	}
	for _, l := range []load{
		{name: "no limit, 1 viewer", sites: 500, panels: loadOverview, viewers: oneViewer},
		{name: "no limit, 5 viewers", sites: 500, panels: loadOverview, viewers: fiveViewers},
		{name: "no limit, 5 viewers, rules", sites: 500, panels: loadOverview, viewers: fiveViewers, alerts: loadAlerts},
		{name: "no limit, 3.7 s per answer, 1 viewer, a rule", sites: 200, panels: loadOverview, viewers: oneViewer, alerts: loadAlerts[:1], server: func(c *loadCC) { c.latency = 3700 * time.Millisecond }},
		{name: "50/min, 1 viewer", sites: 500, panels: loadOverview, viewers: oneViewer, perMinute: 50},
		{name: "50/min, 5 viewers", sites: 500, panels: loadOverview, viewers: fiveViewers, perMinute: 50},
		{name: "50/min, issue panel repeated for 20 sites, 3 viewers", sites: 200, panels: repeated, viewers: fiveViewers[:3], perMinute: 50},
		{name: "50/min, rules only", sites: 500, alerts: loadAlerts, perMinute: 50},
		{name: "50/min, 1 viewer, rules", sites: 500, panels: loadOverview, viewers: oneViewer, alerts: loadAlerts, perMinute: 50},
		{name: "50/min, 5 viewers, rules", sites: 500, panels: loadOverview, viewers: fiveViewers, alerts: loadAlerts, perMinute: 50},
		{name: "50/min, 200 sites, 5 viewers, rules", sites: 200, panels: loadOverview, viewers: fiveViewers, alerts: loadAlerts, perMinute: 50},
		{name: "50/min, 1 viewer 5 s later, rules", sites: 500, panels: loadOverview, viewers: []time.Duration{5 * time.Second}, alerts: loadAlerts, perMinute: 50},
		{name: "50/min, 1 viewer 35 s later, rules", sites: 500, panels: loadOverview, viewers: []time.Duration{35 * time.Second}, alerts: loadAlerts, perMinute: 50},
		{name: "50/min, 1 viewer, rules 15 s later", sites: 500, panels: loadOverview, viewers: oneViewer, alerts: loadAlerts, alertStart: 15 * time.Second, perMinute: 50},
		{name: "50/min, Retry-After, 1 viewer, rules", sites: 500, panels: loadOverview, viewers: oneViewer, alerts: loadAlerts, perMinute: 50, server: func(c *loadCC) { c.retryAfter = true }},
		{name: "50 per clock minute, 1 viewer, rules", sites: 500, panels: loadOverview, viewers: oneViewer, alerts: loadAlerts, perMinute: 50, server: func(c *loadCC) { c.fixed = true }},
		{name: "50/min per API, 1 viewer, rules", sites: 500, panels: loadOverview, viewers: oneViewer, alerts: loadAlerts, perMinute: 50, server: func(c *loadCC) { c.perAPI = true }},
		{name: "25/min, 1 viewer, rules", sites: 500, panels: loadOverview, viewers: oneViewer, alerts: loadAlerts, perMinute: 25},
		{name: "100/min, 1 viewer, rules", sites: 500, panels: loadOverview, viewers: oneViewer, alerts: loadAlerts, perMinute: 100},
		{name: "100/min, 5 viewers, rules", sites: 500, panels: loadOverview, viewers: fiveViewers, alerts: loadAlerts, perMinute: 100},
		{name: "3/s, 5 viewers, rules", sites: 200, panels: loadOverview, viewers: fiveViewers, alerts: loadAlerts, server: perSecond(3, false)},
		{name: "3/s, Retry-After, 5 viewers, rules", sites: 200, panels: loadOverview, viewers: fiveViewers, alerts: loadAlerts, server: perSecond(3, true)},
		{name: "3 at once, 5 viewers, rules", sites: 200, panels: loadOverview, viewers: fiveViewers, alerts: loadAlerts, server: func(c *loadCC) { c.atOnce = 3 }},
		{name: "3 logins/min, Save & test, 5 viewers, rules", sites: 200, panels: loadOverview, viewers: fiveViewers, alerts: loadAlerts, checks: true, perMinute: 3, server: func(c *loadCC) { c.only = "token" }},
		{name: "20 issue requests/min, 5 viewers, rules", sites: 200, panels: loadOverview, viewers: fiveViewers, alerts: loadAlerts, perMinute: 20, server: func(c *loadCC) { c.only = "assuranceIssues" }},
	} {
		all = append(all, l)
		if len(l.alerts) > 0 && len(l.viewers) > 0 {
			l.name, l.split = l.name+", two instances", true
			all = append(all, l)
		}
	}
	return all
}

// documentedLoads are dashboards and rules at the limits that Cisco documents (ADR-0022). The
// documents say neither how a minute is counted nor whether a 429 has a Retry-After.
func documentedLoads() (all []load) {
	var issuePanels []string
	for i := range 12 {
		issuePanels = append(issuePanels, `{"limit":100,"siteId":["`+fakeUUID(2+i)+`"]}`)
	}
	for _, l := range []load{
		{name: "50 sites, 1 viewer", sites: 50, panels: loadOverview, viewers: oneViewer},
		{name: "500 sites, 1 viewer", sites: 500, panels: loadOverview, viewers: oneViewer},
		{name: "200 sites, 5 viewers", sites: 200, panels: loadOverview, viewers: fiveViewers},
		{name: "500 sites, 5 viewers", sites: 500, panels: loadOverview, viewers: fiveViewers},
		{name: "800 sites, 1 viewer", sites: maxSummaryRows - 1, panels: loadOverview, viewers: oneViewer},
		{name: "800 sites, 5 viewers", sites: maxSummaryRows - 1, panels: loadOverview, viewers: fiveViewers},
		{name: "800 sites, two summary panels, 1 viewer", sites: maxSummaryRows - 1, panels: []string{loadHealthNew, loadHealthBuildings}, viewers: oneViewer},
		{name: "8 issue panels, 1 viewer", sites: 200, panels: issuePanels[:8], viewers: oneViewer},
		{name: "12 issue panels, 1 viewer", sites: 200, panels: issuePanels, viewers: oneViewer},
		{name: "an issue panel with limit 1000, 1 viewer", sites: 200, panels: append([]string{`{"limit":1000}`}, loadOverview...), viewers: oneViewer, issues: 2000},
		{name: "rules only", sites: 500},
	} {
		l.alerts = loadAlerts
		for _, w := range []struct {
			name              string
			fixed, retryAfter bool
		}{
			{"clock minute", true, false}, {"clock minute, Retry-After", true, true},
			{"last 60 s", false, false}, {"last 60 s, Retry-After", false, true},
		} {
			for _, split := range []bool{true, false} {
				v := l
				v.name, v.split = "documented, "+l.name+", "+w.name, split
				if split {
					v.name += ", two instances"
				}
				v.server = func(c *loadCC) { c.limits, c.fixed, c.retryAfter = documentedLimits, w.fixed, w.retryAfter }
				all = append(all, v)
			}
		}
	}
	return all
}

func panelsOK(r loadResult) int { return r.panelsOK }
func alertsOK(r loadResult) int { return r.alertsOK }

// loadRuns are several runs of the same load: the order at one moment is random.
type loadRuns []loadResult

func (s loadRuns) sum(f func(loadResult) int) (n int) {
	for _, r := range s {
		n += f(r)
	}
	return n
}

// spread returns the lowest and the highest result.
func (s loadRuns) spread(f func(loadResult) int) string {
	var all []int
	for _, r := range s {
		all = append(all, f(r))
	}
	if low, high := slices.Min(all), slices.Max(all); low != high {
		return fmt.Sprintf("%d-%d", low, high)
	}
	return strconv.Itoa(all[0])
}

// Sharing costs nobody anything: without a limit nothing fails or gets slower, and at a limit
// at least as much succeeds, with fewer requests. cacheSeconds 0 sends what 1.6.0 sent. Single
// loads can differ a little, because the order at one moment is random. TestLoadNumbers runs
// all loads.
func TestLoad(t *testing.T) {
	names := []string{"no limit, 1 viewer", "no limit, 5 viewers, rules, two instances", "no limit, 3.7 s per answer, 1 viewer, a rule",
		"50/min, 5 viewers, rules", "50/min, 200 sites, 5 viewers, rules, two instances", "3/s, Retry-After, 5 viewers, rules"}
	off, on := map[bool]int{}, map[bool]int{} // successful alerts (true) and panels
	for _, l := range loads() {
		if !slices.Contains(names, l.name) {
			continue
		}
		a, b := l.run(t, `,"cacheSeconds":0`), l.run(t, "")
		t.Logf("%s: panels %d -> %d of %d, alerts %d -> %d of %d, requests %d -> %d, slowest %s -> %s", l.name,
			a.panelsOK, b.panelsOK, b.panels, a.alertsOK, b.alertsOK, b.alerts, a.sent, b.sent, a.slowest, b.slowest)
		wrong := b.panelsOK < a.panelsOK || b.alertsOK < a.alertsOK-1 || b.sent > a.sent || b.half > 0
		if strings.HasPrefix(l.name, "no limit") {
			// Which request gets a free slot is random. This moves the slowest query by up to
			// two answers, also from run to run without sharing.
			answer := 300 * time.Millisecond
			if strings.Contains(l.name, "3.7 s per answer") {
				answer = 3700 * time.Millisecond
			}
			wrong = b.panelsOK != b.panels || b.alertsOK != b.alerts || b.slowest > a.slowest+2*answer || b.sent > a.sent
		}
		if wrong {
			t.Errorf("%s: %+v, without sharing %+v", l.name, b, a)
		}
		off[false], off[true] = off[false]+a.panelsOK, off[true]+a.alertsOK
		on[false], on[true] = on[false]+b.panelsOK, on[true]+b.alertsOK
	}
	if on[false] < off[false]*5/4 || on[true] < off[true] {
		t.Errorf("all: %d panels and %d alerts, without sharing %d and %d", on[false], on[true], off[false], off[true])
	}
}

// The documented limits are enough for one viewer's dashboard and three rules on a system with
// as many sites as one query can read, also if both have their own instance, if the dashboard
// refreshes every minute and an answer takes 0.3 s, as here. More sites per query (limits.go)
// would end this: the panel and the rule read the site health summaries apart. They are not
// enough for five viewers, two different panels of the summaries, a refresh every 30 s or
// answers of 0.8 s (ADR-0022).
func TestDocumentedLimits(t *testing.T) {
	n := 0
	for _, l := range documentedLoads() {
		// Nothing is refused, so Retry-After makes no difference.
		if !strings.Contains(l.name, "800 sites, 1 viewer") || !l.split || strings.Contains(l.name, "Retry-After") {
			continue
		}
		n++
		if r := l.run(t, ""); r.panelsOK != r.panels || r.alertsOK != r.alerts || r.refused != 0 || r.slowest > 20*time.Second {
			t.Errorf("%s: %+v", l.name, r)
		}
	}
	if n != 2 {
		t.Errorf("%d loads, want 2", n)
	}
}

// TestLoadNumbers prints the numbers of docs/adr/0019 and 0022. LOAD_RUNS is the number of runs. With
// LOAD_SWEEP, the rules of each run start at another second of the minute. LOAD_ONLY is a
// part of the names. LOAD_MINUTES is the simulated time, 5 by default. DEVELOPER_GUIDE.md has
// the commands.
func TestLoadNumbers(t *testing.T) {
	runs, _ := strconv.Atoi(os.Getenv("LOAD_RUNS"))
	if runs == 0 {
		t.Skip("LOAD_RUNS is not set")
	}
	for _, l := range slices.Concat(loads(), documentedLoads()) {
		if !strings.Contains(l.name, os.Getenv("LOAD_ONLY")) {
			continue
		}
		var s loadRuns
		for n := range runs {
			if os.Getenv("LOAD_SWEEP") != "" {
				l.alertStart = time.Duration(n) * time.Minute / time.Duration(runs)
			}
			s = append(s, l.run(t, ""))
		}
		mean := func(f func(loadResult) int) float64 { return float64(s.sum(f)) / float64(runs) }
		var slow, slowError time.Duration
		for _, r := range s {
			slow, slowError = max(slow, r.slowest), max(slowError, r.slowestError)
		}
		t.Logf("LOAD | %s | %s/%d (%.1f) | %s/%d (%.1f) | %s | %s | %s | %.1f s | %.1f s |", l.name, s.spread(panelsOK), s[0].panels, mean(panelsOK), s.spread(alertsOK), s[0].alerts, mean(alertsOK),
			s.spread(func(r loadResult) int { return r.half }), s.spread(func(r loadResult) int { return r.sent }), s.spread(func(r loadResult) int { return r.refused }), slow.Seconds(), slowError.Seconds())
	}
}
