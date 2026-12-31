package backend

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	log "github.com/grafana/grafana-plugin-sdk-go/backend/log"
	"github.com/grafana/grafana-plugin-sdk-go/data"
)

// Site health queries. siteHealthSummaries answers a query if it has all its metrics.
// The older site-health API answers the others, and all queries while the new API fails
// (ADR-0015). Both give the same rows for a site filter (ADR-0016).

const (
	typeArea     = "area"
	typeBuilding = "building"
	typeFloor    = "floor"
)

// siteSelection is the site filter of a site health query.
type siteSelection struct {
	// ids are the selected sites, each with all sites below it.
	ids []string
	// patterns are the siteHierarchyId values for ids.
	patterns []string
	// names are not in the site list. They are compared with the rows, so all rows
	// are needed.
	names []string
	// floors are the selected sites that are floors, or can be: the site list does not
	// know them. In lower case.
	floors map[string]bool
	all    bool // no filter
}

// querySiteHealth handles the query type 'siteHealth'.
func (i *dsInstance) querySiteHealth(ctx context.Context, qm *QueryModel, refID string) (*data.Frame, error) {
	if len(qm.SiteID) > 0 {
		qm.SiteName = nil // labels of the picker
	}
	sel, unresolved, err := i.selectSites(ctx, qm)
	if err != nil {
		return nil, err
	}
	types := qm.SiteType
	if len(types) == 0 {
		// Floors were not available before. Adding them would change every sum.
		types = StringList{typeArea, typeBuilding}
		if len(sel.floors) > 0 {
			types = append(types, typeFloor)
		}
	}

	var rows []map[string]any
	api := apiHealthSummaries
	if slices.Contains(types, typeFloor) && (len(qm.SiteType) > 0 || sel.knownFloors(i.sites)) || !needsOlderAPI(qm) {
		rows, err = i.healthSummaries(ctx, qm, sel, types)
		if canUseOlderAPI(err) {
			var failed error = err
			if slices.Equal(types, []string{typeFloor}) {
				return nil, failed
			}
			api = apiSiteHealth
			qm.notices = append(qm.notices, failed.Error()+". The older site health API is used instead.")
			if slices.Contains(qm.SiteType, typeFloor) {
				qm.notices = append(qm.notices, "Floors are missing: the older API does not have them.")
			}
			if rows, err = i.olderSiteHealth(ctx, qm, sel, types); err != nil {
				return nil, fmt.Errorf("%w; %w", failed, err)
			}
		}
	} else {
		api = apiSiteHealth
		rows, err = i.olderSiteHealth(ctx, qm, sel, types)
	}
	if err != nil {
		return nil, err
	}
	if err := checkNames(qm, rows, unresolved); err != nil {
		return nil, err
	}
	return healthFrame(rows, refID, qm, api)
}

// needsOlderAPI reports whether only the older API can answer the query as before: it
// names a metric that the new one does not have, no metric at all (which means all of the
// older API), or a total row.
func needsOlderAPI(qm *QueryModel) bool {
	return len(qm.Metrics) == 0 ||
		slices.ContainsFunc(qm.Metrics, func(m string) bool { return !isSummaryMetric(m) }) ||
		slices.ContainsFunc(qm.SiteName, isTotalName)
}

// canUseOlderAPI reports whether the new API answered, but not with data. Without an
// answer, or after a 429, a second request would only add load.
func canUseOlderAPI(err error) bool {
	var ae *apiError
	return errors.As(err, &ae) && ae.api == apiHealthSummaries && (ae.notAPI || ae.status >= 300 && ae.status != http.StatusTooManyRequests)
}

// ---- site filter ----

