// Package backend contains the core logic for the Catalyst datasource.
package backend

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/backend/instancemgmt"
	log "github.com/grafana/grafana-plugin-sdk-go/backend/log"
	"github.com/grafana/grafana-plugin-sdk-go/data"
)

// Datasource is the main backend implementation for the Catalyst datasource. It
// passes each request to the instance of the datasource it belongs to and holds
// no other state (ADR-0002).
type Datasource struct {
	im instancemgmt.InstanceManager
}

// NewDatasource creates the handler for all datasources of this plugin.
func NewDatasource() *Datasource { return &Datasource{im: newInstanceManager()} }

var errNoSettings = errors.New("no datasource instance settings in plugin context")

func (d *Datasource) instance(ctx context.Context, pc backend.PluginContext) (*dsInstance, error) {
	if pc.DataSourceInstanceSettings == nil {
		return nil, errNoSettings
	}
	inst, err := d.im.Get(ctx, pc)
	if err != nil {
		return nil, err
	}
	return inst.(*dsInstance), nil
}

// ---- QueryData ----

// QueryData is the primary method for handling data queries from Grafana panels.
func (d *Datasource) QueryData(ctx context.Context, req *backend.QueryDataRequest) (*backend.QueryDataResponse, error) {
	inst, err := d.instance(ctx, req.PluginContext)
	if errors.Is(err, errNoSettings) {
		return nil, err
	}
	resp := backend.NewQueryDataResponse()
	for _, q := range req.Queries {
		if err != nil { // invalid settings: show the reason on the panel
			resp.Responses[q.RefID] = errorResponse(err)
			continue
		}
		resp.Responses[q.RefID] = inst.query(ctx, q)
	}
	return resp, nil
}

// errorStatus is 502 for a failed Catalyst Center request. Every other error
// comes from the query or the settings.
func errorStatus(err error) backend.Status {
	var ae *apiError
	if errors.As(err, &ae) {
		return backend.StatusBadGateway
	}
	return backend.StatusBadRequest
}

func errorResponse(err error) backend.DataResponse {
	return backend.DataResponse{Error: err, Status: errorStatus(err), ErrorSource: backend.ErrorSourceDownstream}
}

// query runs one query:
//  1. Parses and checks the query from the frontend.
//  2. Resolves site names to IDs.
//  3. Fetches the data (Client handles pagination and retries).
//  4. Transforms the API response into a Grafana data.Frame.
func (i *dsInstance) query(ctx context.Context, q backend.DataQuery) backend.DataResponse {
	ctx, cancel := context.WithTimeout(ctx, queryTimeout)
	defer cancel()

	var qm QueryModel
	if err := json.Unmarshal(q.JSON, &qm); err != nil {
		return errorResponse(errors.New("invalid query model: the query is not valid JSON or a field has the wrong type"))
	}
	if err := qm.validate(); err != nil {
		return errorResponse(err)
	}
	qm.TimeRange = q.TimeRange
	qm.normalize()

	// Site names without IDs come from variables and hand-written queries. A name
	// that cannot be resolved must not drop the filter: the result would show all
	// sites.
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

	var frame *data.Frame
	var err error
	if strings.TrimSpace(qm.QueryType) == "siteHealth" {
		frame, err = i.querySiteHealth(ctx, &qm, q.RefID, unresolved)
	} else if err = firstUnresolved(qm.SiteName, unresolved); err == nil {
		frame, err = i.queryIssues(ctx, &qm, q.RefID)
	}
	if err != nil {
		return errorResponse(err)
	}
	if frameSize(frame) > maxFrameBytes {
		return errorResponse(errResultTooLarge)
	}
	addNotices(frame, qm.notices)
	return backend.DataResponse{Frames: data.Frames{frame}}
}

var errResultTooLarge = errors.New("the result is too large; use filters or select fewer metrics")

// frameSize estimates the size of a frame as JSON. The rows are limited already,
// but one text can fill many columns: metric names match in any case.
func frameSize(frame *data.Frame) int {
	size := 0
	for _, f := range frame.Fields {
		size += jsonSize(f.Name) + cellBytes*f.Len()
		for i := range f.Len() {
			switch v, _ := f.ConcreteAt(i); v := v.(type) {
			case string:
				size += jsonSize(v)
			case float64:
				size += 24 - cellBytes // longest number
			}
		}
	}
	return size
}

// firstUnresolved returns the error of the first name that has one.
func firstUnresolved(names []string, unresolved map[string]error) error {
	for _, name := range names {
		if err := unresolved[name]; err != nil {
			return err
		}
	}
	return nil
}

