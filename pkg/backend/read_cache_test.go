package backend

// Tests of the lists that panels share (ADR-0019). The time is simulated.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
)

const issues25 = `{"limit":25}`

func panel(ds *Datasource, q string) backend.DataResponse {
	return loadQuery(context.Background(), ds, q, false)
}

// readAt returns when the first issue of a result was requested from loadCC.
func readAt(dr backend.DataResponse) time.Time {
	at, _ := dr.Frames[0].Fields[13].ConcreteAt(0)
	t, _ := at.(time.Time)
	return t
}

func (c *readCache) size() (lists, bytes int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, r := range c.reads {
		bytes += r.memory
	}
	return len(c.reads), bytes
}

func readsOf(ds *Datasource) *readCache { return &ds.im.(loadManager).inst.reads }

func TestReadCache_WhatIsShared(t *testing.T) {
	const min, sec = time.Minute, time.Second
	type ask struct {
		q        string
		from, to time.Duration // before now
	}
	hour := ask{issues25, 60 * min, 0}
	for name, c := range map[string]struct {
		first ask
		later time.Duration
		next  ask
		want  bool // no request for the second query
	}{
		"same panel, 20 s later":            {hour, 20 * sec, hour, true},
		"same panel, 32 s later":            {hour, 32 * sec, hour, false},
		"other limit":                       {hour, sec, ask{`{"limit":26}`, 60 * min, 0}, false},
		"other filter":                      {hour, sec, ask{`{"limit":25,"priority":["P1"]}`, 60 * min, 0}, false},
		"other length":                      {hour, sec, ask{issues25, 65 * min, 0}, false},
		"zoomed into the last minutes":      {hour, sec, ask{issues25, 5 * min, 0}, false},
		"today so far":                      {ask{issues25, 600 * min, 0}, 20 * sec, ask{issues25, 600*min + 20*sec, 0}, true},
		"today with the rest of the day":    {ask{issues25, 600 * min, -60 * min}, 20 * sec, ask{issues25, 600*min + 20*sec, -60*min + 20*sec}, true},
		"now delayed by a minute":           {ask{issues25, 60 * min, min}, 20 * sec, ask{issues25, 60 * min, min}, true},
		"fixed range":                       {ask{issues25, 120 * min, 60 * min}, 20 * sec, ask{issues25, 120*min + 20*sec, 60*min + 20*sec}, true},
		"range in the past, moved by 20 s":  {ask{issues25, 120 * min, 60 * min}, 20 * sec, ask{issues25, 120 * min, 60 * min}, false},
		"3 minutes, moved by 15 s":          {ask{issues25, 3 * min, 0}, 15 * sec, ask{issues25, 3 * min, 0}, true},
		"3 minutes, moved by 20 s":          {ask{issues25, 3 * min, 0}, 20 * sec, ask{issues25, 3 * min, 0}, false},
		"two short ranges near now":         {ask{issues25, 5 * sec, 3 * sec}, 0, ask{issues25, 3 * sec, sec}, false},
		"older API, other range":            {ask{loadHealthSave, 60 * min, 0}, 20 * sec, ask{`{"queryType":"siteHealth","metrics":["networkHealthAverage"]}`, 5 * min, 10 * min}, true},
		"older API, one type":               {ask{loadHealthSave, 60 * min, 0}, sec, ask{`{"queryType":"siteHealth","siteType":["area"]}`, 60 * min, 0}, false},
		"older API, other day":              {ask{loadHealthSave, 60 * min, 0}, sec, ask{loadHealthSave, 1500 * min, 1440 * min}, false},
		"new metrics, other columns":        {ask{loadHealthNew, 60 * min, 0}, 20 * sec, ask{`{"queryType":"siteHealth","metrics":["p1IssueCount"]}`, 60 * min, 0}, true},
		"new metrics, other length":         {ask{loadHealthNew, 60 * min, 0}, sec, ask{loadHealthNew, 5 * min, 0}, false},
		"new metrics, end 40 minutes ago":   {ask{loadHealthNew, 60 * min, 0}, sec, ask{loadHealthNew, 100 * min, 40 * min}, false},
		"new metrics, other type":           {ask{loadHealthNew, 60 * min, 0}, sec, ask{loadHealthNew[:len(loadHealthNew)-1] + `,"siteType":["area"]}`, 60 * min, 0}, false},
		"new metrics, day before yesterday": {ask{loadHealthNew, 3000 * min, 2900 * min}, 20 * sec, ask{loadHealthNew, 3000*min + 24*sec, 2900*min + 20*sec}, false},
	} {
		synctest.Test(t, func(t *testing.T) {
			cc := newLoadCC(2, 3, 100, 0)
			cc.latency = time.Millisecond
			ds := cc.datasource(t, "")
			run := func(a ask) backend.DataResponse {
				return loadQueryRange(context.Background(), ds, a.q, time.Now().Add(-a.from), time.Now().Add(-a.to), false)
			}
			start := time.Now()
			if dr := run(c.first); dr.Error != nil || frameRows(dr) == 0 || frameHasNotice(dr, "seconds old") {
				t.Fatalf("%s: %d rows, error %v", name, frameRows(dr), dr.Error)
			}
			sent := cc.sent
			time.Sleep(time.Until(start.Add(c.later)))
			dr := run(c.next)
			if dr.Error != nil || frameRows(dr) == 0 || (cc.sent == sent) != c.want {
				t.Errorf("%s: %d requests, %d rows, error %v; shared: want %v", name, cc.sent-sent, frameRows(dr), dr.Error, c.want)
			}
			if got := frameHasNotice(dr, "seconds old"); got != c.want {
				t.Errorf("%s: notice about the age: %v, want %v", name, got, c.want)
			}
		})
	}
}