// selectSites resolves the selected sites. unresolved are the names that need a look at
// the rows, with the reason: a name that no row has is an error if the site list does not
// have it either.
func (i *dsInstance) selectSites(ctx context.Context, qm *QueryModel) (sel siteSelection, unresolved map[string]error, err error) {
	unresolved = map[string]error{}
	ids := slices.Clone([]string(qm.SiteID))
	floorNames := []string{}
	if len(ids) == 0 && len(qm.SiteName) > 0 {
		listErr := i.sites.EnsureCache(ctx)
		for _, name := range qm.SiteName {
			_, idErr := i.sites.GetSiteID(ctx, name)
			var ambiguous *ambiguousSiteError
			if errors.As(idErr, &ambiguous) && ambiguous.isPath {
				return sel, nil, idErr
			}
			if idErr != nil {
				unresolved[name] = idErr
			}
			found := i.sites.sitesNamed(name)
			if listErr != nil || i.sites.Incomplete() || len(found) == 0 {
				sel.names = append(sel.names, name)
				continue
			}
			onlyFloors := !slices.ContainsFunc(found, func(s Site) bool { return !strings.EqualFold(s.Type, typeFloor) })
			for _, s := range found {
				ids = append(ids, s.ID)
				if onlyFloors {
					floorNames = append(floorNames, s.ID)
				}
			}
		}
	}
	if len(ids) == 0 && len(sel.names) == 0 {
		sel.all = true
		return sel, unresolved, nil
	}

	var notice string
	sel.ids = ids
	sel.patterns, notice = i.issueSiteFilter(ctx, ids)
	if notice != "" {
		qm.notices = append(qm.notices, notice)
	}
	if len(ids) > 0 && len(sel.patterns) == 0 { // Global or "*"
		return siteSelection{all: true}, unresolved, nil
	}
	sel.floors = idSet(floorNames)
	for _, id := range qm.SiteID {
		if site, err := i.sites.GetSiteByID(ctx, id); err != nil || strings.EqualFold(site.Type, typeFloor) {
			sel.floors[strings.ToLower(id)] = true
		}
	}
	return sel, unresolved, nil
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

// knownFloors reports whether the site list says that a selected site is a floor.
func (s siteSelection) knownFloors(sites *SiteTranslator) bool {
	for id := range s.floors {
		if site, err := sites.GetSiteByID(context.Background(), id); err == nil && strings.EqualFold(site.Type, typeFloor) {
			return true
		}
	}
	return false
}

// checkNames handles names that several sites or no site of the site list has. The rows
// carry names themselves, so such a name is an error only if no row has it and the site
// list does not have it either. A site without a row is "no data".
func checkNames(qm *QueryModel, rows []map[string]any, unresolved map[string]error) error {
	for _, name := range qm.SiteName {
		err, missing := unresolved[name]
		if !missing {
			continue
		}
		var ambiguous *ambiguousSiteError
		if !errors.As(err, &ambiguous) && !slices.ContainsFunc(rows, func(row map[string]any) bool { return rowMatchesName(row, name) }) {
			return err
		}
		// Count the rows, not the site list: other filters can hide some of these sites.
		n := 0
		for _, row := range rows {
			if rowHasSiteName(row, name) {
				n++
			}
		}
		if n > 1 {
			qm.notices = append(qm.notices, fmt.Sprintf("%d sites are named '%s' in this result. Use the site ID to select one of them.", n, name))
		}
	}
	return nil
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
		parent := "/" + path[:max(0, strings.LastIndex(path, "/"))]
		return strings.HasSuffix(strings.ToLower(parent), strings.ToLower("/"+name))
	}
	return name != "" && matchSiteNameOrHierarchy(getMapStr(row, "parentSiteName"), name)
}

// ---- siteHealthSummaries ----

// failureMemory remembers for a short time that an API does not work.
type failureMemory struct {
	mu    sync.Mutex
	err   error
	until time.Time
}

func (f *failureMemory) get() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if time.Now().Before(f.until) {
		return f.err
	}
	return nil
}

func (f *failureMemory) set(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.err, f.until = err, time.Now().Add(failureCacheTime)
}

// healthSummaries reads the rows of the new API.
func (i *dsInstance) healthSummaries(ctx context.Context, qm *QueryModel, sel siteSelection, types []string) ([]map[string]any, error) {
	if err := i.summaries.get(); err != nil {
		return nil, err
	}
	filter, notice := i.summaryFilter(ctx, qm, sel, types, time.Now())
	rows, incomplete, err := i.client.FetchHealthSummaries(ctx, filter)
	if err != nil {
		// A 400 can depend on the query. The token source remembers a 401.
		var ae *apiError
		if errors.As(err, &ae) && canUseOlderAPI(err) && ae.status != http.StatusBadRequest && ae.status != http.StatusUnauthorized {
			i.summaries.set(err)
		}
		return nil, err
	}
	if notice != "" {
		qm.notices = append(qm.notices, notice)
	}
	if incomplete {
		qm.notices = append(qm.notices, "The list of sites is not complete.")
	}
	var selected map[string]bool
	if len(sel.names) > 0 && len(sel.ids) > 0 {
		selected = i.sites.WithSitesBelow(sel.ids)
	}
	return slices.DeleteFunc(rows, func(row map[string]any) bool {
		id := strings.ToLower(getMapStr(row, "siteId"))
		// Without a site type, only the selected floors are shown.
		if len(qm.SiteType) == 0 && strings.EqualFold(getMapStr(row, "siteType"), typeFloor) && !sel.floors[id] {
			return true
		}
		if len(sel.names) > 0 && !selected[id] && !slices.ContainsFunc(sel.names, func(name string) bool { return rowMatchesName(row, name) }) {
			return true
		}
		return !parentMatches(row, qm)
	}), nil
}

