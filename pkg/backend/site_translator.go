package backend

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/backend/log"
	"golang.org/x/sync/singleflight"
)

// SiteTranslator provides a thread-safe, caching mechanism for resolving
// site IDs to site names and vice-versa. It fetches all sites from the API
// and builds an in-memory lookup table to avoid repeated API calls.
//
// Requests run outside the lock and are shared by all waiting callers. A failed
// refresh keeps the old list and is not repeated for failureCacheTime.
type SiteTranslator struct {
	client  *Client
	refresh singleflight.Group
	// cacheTTL defines how long the cache is considered valid.
	cacheTTL time.Duration

	mu           sync.RWMutex
	idToSite     map[string]Site // key: ID in lower case
	allSites     []Site
	incomplete   bool      // the list was cut by a limit
	lastRefresh  time.Time // zero: never loaded
	refreshStart time.Time // zero: no refresh is running
	failure      error
	failedUntil  time.Time
}

// NewSiteTranslator creates a new translator instance.
func NewSiteTranslator(client *Client) *SiteTranslator {
	return &SiteTranslator{client: client, cacheTTL: 5 * time.Minute}
}

// EnsureCache ensures that the site cache is populated and not stale.
// If the cache is empty or has expired, it triggers a refresh. An old list is
// used if the refresh fails or takes longer than staleListWait. The refresh then
// goes on in the background, and callers that come later do not wait for it.
func (st *SiteTranslator) EnsureCache(ctx context.Context) error {
	if done, err := st.cached(); done {
		return err
	}
	if wait, usable := st.staleWait(); usable {
		if wait <= 0 {
			return nil
		}
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, wait)
		defer cancel()
	}
	err := shared(ctx, apiSites, &st.refresh, "sites", siteListTimeout, st.load)
	if err != nil && st.loaded() {
		return nil
	}
	return err
}

// EnsureSoon is EnsureCache for queries that can do without the list. They wait at most
// siteLookupTimeout, counted from the start of a running refresh: only the first queries
// wait for a list that hangs.
func (st *SiteTranslator) EnsureSoon(ctx context.Context) error {
	st.mu.RLock()
	start := st.refreshStart
	st.mu.RUnlock()
	wait := siteLookupTimeout
	if !start.IsZero() {
		wait -= time.Since(start)
	}
	if wait <= 0 && !st.loaded() {
		return &apiError{api: apiSites, msg: "did not answer in time", unsent: true}
	}
	ctx, cancel := context.WithTimeout(ctx, max(wait, staleListWait))
	defer cancel()
	return st.EnsureCache(ctx)
}

// cached reports whether no request is needed: the list is fresh, or the last
// request failed a short time ago.
func (st *SiteTranslator) cached() (bool, error) {
	st.mu.RLock()
	defer st.mu.RUnlock()
	loaded := !st.lastRefresh.IsZero()
	switch {
	case loaded && time.Since(st.lastRefresh) <= st.cacheTTL:
		return true, nil
	case time.Now().Before(st.failedUntil):
		if loaded {
			return true, nil
		}
		return true, st.failure
	}
	return false, nil
}

// staleWait returns how long a caller waits for the running or next refresh if there
// is an old list. usable is false without a list.
func (st *SiteTranslator) staleWait() (wait time.Duration, usable bool) {
	st.mu.RLock()
	defer st.mu.RUnlock()
	if st.lastRefresh.IsZero() {
		return 0, false
	}
	if st.refreshStart.IsZero() {
		return staleListWait, true
	}
	return staleListWait - time.Since(st.refreshStart), true
}

func (st *SiteTranslator) setRefreshStart(t time.Time) {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.refreshStart = t
}

func (st *SiteTranslator) loaded() bool {
	st.mu.RLock()
	defer st.mu.RUnlock()
	return !st.lastRefresh.IsZero()
}