// A read that starts later than its query asked, here after the failure of another one, has the
// range of the query. No panel gets a range that ends more than cacheSeconds before its own,
// and the notice does not say less than that.
func TestReadCache_RangeOfALateRead(t *testing.T) {
	shared := 0
	for later := 29 * time.Second; later <= 32*time.Second; later += 100 * time.Millisecond {
		synctest.Test(t, func(t *testing.T) {
			c := newLoadCC(1, 1, 200, 0)
			c.latency = 800 * time.Millisecond
			ds := c.datasource(t, "")
			_, _ = ds.im.(loadManager).inst.client.tokens.Get(context.Background())
			var failed atomic.Bool
			c.before = func(string, *http.Request) int {
				if failed.CompareAndSwap(false, true) {
					return http.StatusInternalServerError
				}
				return 0
			}
			go panel(ds, issues25)
			time.Sleep(10 * time.Millisecond)
			go panel(ds, issues25)
			time.Sleep(later)
			now := time.Now()
			dr := panel(ds, issues25)
			if dr.Error != nil {
				t.Fatal(dr.Error)
			}
			var from, to int64
			text, _ := dr.Frames[0].Fields[10].ConcreteAt(0) // Details: what loadCC was asked for
			_, _ = fmt.Sscan(fmt.Sprint(text), &from, &to)
			moved := time.Duration(now.UnixMilli()-to) * time.Millisecond
			if moved > defaultCacheTime {
				t.Errorf("%s later: the range ends %s before that of the query", later, moved)
			}
			if moved > 0 {
				shared++
				if !frameHasNotice(dr, fmt.Sprintf("up to %d seconds old", int((moved-1)/time.Second)+1)) {
					t.Errorf("%s later: the range ends %s before that of the query, notices %+v", later, moved, dr.Frames[0].Meta.Notices)
				}
			}
			time.Sleep(time.Minute)
		})
	}
	if shared == 0 {
		t.Error("nothing was shared: the test checks nothing")
	}
}

// A query with the header of the alerting sends what it sends without sharing, at the same
// time, whatever panels read or have read. A finished rule leaves nothing for panels.
func TestReadCache_AlertRulesReadThemselves(t *testing.T) {
	for _, q := range []string{issues25, `{"limit":100}`, loadHealthSave, loadHealthNew} {
		for _, before := range []time.Duration{0, 300 * time.Millisecond, 2 * time.Second, 10 * time.Second, 29 * time.Second} {
			var want []string
			var wantTook time.Duration
			for _, settings := range []string{`,"cacheSeconds":0`, "", `,"cacheSeconds":300`} {
				synctest.Test(t, func(t *testing.T) {
					c := newLoadCC(20, 100, 200, 0)
					ds := c.datasource(t, settings)
					panel(ds, `{"limit":1}`) // login
					var wg sync.WaitGroup
					if settings != "" || before > 0 {
						wg.Go(func() { panel(ds, q+" ") })
					}
					time.Sleep(before)
					c.mu.Lock()
					c.log = nil
					c.mu.Unlock()
					start := time.Now()
					dr := loadQuery(context.Background(), ds, q, true)
					took := time.Since(start)
					if dr.Error != nil || frameRows(dr) == 0 || frameHasNotice(dr, "seconds old") {
						t.Errorf("%s: %d rows, error %v", q, frameRows(dr), dr.Error)
					}
					if q == issues25 && readAt(dr).Before(start.Truncate(time.Millisecond)) {
						t.Errorf("%s, %s after a panel: read before the rule asked", q, before)
					}
					wg.Wait()
					if before < 10*time.Second { // the requests of the panel are mixed in
						return
					}
					if want == nil {
						want, wantTook = c.log, took
					}
					if fmt.Sprint(c.log) != fmt.Sprint(want) || took != wantTook {
						t.Errorf("%s, %s after a panel, %s: %d requests in %s, want %d in %s", q, before, settings, len(c.log), took, len(want), wantTook)
					}
				})
			}
		}
	}
}