// summaryFilter builds the parameters of a siteHealthSummaries request.
func (i *dsInstance) summaryFilter(ctx context.Context, qm *QueryModel, sel siteSelection, types []string, now time.Time) (p url.Values, notice string) {
	p = url.Values{"siteType": slices.Clone(types), "sortBy": {"siteHierarchy"}, "order": {"asc"}}
	switch {
	case len(sel.names) > 0: // the rows are compared with the names
	case !sel.all:
		p["siteHierarchyId"] = sel.patterns
	default:
		if patterns := i.parentPatterns(ctx, qm); len(patterns) > 0 {
			p["siteHierarchyId"] = patterns
		}
	}

	// Without an end, the API returns the latest data. For an end that is too recent it
	// returns an error.
	from, to := qm.TimeRange.From, qm.TimeRange.To
	if shouldIncludeSiteHealthTimestamp(to.UnixMilli()) {
		p.Set("endTime", strconv.FormatInt(to.UnixMilli(), 10))
	} else {
		to = now
	}
	// The start matters for the issue counts only.
	if to.Sub(from) > maxIssueRange {
		from = to.Add(-maxIssueRange)
		if len(qm.Metrics) == 0 || slices.ContainsFunc(qm.Metrics, func(m string) bool { return strings.HasSuffix(strings.ToLower(m), "issuecount") }) {
			notice = "The issue counts cover only the last 180 days of the time range, the maximum of the API."
		}
	}
	if from.UnixMilli() > 0 {
		p.Set("startTime", strconv.FormatInt(from.UnixMilli(), 10))
	}
	return p, notice
}