// load fetches all sites from the Catalyst Center API and rebuilds the cache.
func (st *SiteTranslator) load(ctx context.Context) error {
	// Another refresh may have finished since the caller looked.
	if done, err := st.cached(); done {
		return err
	}
	st.setRefreshStart(time.Now())
	defer st.setRefreshStart(time.Time{})
	sites, incomplete, err := st.client.fetchSites(ctx)
	if err != nil {
		// Remember only answers of the site list API. The token source remembers
		// failed logins by itself, and other failures sent nothing.
		var ae *apiError
		if errors.As(err, &ae) && ae.api == apiSites && !ae.unsent {
			st.mu.Lock()
			defer st.mu.Unlock()
			st.failure, st.failedUntil = err, time.Now().Add(failureCacheTime)
		}
		return err
	}

	idToSite := make(map[string]Site, len(sites))
	for _, site := range sites {
		if site.ID != "" {
			idToSite[strings.ToLower(site.ID)] = site
		}
	}

	st.mu.Lock()
	defer st.mu.Unlock()
	st.idToSite, st.allSites, st.incomplete = idToSite, sites, incomplete
	st.lastRefresh = time.Now()
	st.failure, st.failedUntil = nil, time.Time{}
	log.DefaultLogger.Debug("Site list loaded", "sites", len(sites), "incomplete", incomplete)
	return nil
}

// Incomplete reports whether the cached list was cut by a limit.
func (st *SiteTranslator) Incomplete() bool {
	st.mu.RLock()
	defer st.mu.RUnlock()
	return st.incomplete
}

// GetSiteByID retrieves a full Site object by its ID.
func (st *SiteTranslator) GetSiteByID(ctx context.Context, id string) (Site, error) {
	st.mu.RLock()
	defer st.mu.RUnlock()
	if site, ok := st.idToSite[strings.ToLower(id)]; ok {
		return site, nil
	}
	return Site{}, fmt.Errorf("site with ID '%s' not found in cache", id)
}

// GetSiteName resolves a site ID to its name using the cache.
func (st *SiteTranslator) GetSiteName(ctx context.Context, id string) (string, error) {
	site, err := st.GetSiteByID(ctx, id)
	if err != nil {
		return "", err
	}
	return site.Name, nil
}

// ambiguousSiteError: several sites have the name, or may have it because the site
// list is not complete (sites is 1 then). The text does not list them, because their
// paths are text of Catalyst Center (ADR-0008).
type ambiguousSiteError struct {
	name   string
	sites  int
	isPath bool // name is the full path of all these sites
}

func (e *ambiguousSiteError) Error() string {
	const advice = "use the full path, for example Global/Area/Building, or the site ID"
	switch {
	case e.isPath:
		return fmt.Sprintf("site '%s' is ambiguous: %d sites have this path; use the site ID", e.name, e.sites)
	case e.sites == 1:
		return fmt.Sprintf("site '%s' may be ambiguous: the site list is not complete, so other sites can have this name; %s", e.name, advice)
	}
	return fmt.Sprintf("site '%s' is ambiguous: %d sites have this name; %s", e.name, e.sites, advice)
}

// GetSiteID resolves the name of a site or its full path (nameHierarchy) to the ID.
// The case does not matter. A name that several sites have is an error (ADR-0013).
// If the list is not complete, only the full path is sure to mean one site.
//
// Names are rare in queries, so a search is enough: an index would need the memory
// of all paths a second time.
func (st *SiteTranslator) GetSiteID(ctx context.Context, name string) (string, error) {
	if err := st.EnsureCache(ctx); err != nil {
		return "", fmt.Errorf("site '%s' could not be looked up: %w", name, err)
	}
	st.mu.RLock()
	defer st.mu.RUnlock()
	byPath, byName := st.search(name)
	switch {
	case len(byPath) == 1:
		return byPath[0].ID, nil
	case len(byPath) > 1:
		return "", &ambiguousSiteError{name: name, sites: len(byPath), isPath: true}
	case len(byName) == 1 && !st.incomplete:
		return byName[0].ID, nil
	case len(byName) > 0:
		return "", &ambiguousSiteError{name: name, sites: len(byName)}
	case st.incomplete:
		return "", fmt.Errorf("site '%s' not found; the site list is not complete", name)
	}
	return "", fmt.Errorf("site '%s' not found", name)
}