// queryIssues handles the assurance issues query type (the default).
func (i *dsInstance) queryIssues(ctx context.Context, qm *QueryModel, refID string) (*data.Frame, error) {
	limit, cutNotice := qm.issueLimit()
	var siteNotice string
	if qm.siteHierarchyIDs, siteNotice = i.issueSiteFilter(ctx, qm.SiteID); siteNotice != "" {
		qm.notices = append(qm.notices, siteNotice)
	}
	issues, incomplete, err := i.client.FetchAllIssues(ctx, *qm, limit)
	if err != nil {
		return nil, err
	}
	switch {
	case incomplete && len(issues) < limit:
		qm.notices = append(qm.notices, "Catalyst Center did not return the complete list of issues.")
	case incomplete && cutNotice != "":
		qm.notices = append(qm.notices, cutNotice)
	}
	// Issues carry their site names. The site list is only a fallback, so it is
	// requested only if an issue needs it.
	if needsSiteList(issues) {
		if err := i.sites.EnsureCache(ctx); err != nil {
			log.DefaultLogger.Debug("Site list is unavailable, showing site IDs", "err", err)
		}
	}
	return IssueResponseToDataFrame(ctx, issues, refID, qm.TimeRange, i.sites), nil
}

// addNotices adds warning notices (for example from QueryModel.normalize) to a
// result frame.
func addNotices(frame *data.Frame, notices []string) {
	if len(notices) == 0 {
		return
	}
	if frame.Meta == nil {
		frame.Meta = &data.FrameMeta{}
	}
	for _, n := range notices {
		frame.Meta.Notices = append(frame.Meta.Notices, data.Notice{Severity: data.NoticeSeverityWarning, Text: n})
	}
}

