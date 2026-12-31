package backend

// Upstream request budget: Catalyst Center allows a limited number of requests
// per minute (50 on the issues API), so the request count of a panel refresh is
// the main performance figure of this plugin.

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
)

// total returns the number of requests the fake received on all endpoints.
func (f *fakeCC) total() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.requests)
}

func TestUpstreamRequestsPerPanelRefresh(t *testing.T) {
	siteIDs := func(f *fakeCC) []string {
		var ids []string
		for _, s := range f.Sites {
			ids = append(ids, s.ID)
		}
		return ids
	}
	cases := []struct {
		name       string
		setup      func(f *fakeCC)
		query      func(f *fakeCC) map[string]any
		cold, warm int
		fails      bool
	}{
		{"limit 25", nil, func(*fakeCC) map[string]any { return map[string]any{"limit": 25} }, 2, 1, false},
		{"limit 100", nil, func(*fakeCC) map[string]any { return map[string]any{"limit": 100} }, 5, 4, false},
		{"no limit, 1204 issues", func(f *fakeCC) { f.addIssues(1000, f.Sites[3]) }, func(*fakeCC) map[string]any { return map[string]any{} }, 5, 4, false},
		// With a site filter, the first query also reads the site list (ADR-0011).
		{"8 sites, limit 100", nil, func(f *fakeCC) map[string]any { return map[string]any{"limit": 100, "siteId": siteIDs(f)} }, 6, 4, false},
		{"8 sites, 4 issues", func(f *fakeCC) { f.Issues = f.defaultIssues() }, func(f *fakeCC) map[string]any { return map[string]any{"limit": 100, "siteId": siteIDs(f)} }, 3, 1, false},
		{"site list answers 502, limit 25", func(f *fakeCC) { f.SetStatus(epSites, 502) }, func(*fakeCC) map[string]any { return map[string]any{"limit": 25} }, 2, 1, false},
		{"issues API answers 403", func(f *fakeCC) { f.SetStatus(epIssues, 403) }, func(*fakeCC) map[string]any { return map[string]any{"limit": 25} }, 2, 1, true},
		{"wrong password", func(f *fakeCC) { f.SetStatus(epToken, 401) }, func(*fakeCC) map[string]any { return map[string]any{"limit": 25} }, 1, 0, true},
		{"site health, area and building", nil, func(*fakeCC) map[string]any { return map[string]any{"queryType": "siteHealth"} }, 3, 2, false},
		{"site health, metric of the new API", nil, func(*fakeCC) map[string]any {
			return map[string]any{"queryType": "siteHealth", "metrics": []string{"issueCount"}}
		}, 3, 1, false},
		{"site health, new API answers 500", func(f *fakeCC) { f.SetStatus(epSiteHealthSummaries, 500) }, func(*fakeCC) map[string]any {
			return map[string]any{"queryType": "siteHealth", "metrics": []string{"issueCount"}}
		}, 3, 1, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFakeCC(t)
			f.LimitMode = limitStrict
			f.addIssues(200, f.Sites[3])
			if c.setup != nil {
				c.setup(f)
			}
			ds := NewDatasource()
			ask := func(pc backend.PluginContext) {
				q, _ := json.Marshal(c.query(f))
				secQuery(context.Background(), ds, pc, string(q))
			}
			ask(noCache(f.pluginContext("count")))
			cold := f.total()
			ask(noCache(f.pluginContext("count")))
			warm := f.total() - cold
			t.Logf("COUNT %-34s cold %d, refresh %d", c.name, cold, warm)
			if cold != c.cold || warm != c.warm {
				t.Errorf("upstream requests: cold %d, refresh %d; want %d and %d", cold, warm, c.cold, c.warm)
			}
			// By default, a refresh within 30 seconds uses the list again. A failure is not kept.
			ask(f.pluginContext("shared"))
			before := f.total()
			ask(f.pluginContext("shared"))
			want := 0
			if c.fails {
				want = c.warm
			}
			if n := f.total() - before; n != want {
				t.Errorf("refresh with the default settings: %d requests, want %d", n, want)
			}
		})
	}
}
