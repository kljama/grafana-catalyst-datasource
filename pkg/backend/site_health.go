package backend

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/data"
)

// Site health queries. The older site-health API answers every query that it can answer,
// exactly as in 1.5.0. siteHealthSummaries answers a query only if it asks for something
// that the older API does not have. A query never changes the API because of a failure
// (ADR-0018).

const (
	typeArea     = "area"
	typeBuilding = "building"
	typeFloor    = "floor"
)

// querySiteHealth handles the query type 'siteHealth'.
func (i *dsInstance) querySiteHealth(ctx context.Context, qm *QueryModel, refID string) (*data.Frame, error) {
	summaries, err := needsSummaries(qm)
	if err != nil {
		return nil, err
	}
	api, path, read := apiSiteHealth, siteHealthPath, i.olderSiteHealth
	if summaries {
		api, path, read = apiHealthSummaries, healthSummariesPath, i.healthSummaries
	}
	star := slices.Contains(qm.SiteID, starValue)
	rows, err := read(ctx, qm)
	if err != nil {
		return nil, err
	}
	if star && len(rows) == 0 {
		qm.notices = append(qm.notices, "The site * selects no site in a site health query. Remove it to see all sites.")
	}
	frame, err := healthFrame(rows, refID, qm, api)
	if err != nil {
		return nil, err
	}
	if frame.Meta == nil {
		frame.Meta = &data.FrameMeta{}
	}
	frame.Meta.ExecutedQueryString = "Catalyst Center " + api + ", " + path // in the query inspector
	return frame, nil
}

// needsSummaries reports whether the query needs siteHealthSummaries: for a metric that
// the older API does not have, or for floors, of which it has none. If no API has all
// that the query asks for, the query is an error: an empty column would silence an alert
// rule.
func needsSummaries(qm *QueryModel) (bool, error) {
	var reason, older string
	if slices.Contains(qm.SiteType, typeFloor) {
		reason = "the site type floor"
	}
	for _, m := range qm.Metrics {
		switch inNew, inOld := isSummaryMetric(m), isSiteHealthMetric(m); {
		case inNew && !inOld && reason == "":
			reason = "the metric " + m
		case inOld && !inNew && older == "":
			older = "the metric " + m
		}
	}
	if reason == "" {
		return false, nil
	}
	if len(qm.SiteID) == 0 && slices.ContainsFunc(qm.SiteName, isTotalName) {
		older = "the site " + qm.SiteName[slices.IndexFunc(qm.SiteName, isTotalName)]
	}
	if older != "" {
		return false, fmt.Errorf("no API of Catalyst Center has both %s (%s) and %s (%s); use two queries and join them by siteId", reason, apiHealthSummaries, older, apiSiteHealth)
	}
	return true, nil
}

// isTotalName reports whether name is that of a row that adds up all sites of a type.
// Only the older API has such rows.
func isTotalName(name string) bool {
	name = strings.TrimSpace(name)
	return strings.EqualFold(name, "All Sites") || strings.EqualFold(name, "All Buildings")
}

// ---- site-health ----

// olderSiteHealth reads the rows of the older API. It has areas and buildings, one type
// per request, and no filter for sites. The requests, rows and values are those of 1.5.0:
// site_health_saved_test.go compares them.
func (i *dsInstance) olderSiteHealth(ctx context.Context, qm *QueryModel) ([]map[string]any, error) {
	unresolved := map[string]error{}
	if len(qm.SiteID) == 0 {
		for _, name := range qm.SiteName {
			id, err := i.sites.GetSiteID(ctx, name)
			if err != nil {
				unresolved[name] = err
				continue
			}
			qm.SiteID = append(qm.SiteID, id)
		}
	}

	types := qm.SiteType
	if len(types) == 0 {
		types = StringList{typeArea, typeBuilding}
	}
	q := *qm // for the read, which can go on after this query
	if !shouldIncludeSiteHealthTimestamp(q.TimeRange.To.UnixMilli()) {
		q.TimeRange.To = time.Time{} // the latest data for all pages, also if the read takes long
	}
	key := readKey{params: apiSiteHealth + " " + strings.Join(types, ",") + "?" + buildSiteHealthParamsFromQuery(q, q.TimeRange.To.UnixMilli(), siteHealthPageSize, 1).Encode()}
	list, err := i.reads.get(ctx, qm, apiSiteHealth, key, func(ctx context.Context) (rowList, error) {
		return i.readOlderSiteHealth(ctx, q, types)
	})
	if err != nil {
		return nil, err
	}
	all := list.rows
	qm.notices = append(qm.notices, list.notices...)

	shown := filterSiteHealthData(all, *qm)
	if len(shown) == 0 && len(all) > 0 && strings.Contains(qm.ParentSiteName, "/") {
		var err error
		if shown, err = i.filterByParentPath(ctx, all, qm); err != nil {
			return nil, err
		}
	}
	matches := func(row map[string]any, name string) bool { return siteMatchesQuery(row, nil, []string{name}) }
	if err := checkNames(qm, all, shown, unresolved, matches); err != nil {
		return nil, err
	}
	if len(shown) == 0 && len(all) > 0 && len(qm.SiteID) > 0 && !slices.Contains(qm.SiteID, starValue) {
		qm.notices = append(qm.notices, "With these metrics, a selected site shows itself and the sites directly below it, areas and buildings only. A metric of the site health summaries API, for example issueCount, shows all sites below it.")
	}
	if slices.ContainsFunc(qm.Metrics, func(m string) bool { return strings.EqualFold(m, "siteHierarchy") }) {
		return i.withPaths(ctx, shown)
	}
	return shown, nil
}