// querySiteHealth handles the specific logic for the 'siteHealth' query type.
// unresolved are the site names that are not in the site list or not unique there. The
// rows carry names and hierarchies themselves, so such a name is an error only if no
// row has it and the site list does not have it either. A site without a row, for
// example a floor, is "no data".
func (i *dsInstance) querySiteHealth(ctx context.Context, qm *QueryModel, refID string, unresolved map[string]error) (*data.Frame, error) {
	// When siteType is not specified, Catalyst Center API defaults to AREA only.
	// To ensure both areas and buildings (like child buildings under a city/area) are retrieved,
	// we fetch both AREA and BUILDING.
	siteTypes := []string{"AREA", "BUILDING"}
	if t := strings.TrimSpace(qm.SiteType); t != "" {
		siteTypes = []string{t}
	}

	var all []map[string]any
	var firstErr error
	failed, used := 0, 0
	seen := make(map[string]struct{})
	for _, siteType := range siteTypes {
		q := *qm
		q.SiteType = siteType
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
	if failed == len(siteTypes) {
		return nil, firstErr
	}
	// Filter data based on user selections: siteId, siteName, parentSiteId, parentSiteName
	shown := filterSiteHealthData(all, *qm)
	for _, name := range qm.SiteName {
		err, missing := unresolved[name]
		if !missing {
			continue
		}
		var ambiguous *ambiguousSiteError
		known := errors.As(err, &ambiguous) && !ambiguous.isPath
		if !known && !slices.ContainsFunc(all, func(row map[string]any) bool { return siteMatchesQuery(row, nil, []string{name}) }) {
			return nil, err
		}
		// Count the rows, not the site list: other filters and the site type can hide
		// some of these sites.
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
	return SiteHealthResponseToDataFrame(shown, refID, qm.Metrics)
}

// ---- CheckHealth ----

// CheckHealth is called by Grafana to verify that the datasource is configured correctly.
func (d *Datasource) CheckHealth(ctx context.Context, req *backend.CheckHealthRequest) (*backend.CheckHealthResult, error) {
	result := func(status backend.HealthStatus, msg string) (*backend.CheckHealthResult, error) {
		return &backend.CheckHealthResult{Status: status, Message: msg}, nil
	}
	inst, err := d.instance(ctx, req.PluginContext)
	if err != nil {
		return result(backend.HealthStatusError, "Invalid data source settings: "+err.Error())
	}

	// 1. Log in with the stored credentials, even if a cached token is valid.
	if err := inst.client.tokens.Fresh(ctx); err != nil {
		return result(backend.HealthStatusError, "Login to Catalyst Center failed: "+err.Error())
	}

	// 2. Probe the assurance issues API: it is what every issue panel needs, so it
	//    decides pass or fail.
	if err := inst.probeIssues(ctx); err != nil {
		var ae *apiError
		if errors.As(err, &ae) && ae.status == http.StatusNotFound {
			return result(backend.HealthStatusError, "The assurance issues API ("+issuesPath+") was not found. This plugin requires Catalyst Center 3.1.6 or later. If the version is right, "+checkBaseURL+".")
		}
		return result(backend.HealthStatusError, err.Error())
	}

	// 3. The site list only provides site names and the site picker. A failure is
	//    reported as a warning, not as a failed check.
	sites, err := inst.sites.GetAllSites(ctx)
	switch {
	case err != nil:
		return result(backend.HealthStatusOk, "Connected to Catalyst Center; the assurance issues API works. Warning: the site list is unavailable, so site names and the site picker will not work: "+err.Error())
	case inst.sites.Incomplete():
		return result(backend.HealthStatusOk, "Connected to Catalyst Center; the assurance issues API works. Warning: only the first "+strconv.Itoa(len(sites))+" sites could be loaded.")
	}
	return result(backend.HealthStatusOk, "Successfully connected to Catalyst Center: assurance issues and site list are available.")
}

// probeIssues requests one assurance issue.
func (i *dsInstance) probeIssues(ctx context.Context) error {
	_, err := i.issuesPage(ctx, 1, pagingParams(1, 1))
	return err
}

// issuesPage requests one page of issues and returns {"response": [...]} with at
// most limit issues.
func (i *dsInstance) issuesPage(ctx context.Context, limit int, params url.Values) ([]byte, error) {
	endpoint, err := IssuesURL(i.Settings.BaseURL)
	if err != nil {
		return nil, err
	}
	resp, err := i.client.get(ctx, apiIssues, endpoint, params)
	if err != nil {
		return nil, err
	}
	p, err := decodeList(apiIssues, resp, limit, copyRaw)
	if err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{"response": append([]json.RawMessage{}, p.items...)})
}

// ---- CallResource ----

// CallResource handles the two requests of the frontend that are not queries
// (ADR-0009): GET sites (site picker) and GET issues (template variables).
func (d *Datasource) CallResource(ctx context.Context, req *backend.CallResourceRequest, sender backend.CallResourceResponseSender) error {
	if req.Path != "sites" && req.Path != "issues" {
		return sendResourceError(sender, http.StatusNotFound, "not found")
	}
	if req.Method != http.MethodGet {
		return sendResourceError(sender, http.StatusMethodNotAllowed, "only GET is allowed")
	}
	inst, err := d.instance(ctx, req.PluginContext)
	if errors.Is(err, errNoSettings) {
		return sendResourceError(sender, http.StatusInternalServerError, err.Error())
	}
	if err != nil {
		return sendResourceError(sender, http.StatusBadRequest, "Invalid data source settings: "+err.Error())
	}

	var body []byte
	if req.Path == "sites" {
		var sites []Site
		if sites, err = inst.sites.GetAllSites(ctx); err == nil {
			body, err = json.Marshal(sites)
		}
	} else {
		body, err = inst.resourceIssues(ctx, req.URL)
	}
	if err != nil {
		// Never pass an upstream status on: Grafana would read a 401 as its own.
		return sendResourceError(sender, int(errorStatus(err)), err.Error())
	}
	return sendResourceJSON(sender, http.StatusOK, body)
}

func sendResourceJSON(sender backend.CallResourceResponseSender, status int, body []byte) error {
	return sender.Send(&backend.CallResourceResponse{
		Status:  status,
		Body:    body,
		Headers: map[string][]string{"Content-Type": {"application/json"}},
	})
}

// sendResourceError answers a resource request with a JSON error body. Grafana
// parses resource responses as JSON and shows the "message" field; a plain-text
// body surfaces as "Unexpected token ... is not valid JSON" instead.
func sendResourceError(sender backend.CallResourceResponseSender, status int, msg string) error {
	body, _ := json.Marshal(map[string]string{"message": msg})
	return sendResourceJSON(sender, status, body)
}

// resourceIssues returns one page of issues.
func (i *dsInstance) resourceIssues(ctx context.Context, rawURL string) ([]byte, error) {
	params, err := issuesResourceParams(rawURL)
	if err != nil {
		return nil, err
	}
	limit, _ := strconv.Atoi(params.Get("limit"))
	body, err := i.issuesPage(ctx, limit, params)
	from, _ := strconv.ParseInt(params.Get("startTime"), 10, 64)
	to, _ := strconv.ParseInt(params.Get("endTime"), 10, 64)
	return body, explainIssuesError(err, from, to)
}

// issuesResourceParams reads the parameters of the issues resource. Only
// startTime, endTime, limit and offset are used, everything else is dropped.
// limit and offset are moved into the range of the API.
func issuesResourceParams(rawURL string) (url.Values, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, errors.New("the request URL is not valid")
	}
	in, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return nil, errors.New("the query parameters are not valid")
	}
	out := pagingParams(issuesPageSize, 1)
	for _, p := range []struct {
		name      string
		low, high int64
	}{
		{"startTime", 0, 1 << 53},
		{"endTime", 0, 1 << 53},
		{"limit", 1, issuesPageSize},
		{"offset", 1, 1<<31 - 1},
	} {
		if !in.Has(p.name) {
			continue
		}
		n, err := strconv.ParseInt(in.Get(p.name), 10, 64)
		if err != nil {
			return nil, errors.New("the parameter " + p.name + " must be a whole number")
		}
		out.Set(p.name, strconv.FormatInt(min(max(n, p.low), p.high), 10))
	}
	return out, nil
}