// parentPatterns restricts a request to the sites below the parent of the query. The rows
// are checked again, so it is enough if nothing is missing.
func (i *dsInstance) parentPatterns(ctx context.Context, qm *QueryModel) []string {
	id, name := strings.TrimSpace(qm.ParentSiteID), strings.TrimSpace(qm.ParentSiteName)
	var ids []string
	if id != "" {
		if !uuidPattern.MatchString(id) {
			return nil
		}
		ids = append(ids, id)
	}
	if name != "" {
		if err := i.sites.EnsureCache(ctx); err != nil || i.sites.Incomplete() {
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
	if len(ids) == 0 {
		return nil
	}
	patterns, _ := i.issueSiteFilter(ctx, ids)
	return patterns
}

// ---- site-health ----

// isTotalName reports whether name is that of a row that adds up all sites of a type.
func isTotalName(name string) bool {
	name = strings.TrimSpace(name)
	return strings.EqualFold(name, "All Sites") || strings.EqualFold(name, "All Buildings")
}

// isTotalRow: the ID of a total is empty or repeats the name. A real site has a UUID.
func isTotalRow(row map[string]any) bool {
	name, id := getMapStr(row, "siteName"), strings.TrimSpace(getMapStr(row, "siteId"))
	return isTotalName(name) && (id == "" || id == strings.TrimSpace(name))
}

// olderSiteHealth reads the rows of the older API. It has areas and buildings only, one
// type per request, and no filter for sites.
func (i *dsInstance) olderSiteHealth(ctx context.Context, qm *QueryModel, sel siteSelection, types []string) ([]map[string]any, error) {
	var all []map[string]any
	var firstErr error
	requests, failed, used := 0, 0, 0
	seen := make(map[string]struct{})
	for _, siteType := range types {
		if siteType == typeFloor {
			continue
		}
		requests++
		q := *qm
		siteType = strings.ToUpper(siteType)
		q.SiteType = StringList{siteType}
		sites, incomplete, err := i.client.FetchAllSiteHealth(ctx, q, &used)
		if err != nil {
			failed++
			if firstErr == nil {
				firstErr = err
			}
			qm.notices = append(qm.notices, "Sites of type "+siteType+" are missing: "+err.Error())
			continue
		}
		if incomplete {
			qm.notices = append(qm.notices, "The list of sites of type "+siteType+" is not complete.")
		}
		for _, item := range sites {
			if id := strings.ToLower(strings.TrimSpace(getMapStr(item, "siteId"))); id != "" {
				if _, exists := seen[id]; exists {
					continue
				}
				seen[id] = struct{}{}
			}
			all = append(all, item)
		}
	}
	if requests > 0 && failed == requests {
		return nil, firstErr
	}

	var selected map[string]bool
	if len(sel.ids) > 0 {
		selected = i.sites.WithSitesBelow(sel.ids)
		if !i.sites.loaded() {
			qm.notices = append(qm.notices, "The site list is unavailable, so only the sites directly below a selected site are included.")
		}
	}
	totals := 0
	rows := slices.DeleteFunc(all, func(row map[string]any) bool {
		// A total counts everything a second time. It is shown only if the query names it.
		if isTotalRow(row) {
			totals++
			return !slices.ContainsFunc(qm.SiteName, func(name string) bool {
				return strings.EqualFold(strings.TrimSpace(name), strings.TrimSpace(getMapStr(row, "siteName")))
			})
		}
		if !sel.all {
			id, parent := strings.ToLower(strings.TrimSpace(getMapStr(row, "siteId"))), strings.ToLower(strings.TrimSpace(getMapStr(row, "parentSiteId")))
			if !selected[id] && !selected[parent] && !siteMatchesQuery(row, nil, sel.names) {
				return true
			}
		}
		return !parentMatches(row, qm)
	})
	if totals > 0 && totals == len(all) && len(rows) == 0 {
		qm.notices = append(qm.notices, "Catalyst Center has only totals for all sites. Its devices are probably not assigned to a site.")
	}
	if slices.ContainsFunc(qm.Metrics, func(m string) bool { return strings.EqualFold(m, "siteHierarchy") }) {
		i.addPaths(ctx, rows)
	}
	return rows, nil
}

// addPaths adds the full path from the site list to rows of the older API.
func (i *dsInstance) addPaths(ctx context.Context, rows []map[string]any) {
	if err := i.sites.EnsureCache(ctx); err != nil {
		log.DefaultLogger.Debug("Site list is unavailable, no paths for site health", "err", err)
		return
	}
	for _, row := range rows {
		if site, err := i.sites.GetSiteByID(ctx, strings.TrimSpace(getMapStr(row, "siteId"))); err == nil && site.NameHierarchy != "" {
			row["siteHierarchy"] = site.NameHierarchy
		}
	}
}

// ---- frame ----

// healthFrame builds the result. Columns have the names of the query. A metric that the
// API does not have stays empty, with a notice: no other value takes its place.
func healthFrame(rows []map[string]any, refID string, qm *QueryModel, api string) (*data.Frame, error) {
	fieldOf, metrics := toHealthField, []string(qm.Metrics)
	if api == apiHealthSummaries {
		fieldOf = toSummaryField
		if len(metrics) == 0 {
			metrics = allSummaryColumns
		}
	}
	keyOf := func(metric string) string {
		// The older API: the rows can have the name itself, so try that first.
		if field := fieldOf[strings.ToLower(metric)]; field != "" && (api == apiHealthSummaries || !slices.ContainsFunc(rows, func(row map[string]any) bool {
			_, ok := getMetricValue(row, metric)
			return ok
		})) {
			return field
		}
		return metric
	}
	frame, err := siteHealthFrame(rows, refID, metrics, keyOf)
	if err != nil {
		return nil, err
	}
	var missing []string
	for _, m := range qm.Metrics {
		if fieldOf[strings.ToLower(m)] == "" && len(rows) > 0 && isEmptyColumn(frame, m) {
			missing = append(missing, m)
		}
	}
	if n := len(missing); n > 0 {
		text := strings.Join(missing[:min(n, 5)], ", ")
		if n > 5 {
			text += fmt.Sprintf(" and %d more", n-5)
		}
		qm.notices = append(qm.notices, "The "+api+" has no metric "+text+". The column is empty.")
	}
	return frame, nil
}

func isEmptyColumn(frame *data.Frame, name string) bool {
	field, _ := frame.FieldByName(name)
	if field == nil {
		return false
	}
	for i := range field.Len() {
		if !field.NilAt(i) {
			return false
		}
	}
	return true
}