// readOlderSiteHealth reads the lists of all types. A list that fails is missing with a
// notice, but a 429 is an error: it can hit any query, and half of the sites would look
// like a result to an alert rule.
func (i *dsInstance) readOlderSiteHealth(ctx context.Context, q QueryModel, types []string) (list rowList, err error) {
	var firstErr error
	failed, used := 0, 0
	seen := make(map[string]struct{})
	for _, siteType := range types {
		siteType = strings.ToUpper(siteType)
		q.SiteType = StringList{siteType}
		sites, incomplete, err := i.client.FetchAllSiteHealth(ctx, q, &used)
		if isRefused(err) {
			return rowList{}, err
		}
		if err != nil {
			failed++
			if firstErr == nil {
				firstErr = err
			}
			list.notices = append(list.notices, "Sites of type "+siteType+" are missing: "+err.Error())
			continue
		}
		if incomplete {
			list.notices = append(list.notices, "The list of sites of type "+siteType+" is not complete.")
		}
		for _, item := range sites {
			if id := strings.ToLower(strings.TrimSpace(getMapStr(item, "siteId"))); id != "" {
				if _, exists := seen[id]; exists {
					continue
				}
				seen[id] = struct{}{}
			}
			list.rows = append(list.rows, item)
		}
	}
	if failed == len(types) {
		return rowList{}, firstErr
	}
	return list, nil
}

// isRefused reports whether Catalyst Center answered with 429.
func isRefused(err error) bool {
	var ae *apiError
	return errors.As(err, &ae) && ae.status == http.StatusTooManyRequests
}

// filterByParentPath filters by a parent site that is given as a path. The rows have the
// name of the parent only, so the site list is needed. 1.5.0 found nothing.
func (i *dsInstance) filterByParentPath(ctx context.Context, all []map[string]any, qm *QueryModel) ([]map[string]any, error) {
	if err := i.sites.EnsureCache(ctx); err != nil {
		return nil, fmt.Errorf("the parent site could not be looked up: %w", err)
	}
	var out []map[string]any
	q := *qm
	q.ParentSiteName = ""
	for _, parent := range i.sites.sitesWithPath(strings.TrimSpace(qm.ParentSiteName)) {
		q.ParentSiteID = parent.ID
		out = append(out, filterSiteHealthData(all, q)...)
	}
	return out, nil
}

// withPaths adds the full path from the site list to rows of the older API. A total has
// none. Without the list the query is an error, because the column would be empty.
func (i *dsInstance) withPaths(ctx context.Context, rows []map[string]any) ([]map[string]any, error) {
	missing := slices.ContainsFunc(rows, func(row map[string]any) bool {
		return getMapStr(row, "siteHierarchy") == "" && !isTotalName(getMapStr(row, "siteName"))
	})
	if !missing {
		return rows, nil
	}
	if err := i.sites.EnsureSoon(ctx); err != nil {
		return nil, fmt.Errorf("the column siteHierarchy needs the site list: %w", err)
	}
	rows = slices.Clone(rows)
	for n, row := range rows {
		site, err := i.sites.GetSiteByID(ctx, strings.TrimSpace(getMapStr(row, "siteId")))
		if err == nil && site.NameHierarchy != "" && getMapStr(row, "siteHierarchy") == "" {
			rows[n] = maps.Clone(row) // other queries use the same row
			rows[n]["siteHierarchy"] = site.NameHierarchy
		}
	}
	return rows, nil
}

// checkNames handles names that several sites or no site of the site list has. The rows
// carry names themselves, so such a name is an error only if no row has it and the site
// list does not have it either. A site without a row is "no data".
func checkNames(qm *QueryModel, all, shown []map[string]any, unresolved map[string]error, matches func(map[string]any, string) bool) error {
	for _, name := range qm.SiteName {
		err, missing := unresolved[name]
		if !missing {
			continue
		}
		var ambiguous *ambiguousSiteError
		known := errors.As(err, &ambiguous) && !ambiguous.isPath
		if !known && !slices.ContainsFunc(all, func(row map[string]any) bool { return matches(row, name) }) {
			return err
		}
		// Count the rows, not the site list: other filters can hide some of these sites.
		n := 0
		for _, row := range shown {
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

// ---- frame ----

// healthFrame builds the result. Columns have the names of the query. A name that no API
// has stays an empty column, with a notice: no other value takes its place.
func healthFrame(rows []map[string]any, refID string, qm *QueryModel, api string) (*data.Frame, error) {
	fieldOf, metrics, valueOf := toHealthField, []string(qm.Metrics), getMetricValue
	if api == apiHealthSummaries {
		fieldOf, valueOf = toSummaryField, summaryValue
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
	frame, err := siteHealthFrame(rows, refID, metrics, keyOf, valueOf)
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