// F3 and F9 of review 5: a panel with the same query changes neither the time nor the data of
// a rule, also with a slow server. Any spelling of the header counts.
func TestReadCache_RuleNextToARunningPanel(t *testing.T) {
	for _, header := range []string{"FromAlert", "fromalert", "FROMALERT"} {
		synctest.Test(t, func(t *testing.T) {
			c := newLoadCC(1, 1, 200, 0)
			c.latency = 3700 * time.Millisecond
			ds := c.datasource(t, "")
			panel(ds, `{"limit":1}`)
			go panel(ds, `{"limit":100}`)
			time.Sleep(2 * time.Second)
			start := time.Now()
			resp, err := ds.QueryData(context.Background(), &backend.QueryDataRequest{Headers: map[string]string{header: "true"},
				PluginContext: backend.PluginContext{DataSourceInstanceSettings: &backend.DataSourceInstanceSettings{}},
				Queries:       []backend.DataQuery{{RefID: "A", JSON: []byte(`{"limit":100}`), TimeRange: backend.TimeRange{From: start.Add(-loadRange), To: start}}}})
			if err != nil || resp.Responses["A"].Error != nil {
				t.Fatal(err, resp.Responses["A"].Error)
			}
			if took := time.Since(start); took != 4*c.latency || readAt(resp.Responses["A"]).Before(start.Truncate(time.Millisecond)) {
				t.Errorf("%s: %s for 4 answers of %s, read at %s", header, took, c.latency, readAt(resp.Responses["A"]).Sub(start))
			}
			time.Sleep(time.Minute)
		})
	}
}

// The read of a shared list began at most cacheSeconds before the panel asked, and at most 5
// seconds if it was still running then (ADR-0019). The notice shows the age when the panel gets
// the list. No panel waits longer than for its own read.
func TestReadCache_AgeWhenThePanelGetsIt(t *testing.T) {
	finished, running := 0, 0
	for _, latency := range []time.Duration{10 * time.Millisecond, time.Second, 4 * time.Second, 9 * time.Second} {
		for _, seconds := range []int{1, 10, 30} {
			for later := time.Duration(0); later <= 45*time.Second; later += time.Second {
				synctest.Test(t, func(t *testing.T) {
					c := newLoadCC(1, 1, 200, 0)
					c.latency = latency
					ds := c.datasource(t, fmt.Sprintf(`,"cacheSeconds":%d`, seconds))
					panel(ds, `{"limit":1}`)
					go panel(ds, `{"limit":100}`)
					time.Sleep(later)
					synctest.Wait()
					start := time.Now()
					dr := panel(ds, `{"limit":100}`)
					if dr.Error != nil {
						t.Fatal(dr.Error)
					}
					age, took, asked := time.Since(readAt(dr)), time.Since(start), start.Sub(readAt(dr)).Truncate(time.Millisecond)
					name := fmt.Sprintf("%s per answer, %d s, asked after %s: got it after %s, %s old", latency, seconds, later, took, age)
					if took > 4*latency {
						t.Errorf("%s: later than without the other panel", name)
					}
					if asked < time.Second {
						if frameHasNotice(dr, "seconds old") {
							t.Errorf("%s: a notice about fresh data", name)
						}
						return
					}
					most := time.Duration(seconds) * time.Second
					if took == 0 {
						finished++
					} else {
						running++
						most = min(most, joinTime)
					}
					if asked > most {
						t.Errorf("%s: the read began %s before the panel asked, want at most %s", name, asked, most)
					}
					if !frameHasNotice(dr, fmt.Sprintf("up to %d seconds old", int((age-time.Millisecond)/time.Second)+1)) {
						t.Errorf("%s: notices %+v", name, dr.Frames[0].Meta)
					}
				})
			}
		}
	}
	if finished < 50 || running < 20 {
		t.Errorf("only %d finished and %d running reads were shared: the test checks nothing", finished, running)
	}
}

