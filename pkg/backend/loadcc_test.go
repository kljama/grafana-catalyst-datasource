package backend

// A Catalyst Center in the process with a rate limit, for tests with simulated time
// (testing/synctest). This file and load_test.go have to compile with the code of 1.6.0 too:
// the numbers "before" in docs/adr/0019 come from there.

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/backend/instancemgmt"
)

// loadCC has issues and the sites of healthCC.
type loadCC struct {
	perMinute int           // for all requests together, 0: no limit
	window    time.Duration // of the limit, 0: a minute
	fixed     bool          // the limit counts per clock minute, not for the last 60 seconds
	perAPI    bool          // the limit counts for each API
	only      string        // the limit counts for this API only
	// limits are requests per window by API, each counted for itself. An API that is not
	// in it has no limit. nil: perMinute applies.
	limits     map[string]int
	atOnce     int  // running requests, 0: no limit
	retryAfter bool // a 429 has the header Retry-After
	latency    time.Duration
	issues     int
	health     *healthCC
	// before runs ahead of an answer. A status that is not 0 replaces the answer.
	before func(api string, r *http.Request) int

	mu       sync.Mutex
	accepted map[string][]time.Time
	sent     int
	refused  int
	running  int
	log      []string
}

// documentedLimits are the requests per minute that Cisco documents for Catalyst Center 3.1.6,
// for each API and client address (ADR-0022). The login has none.
var documentedLimits = map[string]int{"assuranceIssues": 50, "siteHealthSummaries": 100, "site-health": 100, "sites": 100}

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

// accept counts a request, or says how long it has to wait for the limit.
func (c *loadCC) accept(api string) (wait time.Duration, ok bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.sent++
	now, key, window := time.Now(), "", c.window
	if window == 0 {
		window = time.Minute
	}
	limit := c.perMinute
	if c.limits != nil {
		limit = c.limits[api]
	}
	if c.perAPI || c.limits != nil {
		key = api
	}
	start := now.Add(-window)
	if c.fixed {
		start = now.Truncate(window).Add(-1)
	}
	inWindow := slices.DeleteFunc(slices.Clone(c.accepted[key]), func(t time.Time) bool { return !t.After(start) })
	limited := limit > 0 && (c.only == "" || c.only == api)
	if limited && len(inWindow) >= limit || c.atOnce > 0 && c.running >= c.atOnce {
		c.refused++
		if len(inWindow) > 0 {
			wait = inWindow[0].Sub(start)
		}
		if c.fixed {
			wait = now.Truncate(window).Add(window).Sub(now)
		}
		return wait, false
	}
	if limited {
		c.accepted[key] = append(inWindow, now)
	}
	c.running++
	return 0, true
}

func (c *loadCC) RoundTrip(r *http.Request) (*http.Response, error) {
	api := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
	answer := func(status int, body string, header http.Header) (*http.Response, error) {
		return &http.Response{StatusCode: status, Header: header, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
	}
	c.mu.Lock()
	c.log = append(c.log, api+"?"+r.URL.RawQuery)
	c.mu.Unlock()
	if wait, ok := c.accept(api); !ok {
		h := http.Header{}
		if c.retryAfter {
			h.Set("Retry-After", strconv.Itoa(int(wait/time.Second)+1))
		}
		time.Sleep(c.latency / 10)
		return answer(http.StatusTooManyRequests, `{}`, h)
	}
	read := time.Now()
	defer func() { c.mu.Lock(); c.running--; c.mu.Unlock() }()
	select {
	case <-time.After(c.latency):
	case <-r.Context().Done():
		return nil, r.Context().Err()
	}
	if c.before != nil {
		if status := c.before(api, r); status != 0 {
			return answer(status, `{}`, http.Header{})
		}
		if err := r.Context().Err(); err != nil {
			return nil, err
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
			// The time of the request and what was asked for.
			rows = append(rows, fmt.Sprintf(`{"issueId":"I%d","name":"n","summary":"s","priority":"P1","status":"active","siteName":"S","siteHierarchy":"Global/S","mostRecentOccurredTime":%d,"description":"%s %s %s"}`,
				i, read.UnixMilli(), strings.Join(q["priority"], "+"), q.Get("startTime"), q.Get("endTime")))
		}
	default:
		rows = c.health.rows(api, q)
		rows = rows[min(offset-1, len(rows)):min(offset-1+limit, len(rows))]
	}
	return answer(http.StatusOK, `{"response":[`+strings.Join(rows, ",")+`]}`, http.Header{})
}

// count returns the requests to an API since the last call, and forgets all.
func (c *loadCC) count(api string) (n int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, l := range c.log {
		if strings.HasPrefix(l, api+"?") {
			n++
		}
	}
	c.log = nil
	return n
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

// datasource returns a new instance. settings are more fields of jsonData, with a comma first.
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

// loadQuery runs a query for the last hours, as a panel or with the header of an alert rule.
func loadQuery(ctx context.Context, ds *Datasource, q string, alert bool) backend.DataResponse {
	return loadQueryRange(ctx, ds, q, time.Now().Add(-loadRange), time.Now(), alert)
}

func loadQueryRange(ctx context.Context, ds *Datasource, q string, from, to time.Time, alert bool) backend.DataResponse {
	req := &backend.QueryDataRequest{PluginContext: backend.PluginContext{DataSourceInstanceSettings: &backend.DataSourceInstanceSettings{}},
		Queries: []backend.DataQuery{{RefID: "A", JSON: []byte(q), TimeRange: backend.TimeRange{From: from, To: to}}}}
	if alert {
		req.Headers = map[string]string{"FromAlert": "true"}
	}
	resp, err := ds.QueryData(ctx, req)
	if err != nil {
		return backend.DataResponse{Error: err}
	}
	return resp.Responses["A"]
}
