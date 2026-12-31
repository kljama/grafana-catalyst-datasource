package backend

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Site health queries that siteHealthSummaries answers (ADR-0018). The rows of a filter
// are ADR-0016.

// summaryState is what the queries of one data source share about siteHealthSummaries.
type summaryState struct {
	mu      sync.Mutex
	running map[string]*summaryFetch
	// absent is the last answer that says that the API does not exist. It is used for
	// failureCacheTime.
	absent      error
	absentUntil time.Time
}

// summaryFetch is one running read of all pages for one filter.
type summaryFetch struct {
	started time.Time
	done    chan struct{}
	cancel  context.CancelFunc
	waiting int // callers; the read stops if none is left
	rows    []map[string]any
	err     error
}

func (s *summaryState) absence() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if time.Now().Before(s.absentUntil) {
		return s.absent
	}
	return nil
}

// remember keeps err only if it says that the API does not exist. Any other failure can
// depend on the query or the load, and must not change what other queries get.
func (s *summaryState) remember(err error) {
	var ae *apiError
	if !errors.As(err, &ae) || ae.api != apiHealthSummaries ||
		ae.status != http.StatusNotFound && ae.status != http.StatusMethodNotAllowed && ae.status != http.StatusNotImplemented {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.absent, s.absentUntil = err, time.Now().Add(failureCacheTime)
}

// fetch runs read once for all callers that want the same key at the same time, and returns
// when the read began. The rows are shared: callers must not change them. Unlike shared(),
// it stops if all callers have given up, because it can be 40 requests.
func (s *summaryState) fetch(ctx context.Context, key string, read func(context.Context) ([]map[string]any, error)) ([]map[string]any, time.Time, error) {
	s.mu.Lock()
	f := s.running[key]
	if f == nil {
		readCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), summariesTimeout)
		f = &summaryFetch{started: time.Now(), done: make(chan struct{}), cancel: cancel}
		if s.running == nil {
			s.running = map[string]*summaryFetch{}
		}
		s.running[key] = f
		go func() {
			defer cancel()
			defer s.finish(key, f)
			// The SDK's panic handler does not cover this goroutine.
			defer func() {
				if p := recover(); p != nil {
					f.rows, f.err = nil, errors.New("internal error in the data source plugin")
				}
			}()
			f.rows, f.err = read(readCtx)
		}()
	}
	f.waiting++
	s.mu.Unlock()

	select {
	case <-f.done:
		return f.rows, f.started, f.err
	case <-ctx.Done():
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if f.waiting--; f.waiting == 0 {
		f.cancel()
		s.forget(key, f) // a new caller must not wait for the cancelled read
	}
	return nil, f.started, &apiError{api: apiHealthSummaries, msg: "did not answer in time", cause: ctx.Err(), unsent: true}
}

func (s *summaryState) finish(key string, f *summaryFetch) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.forget(key, f)
	close(f.done)
}

// forget is called with the lock held.
func (s *summaryState) forget(key string, f *summaryFetch) {
	if s.running[key] == f {
		delete(s.running, key)
	}
}

// siteSelection is the site filter of a query.
type siteSelection struct {
	// ids are the selected sites, each with all sites below it.
	ids []string
	// names are not in the site list. They are compared with the rows, so all rows are
	// needed.
	names []string
	// floors are the selected sites that are floors, or can be: the site list does not
	// know them. In lower case.
	floors map[string]bool
	all    bool // no filter
}