// F2 and F3 of review 6: with slow reads, no viewer waits longer or gets less than without
// sharing, whatever the others do.
func TestReadCache_SlowReads(t *testing.T) {
	const ms = time.Millisecond
	type answer struct {
		rows   int
		notice bool
		err    string
		took   time.Duration
	}
	for _, c := range []struct {
		q        string
		settings string
		latency  time.Duration
		viewers  int
		leaves   time.Duration // the first viewer, 0: stays
	}{
		{`{"limit":1000}`, "", 300 * ms, 4, 0},
		{`{"limit":1000}`, "", 700 * ms, 4, 0},
		{`{"limit":1000}`, "", 800 * ms, 2, 0},
		{`{"limit":1000}`, "", 800 * ms, 4, 0},
		{`{"limit":1000}`, "", 2000 * ms, 4, 0},
		{`{"limit":1000}`, "", 2900 * ms, 2, 0},
		{`{"limit":1000}`, "", 2900 * ms, 4, 0},
		{`{"limit":1000}`, `,"cacheSeconds":1`, 800 * ms, 4, 0},
		{`{"limit":1000}`, `,"cacheSeconds":5`, 800 * ms, 4, 0},
		{`{"limit":1000}`, `,"cacheSeconds":300`, 800 * ms, 4, 0},
		{`{"limit":1000}`, "", 800 * ms, 3, 6 * time.Second},
		{`{"limit":1000}`, "", 2900 * ms, 3, 6 * time.Second},
		{`{"queryType":"siteHealth"}`, "", 500 * ms, 4, 0},
		{`{"queryType":"siteHealth"}`, "", 1500 * ms, 4, 0},
		{`{"queryType":"siteHealth"}`, "", 2500 * ms, 2, 0},
		{`{"queryType":"siteHealth"}`, "", 11000 * ms, 2, 0}, // half of it at the deadline
	} {
		run := func(settings string) (all []answer, sent int) {
			synctest.Test(t, func(t *testing.T) {
				cc := newLoadCC(100, 400, 1000, 0)
				cc.latency = c.latency
				ds := cc.datasource(t, settings)
				_, _ = ds.im.(loadManager).inst.client.tokens.Get(context.Background())
				all = make([]answer, c.viewers)
				var wg sync.WaitGroup
				for v := range all {
					wg.Go(func() {
						time.Sleep(time.Duration(v) * 300 * ms)
						ctx, cancel := context.WithCancel(context.Background())
						defer cancel()
						if v == 0 && c.leaves > 0 {
							time.AfterFunc(c.leaves, cancel)
						}
						start := time.Now()
						dr := loadQuery(ctx, ds, c.q, false)
						all[v] = answer{frameRows(dr), frameHasNotice(dr, "are missing"), fmt.Sprint(dr.Error), time.Since(start)}
					})
				}
				wg.Wait()
				time.Sleep(5 * time.Minute) // synctest fails if a read is left
				cc.mu.Lock()
				defer cc.mu.Unlock()
				sent = cc.sent
			})
			return all, sent
		}
		alone, most := run(`,"cacheSeconds":0`)
		got, sent := run(c.settings)
		for v := range got {
			g, a := got[v], alone[v]
			if g.took > a.took || g.rows != a.rows || g.notice != a.notice || g.err != a.err {
				t.Errorf("%s%s, %s per answer, viewer %d of %d: %+v, without sharing %+v", c.q, c.settings, c.latency, v+1, c.viewers, g, a)
			}
		}
		if t.Logf("%s%s, %s per answer, %d viewers, the first leaves after %s: %d requests, without sharing %d", c.q, c.settings, c.latency, c.viewers, c.leaves, sent, most); c.leaves == 0 && sent > most {
			t.Errorf("%s%s, %s per answer: %d requests, without sharing %d", c.q, c.settings, c.latency, sent, most)
		}
	}
}

// F3 of review 6: at the deadline of 2 minutes, a panel gets the part of the older site health
// that was read, with a notice, as without sharing. This does not depend on chance.
func TestReadCache_PartAtTheDeadline(t *testing.T) {
	for name, c := range map[string]struct {
		areas    int
		areaPage time.Duration // per answer; no building arrives in time
		want     int           // rows
	}{
		"areas are fast": {100, 100 * time.Millisecond, 100},
		// 21 pages, the last after 117.6 s: the own read of the second viewer has no area then.
		"areas just in time": {1000, 5600 * time.Millisecond, 1000},
		"nothing in time":    {1000, 6 * time.Second, 0},
	} {
		for range 4 {
			synctest.Test(t, func(t *testing.T) {
				cc := newLoadCC(c.areas, 400, 5, 0)
				cc.latency = time.Millisecond
				cc.before = func(_ string, r *http.Request) int {
					wait := time.Duration(0)
					switch r.URL.Query().Get("siteType") {
					case "AREA":
						wait = c.areaPage - cc.latency
					case "BUILDING":
						wait = 25 * time.Second
					}
					select {
					case <-time.After(wait):
					case <-r.Context().Done():
					}
					return 0
				}
				ds := cc.datasource(t, "")
				_, _ = ds.im.(loadManager).inst.client.tokens.Get(context.Background())
				var wg sync.WaitGroup
				for v := range 3 {
					wg.Go(func() {
						time.Sleep(time.Duration(v) * 300 * time.Millisecond)
						start := time.Now()
						dr := loadQuery(context.Background(), ds, loadHealthSave, v == 2) // the last one is a rule
						ok := dr.Error == nil && frameHasNotice(dr, "Sites of type BUILDING are missing")
						if c.want == 0 {
							ok = dr.Error != nil && strings.Contains(dr.Error.Error(), "did not answer in time")
						}
						if took := time.Since(start); !ok || frameRows(dr) != c.want || took > queryTimeout {
							t.Errorf("%s, viewer %d: %d rows after %s, error %v; want %d", name, v+1, frameRows(dr), took, dr.Error, c.want)
						}
					})
				}
				wg.Wait()
				if n, _ := readsOf(ds).size(); n != 0 {
					t.Errorf("%s: %d lists are kept", name, n)
				}
				time.Sleep(time.Minute)
			})
		}
	}
}

