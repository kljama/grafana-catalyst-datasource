package backend

// Upstream request budget: Catalyst Center allows a limited number of requests
// per minute (50 on the issues API), so the request count of a panel refresh is
// the main performance figure of this plugin.

import (
	"testing"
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
	}{
		{"limit 25", nil, func(*fakeCC) map[string]any { return map[string]any{"limit": 25} }, 2, 1},
		{"limit 100", nil, func(*fakeCC) map[string]any { return map[string]any{"limit": 100} }, 5, 4},
		{"no limit, 1204 issues", func(f *fakeCC) { f.addIssues(1000, f.Sites[3]) }, func(*fakeCC) map[string]any { return map[string]any{} }, 5, 4},
		// With a site filter, the first query also reads the site list (ADR-0011).
		{"8 sites, limit 100", nil, func(f *fakeCC) map[string]any { return map[string]any{"limit": 100, "siteId": siteIDs(f)} }, 6, 4},
		{"8 sites, 4 issues", func(f *fakeCC) { f.Issues = f.defaultIssues() }, func(f *fakeCC) map[string]any { return map[string]any{"limit": 100, "siteId": siteIDs(f)} }, 3, 1},
		{"site list answers 502, limit 25", func(f *fakeCC) { f.SetStatus(epSites, 502) }, func(*fakeCC) map[string]any { return map[string]any{"limit": 25} }, 2, 1},
		{"issues API answers 403", func(f *fakeCC) { f.SetStatus(epIssues, 403) }, func(*fakeCC) map[string]any { return map[string]any{"limit": 25} }, 2, 1},
		{"wrong password", func(f *fakeCC) { f.SetStatus(epToken, 401) }, func(*fakeCC) map[string]any { return map[string]any{"limit": 25} }, 1, 0},
		{"site health, area and building", nil, func(*fakeCC) map[string]any { return map[string]any{"queryType": "siteHealth"} }, 3, 2},
		{"site health, metrics of the new API", nil, func(*fakeCC) map[string]any {
			return map[string]any{"queryType": "siteHealth", "metrics": []string{"clientCount"}}
		}, 2, 1},
		{"site health, new API answers 500", func(f *fakeCC) { f.SetStatus(epSiteHealthSummaries, 500) }, func(*fakeCC) map[string]any {
			return map[string]any{"queryType": "siteHealth", "metrics": []string{"clientCount"}}
		}, 4, 2},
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
			f.runQuery(t, ds, "count", c.query(f))
			cold := f.total()
			f.runQuery(t, ds, "count", c.query(f))
			warm := f.total() - cold
			t.Logf("COUNT %-34s cold %d, refresh %d", c.name, cold, warm)
			if cold != c.cold || warm != c.warm {
				t.Errorf("upstream requests: cold %d, refresh %d; want %d and %d", cold, warm, c.cold, c.warm)
			}
		})
	}
}