// healthSummaries returns the rows of siteHealthSummaries for a query. Every failure is an
// error, also a list that is not complete.
func (i *dsInstance) healthSummaries(ctx context.Context, qm *QueryModel) ([]map[string]any, error) {
	if err := i.summaries.absence(); err != nil {
		return nil, err
	}
	if len(qm.SiteID) > 0 {
		// "*" selects no site, as with the older API.
		qm.SiteID = slices.DeleteFunc(qm.SiteID, func(id string) bool { return id == starValue })
		if len(qm.SiteID) == 0 && len(qm.SiteName) == 0 {
			return nil, nil
		}
	}
	if len(qm.SiteID) > 0 {
		qm.SiteName = nil // labels of the picker
	}
	listErr := i.sites.EnsureSoon(ctx)
	sel, unresolved, err := i.selectSites(ctx, qm, listErr)
	if err != nil {
		return nil, err
	}
	types := slices.Clone([]string(qm.SiteType))
	if len(types) == 0 {
		// Floors were not available before. Adding them would change every sum.
		types = []string{typeArea, typeBuilding}
		if len(sel.floors) > 0 {
			types = append(types, typeFloor)
		}
	}

	filter, notices, err := i.summaryFilter(qm, sel, types, listErr, time.Now())
	if err != nil {
		return nil, err
	}
	// Without an end, the range matters for the issue counts only, and moves on.
	params, key := maps.Clone(filter), readKey{}
	if !filter.Has("endTime") {
		params.Del("startTime")
		key.from, key.to = qm.TimeRange.From, qm.TimeRange.To
	}
	key.params = apiHealthSummaries + "?" + params.Encode()
	list, err := i.reads.get(ctx, qm, apiHealthSummaries, key, func(ctx context.Context) (rowList, error) {
		rows, started, err := i.summaries.fetch(ctx, filter.Encode(), func(ctx context.Context) ([]map[string]any, error) {
			rows, err := i.readSummaries(ctx, filter)
			i.summaries.remember(err)
			return rows, err
		})
		return rowList{rows: rows, started: started}, err
	})
	if err != nil {
		return nil, err
	}
	all := list.rows
	qm.notices = append(qm.notices, notices...)

	var selected map[string]bool
	if len(sel.names) > 0 && len(sel.ids) > 0 {
		selected = i.sites.WithSitesBelow(sel.ids)
	}
	rows := slices.DeleteFunc(slices.Clone(all), func(row map[string]any) bool {
		id := strings.ToLower(getMapStr(row, "siteId"))
		// Without a site type, only the selected floors are shown.
		if len(qm.SiteType) == 0 && strings.EqualFold(getMapStr(row, "siteType"), typeFloor) && !sel.floors[id] {
			return true
		}
		if len(sel.names) > 0 && !selected[id] && !slices.ContainsFunc(sel.names, func(name string) bool { return rowMatchesName(row, name) }) {
			return true
		}
		return !parentMatches(row, qm)
	})
	checked := rows
	if len(rows) == 0 {
		checked = all
	}
	if err := checkSummaryFields(checked, qm.Metrics); err != nil {
		return nil, err
	}
	return rows, checkNames(qm, rows, rows, unresolved, rowMatchesName)
}

// readSummaries reads all pages for a filter. It runs once for all queries that share the
// result.
func (i *dsInstance) readSummaries(ctx context.Context, filter url.Values) ([]map[string]any, error) {
	rows, incomplete, err := i.client.FetchHealthSummaries(ctx, filter)
	switch {
	case err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded):
		return nil, &apiError{api: apiHealthSummaries, cause: err,
			msg: fmt.Sprintf("did not return all sites within %d seconds; select sites or one site type", int(summariesTimeout/time.Second))}
	case err != nil:
		return nil, err
	case len(rows) > maxSummaryRows:
		return nil, tooManySummariesError("more than " + strconv.Itoa(maxSummaryRows))
	case incomplete:
		return nil, &apiError{api: apiHealthSummaries, msg: "did not return the complete list of sites"}
	}
	// A site name can contain "/", so the path alone does not tell the name.
	for _, row := range rows {
		site, err := i.sites.GetSiteByID(ctx, getMapStr(row, "siteId"))
		if err != nil || site.Name == "" {
			continue
		}
		row["siteName"] = site.Name
		if parent, err := i.sites.GetSiteByID(ctx, site.ParentID); err == nil && parent.Name != "" {
			row["parentSiteName"] = parent.Name
		}
	}
	return rows, nil
}

func tooManySummariesError(sites string) error {
	return fmt.Errorf("the query needs %s sites from the %s, the maximum is %d because it returns only %d per request; select sites or one site type, or use only metrics of the older API", sites, apiHealthSummaries, maxSummaryRows, healthSummariesPageSize)
}

// selectSites resolves the selected sites. unresolved are the names that need a look at
// the rows, with the reason. listErr says why there is no site list.
func (i *dsInstance) selectSites(ctx context.Context, qm *QueryModel, listErr error) (sel siteSelection, unresolved map[string]error, err error) {
	unresolved, sel.floors = map[string]error{}, map[string]bool{}
	for _, id := range qm.SiteID {
		// Look before reduceSites: it removes floors below other selected sites.
		if site, err := i.sites.GetSiteByID(ctx, id); err != nil || strings.EqualFold(site.Type, typeFloor) {
			sel.floors[strings.ToLower(id)] = true
		}
	}
	if err := i.reduceSites(ctx, qm); err != nil {
		return sel, nil, err
	}
	sel.ids = slices.Clone([]string(qm.SiteID))
	if len(sel.ids) > 0 {
		return sel, unresolved, nil
	}
	for _, name := range qm.SiteName {
		if listErr != nil {
			unresolved[name] = fmt.Errorf("site '%s' could not be looked up: %w", name, listErr)
			sel.names = append(sel.names, name)
			continue
		}
		_, idErr := i.sites.GetSiteID(ctx, name)
		var ambiguous *ambiguousSiteError
		if errors.As(idErr, &ambiguous) && ambiguous.isPath {
			return sel, nil, idErr
		}
		if idErr != nil {
			unresolved[name] = idErr
		}
		found := i.sites.sitesNamed(name)
		if i.sites.Incomplete() || len(found) == 0 {
			sel.names = append(sel.names, name)
			continue
		}
		onlyFloors := !slices.ContainsFunc(found, func(s Site) bool { return !strings.EqualFold(s.Type, typeFloor) })
		for _, s := range found {
			sel.ids = append(sel.ids, s.ID)
			if onlyFloors {
				sel.floors[strings.ToLower(s.ID)] = true
			}
		}
	}
	sel.all = len(sel.ids) == 0 && len(sel.names) == 0
	return sel, unresolved, nil
}