// Failures and lists that are not complete are not kept (F10), and all types of the older
// site health are read again: one list never has parts of different age.
func TestReadCache_OnlyCompleteListsAreKept(t *testing.T) {
	is := func(want string) func(string, *http.Request) bool {
		return func(api string, _ *http.Request) bool { return api == want }
	}
	for _, c := range []struct {
		name, q, api string
		broken       func(api string, r *http.Request) bool
		status       int
		requests     int // of the second query
		notice       string
	}{
		{"issues 500", `{}`, "assuranceIssues", is("assuranceIssues"), 500, 1, ""},
		{"site health 500", loadHealthSave, "site-health", is("site-health"), 500, 2, ""},
		{"summaries 500", loadHealthNew, "siteHealthSummaries", is("siteHealthSummaries"), 500, 1, ""},
		{"half of the site health", loadHealthSave, "site-health", func(_ string, r *http.Request) bool { return r.URL.Query().Get("siteType") == "BUILDING" }, 500, 2, "are missing"},
	} {
		synctest.Test(t, func(t *testing.T) {
			cc := newLoadCC(2, 3, 5, 0)
			broken := true
			cc.before = func(api string, r *http.Request) int {
				if broken && c.broken(api, r) {
					return c.status
				}
				return 0
			}
			ds := cc.datasource(t, "")
			if dr := panel(ds, c.q); (dr.Error == nil) != (c.notice != "") || c.notice != "" && !frameHasNotice(dr, c.notice) {
				t.Fatalf("%s: error %v", c.name, dr.Error)
			}
			broken = false
			cc.count(c.api)
			dr := panel(ds, c.q)
			if n := cc.count(c.api); dr.Error != nil || n != c.requests || frameRows(dr) != 5 || frameHasNotice(dr, "missing") {
				t.Errorf("%s: %d requests, %d rows, error %v", c.name, n, frameRows(dr), dr.Error)
			}
			broken = true
			time.Sleep(defaultCacheTime + time.Second)
			if dr := panel(ds, c.q); dr.Error == nil && !frameHasNotice(dr, "missing") {
				t.Errorf("%s: an old list hides the failure", c.name)
			}
		})
	}
}

func TestReadCache_RepeatedPageIsNotKept(t *testing.T) {
	page := func(w http.ResponseWriter, r *http.Request) {
		var rows []string
		for i := range issuesPageSize {
			rows = append(rows, fmt.Sprintf(`{"issueId":"I%d"}`, i))
		}
		_, _ = io.WriteString(w, `{"response":[`+strings.Join(rows, ",")+`]}`)
	}
	n := 0
	srv := revServer(t, func(w http.ResponseWriter, r *http.Request) { n++; page(w, r) })
	ds, pc := NewDatasource(), secPC(1, 1, "u", srv.URL, false, tokenOnly)
	for i := range 3 {
		before := n
		dr := secQuery(context.Background(), ds, pc, `{"limit":100}`)
		if n == before || dr.Error != nil || !frameHasNotice(dr, "did not return the complete list") {
			t.Errorf("query %d: %d requests, error %v", i, n-before, dr.Error)
		}
	}
}

// A4: what one user does or meets does not change what another one gets with the same query.
// alone is the time without the other user.
func TestReadCache_OtherUsersDoNotMatter(t *testing.T) {
	const alone = 4 * 300 * time.Millisecond
	first := func(c *loadCC, n int, do func(r *http.Request) int) { // the first n requests for issues
		c.before = func(api string, r *http.Request) int {
			if api != "assuranceIssues" {
				return 0
			}
			c.mu.Lock()
			n--
			mine := n >= 0
			c.mu.Unlock()
			if mine {
				return do(r)
			}
			return 0
		}
	}
	for _, c := range []struct {
		name     string
		leave    time.Duration // when the other user goes away
		setup    func(*loadCC)
		later    time.Duration // when this one asks
		most     time.Duration // and how long it takes at most
		deadline bool          // the other query has a deadline, instead of being cancelled
	}{
		{"closes the dashboard", 700 * time.Millisecond, nil, 500 * time.Millisecond, alone, false},
		{"closes it before this one asks", 400 * time.Millisecond, nil, 500 * time.Millisecond, alone, false},
		{"has less time", 700 * time.Millisecond, nil, 500 * time.Millisecond, alone + 200*time.Millisecond, true},
		{"gets an error", time.Minute, func(c *loadCC) { first(c, 1, func(*http.Request) int { return 500 }) }, 200 * time.Millisecond, alone + 100*time.Millisecond, false},
		{"gets a 429", time.Minute, func(c *loadCC) { first(c, 1, func(*http.Request) int { return 429 }) }, 200 * time.Millisecond, alone + 100*time.Millisecond, false},
		{"meets a request that hangs", time.Minute, func(c *loadCC) {
			first(c, 1, func(r *http.Request) int { <-r.Context().Done(); return 0 })
		}, 200 * time.Millisecond, alone + joinTime, false},
	} {
		synctest.Test(t, func(t *testing.T) {
			cc := newLoadCC(1, 1, 200, 0)
			ds := cc.datasource(t, "")
			_, _ = ds.im.(loadManager).inst.client.tokens.Get(context.Background())
			if c.setup != nil {
				c.setup(cc)
			}
			ctx, cancel := context.WithCancel(context.Background())
			if c.deadline {
				ctx, cancel = context.WithTimeout(ctx, c.leave)
			} else {
				time.AfterFunc(c.leave, cancel)
			}
			defer cancel()
			go loadQuery(ctx, ds, `{"limit":100}`, false)
			time.Sleep(c.later)
			start := time.Now()
			dr := panel(ds, `{"limit":100}`)
			if took := time.Since(start); dr.Error != nil || frameRows(dr) != 100 || took > c.most {
				t.Errorf("the other user %s: %d rows after %s, error %v; want at most %s", c.name, frameRows(dr), took, dr.Error, c.most)
			}
			time.Sleep(10 * time.Minute)
			if n, _ := readsOf(ds).size(); n != 0 {
				t.Errorf("the other user %s: %d reads are left", c.name, n)
			}
		})
	}
}