// search returns the sites with this full path and those with this plain name. The caller
// holds the lock.
func (st *SiteTranslator) search(name string) (byPath, byName []Site) {
	for i := range st.allSites {
		s := &st.allSites[i]
		switch {
		case s.ID == "" || name == "":
		// Global can have no nameHierarchy: its name is its path.
		case strings.EqualFold(s.NameHierarchy, name),
			s.NameHierarchy == "" && isGlobal(*s) && strings.EqualFold(s.Name, name):
			byPath = append(byPath, *s)
		case strings.EqualFold(s.Name, name):
			byName = append(byName, *s)
		}
	}
	return byPath, byName
}

// sitesNamed returns the sites with this full path or, if there is none, this name.
func (st *SiteTranslator) sitesNamed(name string) []Site {
	st.mu.RLock()
	defer st.mu.RUnlock()
	byPath, byName := st.search(name)
	if len(byPath) > 0 {
		return byPath
	}
	return byName
}

// sitesWithPath returns the sites whose path is path or ends with these levels.
func (st *SiteTranslator) sitesWithPath(path string) (out []Site) {
	st.mu.RLock()
	defer st.mu.RUnlock()
	for _, s := range st.allSites {
		if s.ID != "" && pathEndsWith(s.NameHierarchy, path) {
			out = append(out, s)
		}
	}
	return out
}

// countSites counts the known sites of these types (area, building, floor) that are in
// ids or below one of them. Without ids it counts all.
func (st *SiteTranslator) countSites(types, ids []string) (n int) {
	st.mu.RLock()
	defer st.mu.RUnlock()
	set := idSet(ids)
	for id, s := range st.idToSite {
		if slices.Contains(types, strings.ToLower(s.Type)) && (len(ids) == 0 || set[id] || st.below(s, set)) {
			n++
		}
	}
	return n
}

func isGlobal(s Site) bool { return strings.EqualFold(s.Type, "global") }

// maxSiteDepth ends the way up from a site if the parents form a circle.
const maxSiteDepth = 50

// below reports whether a site above s is in ids (in lower case). The caller holds the
// lock.
func (st *SiteTranslator) below(s Site, ids map[string]bool) bool {
	for range maxSiteDepth {
		if s.ParentID == "" {
			return false
		}
		parent := strings.ToLower(s.ParentID)
		if ids[parent] {
			return true
		}
		s = st.idToSite[parent]
	}
	return false
}

func idSet(ids []string) map[string]bool {
	set := make(map[string]bool, len(ids))
	for _, id := range ids {
		set[strings.ToLower(id)] = true
	}
	return set
}

// WithoutSitesBelow removes the sites that are below another one of ids: a filter for
// that one includes them (ADR-0011). Global includes all.
func (st *SiteTranslator) WithoutSitesBelow(ids []string) []string {
	st.mu.RLock()
	defer st.mu.RUnlock()
	set := idSet(ids)
	var out []string
	for _, id := range ids {
		site, known := st.idToSite[strings.ToLower(id)]
		if known && isGlobal(site) {
			return []string{id}
		}
		if !known || !st.below(site, set) {
			out = append(out, id)
		}
	}
	return out
}

// WithSitesBelow returns ids (in lower case) and all known sites below them.
func (st *SiteTranslator) WithSitesBelow(ids []string) map[string]bool {
	st.mu.RLock()
	defer st.mu.RUnlock()
	selected := idSet(ids)
	all := maps.Clone(selected)
	for id, site := range st.idToSite {
		if st.below(site, selected) {
			all[id] = true
		}
	}
	return all
}

// GetAllSites returns a copy of all sites from the cache.
func (st *SiteTranslator) GetAllSites(ctx context.Context) ([]Site, error) {
	if err := st.EnsureCache(ctx); err != nil {
		return nil, err
	}
	st.mu.RLock()
	defer st.mu.RUnlock()
	// Return a copy to prevent modification of the internal slice
	sitesCopy := make([]Site, len(st.allSites))
	copy(sitesCopy, st.allSites)
	return sitesCopy, nil
}