// summaryFilter builds the parameters of a request. It is an error if the site list says
// that the answer has too many sites: reading the first pages would only use up the
// request budget of the other queries.
func (i *dsInstance) summaryFilter(qm *QueryModel, sel siteSelection, types []string, listErr error, now time.Time) (p url.Values, notices []string, err error) {
	p = url.Values{"siteType": types, "sortBy": {"siteHierarchy"}, "order": {"asc"}}
	var ids []string // only these sites with all below them; none: all sites
	switch {
	case len(sel.names) > 0: // the rows are compared with the names
	case sel.all:
		ids = i.parentIDs(qm, listErr)
	default:
		ids = sel.ids
	}
	patterns, notice := i.sitePatterns(ids, listErr)
	if len(patterns) > 0 {
		p["siteHierarchyId"] = patterns
	} else {
		ids = nil // Global
	}
	if notice != "" && !sel.all {
		notices = append(notices, notice)
	}
	if n := i.sites.countSites(types, ids); n > maxSummaryRows {
		return nil, nil, tooManySummariesError(strconv.Itoa(n))
	}

	// Without an end, the API returns the latest data. For an end that is too recent it
	// returns an error.
	from, to := qm.TimeRange.From, qm.TimeRange.To
	if shouldIncludeSiteHealthTimestamp(to.UnixMilli()) {
		p.Set("endTime", strconv.FormatInt(to.UnixMilli(), 10))
	} else {
		to = now
	}
	// The start matters for the issue counts only. It is rounded, so that panels that load
	// one after the other can share a read.
	const step = 4 * time.Second
	if to.Sub(from) > maxIssueRange {
		from = to.Add(-maxIssueRange + step)
		if len(qm.Metrics) == 0 || slices.ContainsFunc(qm.Metrics, func(m string) bool { return strings.HasSuffix(strings.ToLower(m), "issuecount") }) {
			notices = append(notices, "The issue counts cover only the last 180 days of the time range, the maximum of the API.")
		}
	}
	if from = from.Truncate(step); from.UnixMilli() > 0 {
		p.Set("startTime", strconv.FormatInt(from.UnixMilli(), 10))
	}
	return p, notices, nil
}

// parentIDs returns the sites that the parent filter of the query can mean. The rows are
// checked again, so it is enough if nothing is missing. None: read all sites.
func (i *dsInstance) parentIDs(qm *QueryModel, listErr error) (ids []string) {
	id, name := strings.TrimSpace(qm.ParentSiteID), strings.TrimSpace(qm.ParentSiteName)
	if id != "" {
		if !uuidPattern.MatchString(id) {
			return nil
		}
		ids = append(ids, id)
	}
	if name != "" {
		if listErr != nil || i.sites.Incomplete() {
			return nil
		}
		found := i.sites.sitesNamed(name)
		if len(found) == 0 || len(found) > maxSitesPerQuery {
			return nil
		}
		for _, s := range found {
			ids = append(ids, s.ID)
		}
	}
	return ids
}

// rowMatchesName reports whether the site of a row has this name or is below such a site.
func rowMatchesName(row map[string]any, name string) bool {
	return matchSiteNameOrHierarchy(getMapStr(row, "siteHierarchy"), name) || siteMatchesQuery(row, nil, []string{name})
}

// parentMatches applies the filter for the site directly above. A path in name can start
// at any level.
func parentMatches(row map[string]any, qm *QueryModel) bool {
	id, name := strings.TrimSpace(qm.ParentSiteID), strings.TrimSpace(qm.ParentSiteName)
	if id == "" && name == "" {
		return true
	}
	if id != "" && strings.EqualFold(strings.TrimSpace(getMapStr(row, "parentSiteId")), id) {
		return true
	}
	if path := getMapStr(row, "siteHierarchy"); name != "" && path != "" {
		parent, below := strings.CutSuffix(path, "/"+getMapStr(row, "siteName"))
		return below && pathEndsWith(parent, name)
	}
	return name != "" && matchSiteNameOrHierarchy(getMapStr(row, "parentSiteName"), name)
}

// pathEndsWith reports whether the last levels of path are name.
func pathEndsWith(path, name string) bool {
	return strings.HasSuffix(strings.ToLower("/"+path), strings.ToLower("/"+name))
}