// Queries at the same moment share one read, and the read stops when the last one leaves.
func TestReadCache_RunningReads(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := newLoadCC(1, 0, 1000, 0)
		ds := c.datasource(t, "")
		var wg sync.WaitGroup
		for range 20 {
			wg.Go(func() {
				if dr := panel(ds, `{"limit":100}`); dr.Error != nil || frameRows(dr) != 100 || frameHasNotice(dr, "seconds old") && time.Since(readAt(dr)) < time.Second {
					t.Errorf("%d rows, error %v", frameRows(dr), dr.Error)
				}
			})
		}
		wg.Wait()
		if n := c.count("assuranceIssues"); n != 4 {
			t.Errorf("%d requests, want 4", n)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 700*time.Millisecond)
		defer cancel()
		for range 5 {
			wg.Go(func() { loadQuery(ctx, ds, `{"limit":1000}`, false) })
		}
		wg.Wait()
		time.Sleep(time.Minute)
		if n := c.count("assuranceIssues"); n != 3 {
			t.Errorf("%d requests after all left, want 3", n)
		}
	})
}

// With cacheSeconds 0, Save & test and variables, nothing is shared.
func TestReadCache_WhoDoesNotShare(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := newLoadCC(1, 0, 5, 0)
		off, ds := c.datasource(t, `,"cacheSeconds":0`), c.datasource(t, "")
		pc := backend.PluginContext{DataSourceInstanceSettings: &backend.DataSourceInstanceSettings{}}
		panel(off, issues25)
		panel(ds, issues25)
		c.count("")
		for name, ask := range map[string]func(){
			"cacheSeconds 0": func() { panel(off, issues25) },
			"Save & test":    func() { _, _ = ds.CheckHealth(context.Background(), &backend.CheckHealthRequest{PluginContext: pc}) },
			"variables": func() {
				_ = ds.CallResource(context.Background(), &backend.CallResourceRequest{PluginContext: pc, Method: "GET", Path: "issues", URL: "issues"}, &mockResourceSender{})
			},
		} {
			ask()
			ask()
			if n := c.count("assuranceIssues"); n != 2 {
				t.Errorf("%s: %d requests, want 2", name, n)
			}
		}
		if n, _ := readsOf(off).size(); n != 0 {
			t.Errorf("%d lists are kept with cacheSeconds 0", n)
		}
	})
}

// A 429 for one of the two lists of the older site health is an error for everybody.
func TestSiteHealth_HalfBecauseOf429IsAnError(t *testing.T) {
	for _, limited := range []string{"AREA", "BUILDING"} {
		for _, alert := range []bool{false, true} {
			synctest.Test(t, func(t *testing.T) {
				c := newLoadCC(2, 3, 5, 0)
				c.before = func(_ string, r *http.Request) int {
					if r.URL.Query().Get("siteType") == limited {
						return http.StatusTooManyRequests
					}
					return 0
				}
				dr := loadQuery(context.Background(), c.datasource(t, ""), loadHealthSave, alert)
				if dr.Error == nil || !strings.Contains(dr.Error.Error(), "429 Too Many Requests: Catalyst Center rate limit reached") {
					t.Errorf("%s, alert %v: %d rows, error %v", limited, alert, frameRows(dr), dr.Error)
				}
			})
		}
	}
}

// The column siteHierarchy is added to the rows of one query only.
func TestReadCache_RowsAreNotChanged(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cc := newLoadCC(2, 8, 5, 0)
		cc.latency = time.Millisecond // no notice about the age
		ds := cc.datasource(t, "")
		answer := func(q string) string {
			b, err := json.Marshal(panel(ds, q))
			if err != nil {
				t.Error(err)
			}
			return string(b)
		}
		all, paths := `{"queryType":"siteHealth"}`, `{"queryType":"siteHealth","metrics":["siteHierarchy"]}`
		before := answer(all)
		var wg sync.WaitGroup
		for n := range 20 {
			wg.Go(func() { answer([]string{all, paths}[n%2]) })
		}
		wg.Wait()
		if !strings.Contains(answer(paths), "Global/Area") {
			t.Error("no paths")
		}
		if after := answer(all); after != before {
			t.Errorf("before %.300s\nafter %.300s", before, after)
		}
	})
}

func TestReadCache_MemoryIsBounded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := &readCache{maxAge: time.Minute}
		ctx, cancel := context.WithTimeout(context.Background(), time.Hour)
		defer cancel()
		read := func(key string, memory int) {
			row := map[string]any{"a": strings.Repeat("x", max(0, memory-500))}
			_, _ = c.get(ctx, &QueryModel{}, apiIssues, readKey{params: key}, func(context.Context) (rowList, error) { return rowList{rows: []map[string]any{row}}, nil })
		}
		check := func(what string, n int) {
			t.Helper()
			if lists, bytes := c.size(); lists != n || bytes > maxCacheBytes {
				t.Errorf("%s: %d lists with %d bytes, want %d", what, lists, bytes, n)
			}
		}
		read("too large", maxCacheBytes+1000)
		check("too large", 0)
		for n := range 10 {
			read(fmt.Sprint(n), maxCacheBytes/3)
		}
		check("large ones", 3)
		for n := range 2 * maxCachedReads {
			read(fmt.Sprint("small ", n), 1)
		}
		check("small ones", maxCachedReads)
		time.Sleep(time.Minute)
		synctest.Wait()
		check("later, without a query", 0)
		read("x", 1)
		c.close()
		check("closed", 0)
		read("x", 1)
		check("after the end", 0)
	})
}

// The estimate is not below the real memory: different large lists of one data source.
func TestReadCache_RealMemory(t *testing.T) {
	url := pagedServer(t, 40, "issueId", `,"description":"`+strings.Repeat("d", 12000)+`"`+manyFields(40, "1"))
	ds, pc := NewDatasource(), secPC(1, 1, "u", url, false, tokenOnly)
	heap := func() uint64 {
		runtime.GC()
		runtime.GC()
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		return m.HeapAlloc
	}
	before := heap()
	for n := range 8 {
		if dr := secQuery(context.Background(), ds, pc, fmt.Sprintf(`{"limit":%d}`, 961+n)); dr.Error != nil {
			t.Fatal(dr.Error)
		}
	}
	if grown := int64(heap()) - int64(before); grown > maxCacheBytes*5/4 || grown < maxCacheBytes/4 {
		t.Errorf("%d MiB are kept, want at most %d", grown>>20, maxCacheBytes>>20)
	}
	runtime.KeepAlive(ds)
}

// Queries that run while the data source is replaced end as before, and nothing stays.
func TestReadCache_Dispose(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := newLoadCC(1, 0, 1000, 0)
		ds := c.datasource(t, "")
		panel(ds, issues25)
		var wg sync.WaitGroup
		for n := range 10 {
			wg.Go(func() {
				if dr := panel(ds, fmt.Sprintf(`{"limit":%d}`, 200+n/2)); dr.Error != nil {
					t.Error(dr.Error)
				}
			})
		}
		time.Sleep(time.Second)
		ds.im.(loadManager).inst.Dispose()
		ds.im.(loadManager).inst.Dispose()
		wg.Wait()
		if n, _ := readsOf(ds).size(); n != 0 {
			t.Errorf("%d lists are left", n)
		}
	}) // synctest fails if a goroutine is left
}

// Lists of a data source that is gone do not stay in memory until they are too old.
func TestReadCache_IsFreedWithTheDataSource(t *testing.T) {
	freed := make(chan struct{})
	func() {
		c := &readCache{maxAge: maxCacheTime}
		runtime.AddCleanup(c, func(struct{}) { close(freed) }, struct{}{})
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		_, _ = c.get(ctx, &QueryModel{}, apiIssues, readKey{}, func(context.Context) (rowList, error) { return rowList{}, nil })
	}()
	for range 50 {
		runtime.GC()
		select {
		case <-freed:
			return
		case <-time.After(20 * time.Millisecond):
		}
	}
	t.Error("still in memory")
}

func TestReadCache_Panic(t *testing.T) {
	c := &readCache{maxAge: time.Minute}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	_, err := c.get(ctx, &QueryModel{}, apiIssues, readKey{}, func(context.Context) (rowList, error) { panic("x") })
	if n, _ := c.size(); err == nil || !strings.Contains(err.Error(), "internal error") || n != 0 {
		t.Errorf("%d lists, error %v", n, err)
	}
}

// Many users with random queries, failures, cancellations and a limit: every answer belongs
// to its question and is not too old.
func TestReadCache_RandomQueries(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := newLoadCC(1, 0, 120, 400)
		var mu sync.Mutex
		random := rand.New(rand.NewSource(5))
		rnd := func(n int) int { mu.Lock(); defer mu.Unlock(); return random.Intn(n) }
		c.before = func(string, *http.Request) int {
			time.Sleep(time.Duration(rnd(900)) * time.Millisecond)
			if rnd(40) == 0 {
				return http.StatusInternalServerError
			}
			return 0
		}
		ds := c.datasource(t, "")
		right, shared := 0, 0
		var wg sync.WaitGroup
		for range 60 {
			wg.Go(func() {
				for range 40 {
					time.Sleep(time.Duration(rnd(20000)) * time.Millisecond)
					prio, limit, length := fmt.Sprint("P", 1+rnd(2)), 25*(1+rnd(4)), time.Duration(1+rnd(2))*time.Hour
					start := time.Now()
					end := start.Add(-time.Duration(rnd(2)) * 30 * time.Minute)
					ctx, cancel := context.WithTimeout(context.Background(), time.Duration(1+rnd(90))*time.Second)
					alert := rnd(3) == 0
					dr := loadQueryRange(ctx, ds, fmt.Sprintf(`{"limit":%d,"priority":[%q]}`, limit, prio), end.Add(-length), end, alert)
					cancel()
					if dr.Error != nil {
						continue
					}
					text, _ := dr.Frames[0].Fields[10].ConcreteAt(0) // Details: what loadCC was asked for
					var p string
					var from, to int64
					_, _ = fmt.Sscan(fmt.Sprint(text), &p, &from, &to)
					moved, asked := end.UnixMilli()-to, start.Truncate(time.Millisecond).Sub(readAt(dr))
					old, most := asked > 0, defaultCacheTime
					if time.Since(start) > 0 { // the read was still running
						most = joinTime
					}
					if frameRows(dr) != limit || p != prio || time.Duration(to-from)*time.Millisecond != length || moved != 0 && (moved < 0 || moved > 30000 || end != start) ||
						old && (alert || asked > most) {
						t.Errorf("asked for %s %d %s until %d, alert %v: got %d rows, %v, read %s before", prio, limit, length, end.UnixMilli(), alert, frameRows(dr), text, asked)
					}
					mu.Lock()
					right++
					if old {
						shared++
					}
					mu.Unlock()
				}
			})
		}
		wg.Wait()
		if t.Logf("%d answers, %d of them shared", right, shared); right < 1000 || shared < 100 {
			t.Error("too few to say something")
		}
	})
}

// Nothing crosses organizations, data sources, credentials or changed settings.
func TestSec_ReadCacheIsPerDataSource(t *testing.T) {
	cc := newFakeCC(t)
	ds := NewDatasource()
	secure := map[string]string{"username": cc.Username, "password": cc.Password}
	ask := func(pc backend.PluginContext) (backend.DataResponse, int) {
		before := len(cc.Requests(epIssues))
		dr := secQuery(context.Background(), ds, pc, `{}`)
		return dr, len(cc.Requests(epIssues)) - before
	}
	first := secPC(1, 1, "u", cc.URL(), false, secure)
	if dr, n := ask(first); dr.Error != nil || n != 1 {
		t.Fatalf("%d requests, error %v", n, dr.Error)
	}
	if _, n := ask(first); n != 0 {
		t.Fatalf("the same data source: %d requests", n)
	}
	for name, pc := range map[string]backend.PluginContext{
		"same UID in another organization": secPC(2, 2, "u", cc.URL(), false, secure),
		"another data source":              secPC(1, 3, "v", cc.URL(), false, secure),
	} {
		if dr, n := ask(pc); dr.Error != nil || n != 1 {
			t.Errorf("%s: %d requests, error %v", name, n, dr.Error)
		}
	}
	if dr, n := ask(secPC(2, 4, "u", cc.URL(), false, nil)); dr.Error == nil || n != 0 {
		t.Errorf("no credentials: %d rows, %d requests", frameRows(dr), n)
	}
	// The same data source with a wrong password, then with another address.
	if dr, _ := ask(secPC(1, 1, "u", cc.URL(), false, map[string]string{"username": cc.Username, "password": "wrong"})); dr.Error == nil {
		t.Errorf("wrong password: %d rows of the former settings", frameRows(dr))
	}
	other := newFakeCC(t)
	other.Issues = nil
	if dr, _ := ask(secPC(1, 1, "u", other.URL(), false, secure)); dr.Error != nil || frameRows(dr) != 0 {
		t.Errorf("another address: %d rows, error %v", frameRows(dr), dr.Error)
	}
}

func TestParseInstanceSettings_CacheSeconds(t *testing.T) {
	const wrong = "jsonData.cacheSeconds must be a whole number from 0 to 300"
	for in, want := range map[string]struct {
		cache time.Duration
		err   string
	}{
		``:                      {defaultCacheTime, ""},
		`,"cacheSeconds":null`:  {defaultCacheTime, ""},
		`,"cacheSeconds":0`:     {0, ""},
		`,"cacheSeconds":300`:   {5 * time.Minute, ""},
		`,"cacheSeconds":301`:   {0, wrong},
		`,"cacheSeconds":-1`:    {0, wrong},
		`,"cacheSeconds":1.5`:   {0, wrong},
		`,"cacheSeconds":1e99`:  {0, wrong},
		`,"cacheSeconds":"30"`:  {0, "jsonData.cacheSeconds must be a number"},
		`,"cacheSeconds":true`:  {0, "jsonData.cacheSeconds must be a number"},
		`,"cacheSeconds":false`: {0, "jsonData.cacheSeconds must be a number"},
	} {
		s, err := ParseInstanceSettings([]byte(`{"baseUrl":"https://cc.example"`+in+`}`), nil)
		if want.err != "" {
			if err == nil || !strings.Contains(err.Error(), want.err) {
				t.Errorf("%s: error %v", in, err)
			}
			continue
		}
		if err != nil || s.CacheTime != want.cache {
			t.Errorf("%s: %+v, error %v", in, s, err)
		}
	}
}
