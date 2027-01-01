package backend

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// Limits of ADR-0007. A Viewer can send any query, and one plugin process serves
// all organizations, so nothing may grow with user input or upstream answers.
const (
	defaultIssueLimit = 100
	maxIssueLimit     = 1000
	maxSitesPerQuery  = 50
	maxSelectedSites  = 10000 // before sites below other selected sites are removed
	maxFilterValues   = 125   // devices, addresses or issue names per query; a variable has at most as many
	maxMetrics        = 200   // selected metrics or discovered columns of a site health query
	maxFieldLength    = 512   // bytes of one filter value

	// Sizes. ADR-0007 compares them with real answers: a page needs less than 0.5 MiB,
	// and the largest appliance supports 10,000 sites.
	maxBodyBytes     = 2 << 20   // one answer, after decompression
	maxItemBytes     = 256 << 10 // one element of a list
	maxRowBytes      = 48 << 20  // all issues or site health rows of one query in memory, estimated
	maxSiteListBytes = 24 << 20  // the site list in memory, estimated
	siteMemory       = 512       // memory of one site besides its texts
	maxFrameBytes    = 24 << 20  // the result of one query as JSON, estimated
	cellBytes        = 12        // one empty cell of it; also covers its memory

	maxErrorBytes         = 64 << 10 // error body that is searched for an errorCode
	maxListPages          = 200      // site list and older site health
	maxConcurrentRequests = 5        // per data source

	// Site health summaries: one panel and one alert rule with 40 requests each stay below the
	// documented 100 per minute if one viewer's dashboard refreshes every minute; more viewers,
	// queries or refreshes need not (ADR-0022). 40 requests one after another take 20 s at 0.5 s
	// per answer, and 32 s at 0.8 s: more than the 30 s of an alert rule.
	maxSummaryPages  = 40
	maxSummaryRows   = maxSummaryPages * healthSummariesPageSize
	summariesTimeout = time.Minute // all pages of one filter

	// Bytes of the parameters of one request. The gateway of a real system answered 431
	// at 7 KB; 125 device IDs need 6.8 KB.
	maxParamBytes = 6900

	requestTimeout   = 30 * time.Second // one HTTP request
	queryTimeout     = 2 * time.Minute  // one query with all its pages
	siteListTimeout  = 2 * time.Minute  // one refresh of the site list
	failureCacheTime = 30 * time.Second // failed login, rejected token, failed site list
	maxRetryAfter    = 10 * time.Second // longest wait after a 429

	// An issues query with site IDs waits this long for the site list. The filter
	// works without it (ADR-0011).
	siteLookupTimeout = 5 * time.Second

	// Every request that needs the site list waits this long for the refresh of an
	// expired list, counted from its start. Then it uses the old list.
	staleListWait = 500 * time.Millisecond

	healthLoginInterval = 10 * time.Second // time between two logins of the health check

	maxLogExcerpt = 200 // characters of an upstream body in the DEBUG log

	// The issues API rejects a longer range (errorCode 2007).
	maxIssueRange = 180 * 24 * time.Hour
)

// validate checks and bounds the filters of a query. It removes blank and
// repeated list entries.
func (q *QueryModel) validate() error {
	q.SiteID = uniqueStrings(q.SiteID)
	q.SiteName = uniqueStrings(q.SiteName)
	if len(q.SiteID) > 0 && len(q.SiteName) > maxSitesPerQuery {
		q.SiteName = nil // labels of a selection that is larger than 1.5.0 allowed
	}
	q.Metrics = uniqueStrings(q.Metrics)
	for _, l := range []struct {
		name string
		n    int
		max  int
	}{
		{"sites", len(q.SiteID), q.maxSites()},
		{"site names", len(q.SiteName), maxSitesPerQuery},
		{"metrics", len(q.Metrics), maxMetrics},
		{"devices", len(q.NetworkDeviceID.Values()), maxFilterValues},
		{"device IP addresses", len(q.NetworkDeviceIP.Values()), maxFilterValues},
		{"MAC addresses", len(q.MACAddress.Values()), maxFilterValues},
		{"issue names", len(q.IssueName.Values()), maxFilterValues},
	} {
		if l.n > l.max {
			return tooManyError(l.n, l.name, l.max)
		}
	}
	values := []string{q.QueryType, q.ParentSiteName, q.ParentSiteID, q.IssueStatus, q.DeviceID, q.Severity}
	values = slices.Concat(values, q.NetworkDeviceID.Values(), q.NetworkDeviceIP.Values(), q.MACAddress.Values(), q.IssueName.Values(),
		q.SiteType, q.Priority, q.Status, q.SiteID, q.SiteName, q.Metrics)
	for _, v := range values {
		if len(v) > maxFieldLength {
			return errors.New("a filter value of the query is too long")
		}
	}
	// A site ID goes into a filter with wildcards (ADR-0011), so "**" would select all
	// sites. "*" is the only wildcard of the API specification.
	for _, id := range q.SiteID {
		if id != starValue && strings.Contains(id, "*") {
			return errSiteWildcard
		}
	}
	// The editor of 1.5.0 kept the site type when the query type was changed to issues.
	if strings.TrimSpace(q.QueryType) != "siteHealth" {
		return nil
	}
	return q.normalizeSiteType()
}

// maxSites is the limit for site IDs before the site list is known. "All" of a variable
// can select thousands; dsInstance.reduceSites removes those that add nothing.
func (q *QueryModel) maxSites() int {
	if slices.ContainsFunc(q.SiteID, func(id string) bool { return !uuidPattern.MatchString(id) }) {
		return maxSitesPerQuery
	}
	return maxSelectedSites
}

// normalizeSiteType brings the site types into the spelling of the API. The API does not
// report a wrong type, so it is an error here.
func (q *QueryModel) normalizeSiteType() error {
	var types StringList
	for _, text := range q.SiteType {
		for _, t := range CommaList(text).Values() {
			t = strings.ToLower(t)
			switch t {
			case typeArea, typeBuilding, typeFloor:
				if !slices.Contains(types, t) {
					types = append(types, t)
				}
			default:
				return fmt.Errorf("unknown site type '%s'; use area, building or floor", t)
			}
		}
	}
	slices.Sort(types)
	q.SiteType = types
	return nil
}

func tooManyError(n int, what string, limit int) error {
	return fmt.Errorf("the query selects %d %s, the maximum is %d", n, what, limit)
}

// starValue means in each filter what it meant in 1.5.0 (ADR-0017). As a site ID it selects
// all issues, but no row of site health. "All" of a variable does not arrive as "*" in
// the list filters: see selectsAll in src/interpolation.ts.
const starValue = "*"

var errSiteWildcard = errors.New("a site ID of the query contains the wildcard *; use complete site IDs, or no site for all sites")

// issueLimit returns the row limit of an issues query, and the notice to show if
// that limit cuts the result although the user did not ask for it.
func (q *QueryModel) issueLimit() (limit int, notice string) {
	switch {
	case q.Limit == nil || *q.Limit <= 0:
		return defaultIssueLimit, fmt.Sprintf("Showing the %d most recent issues, the default limit. There may be more: set a limit in the query.", defaultIssueLimit)
	case *q.Limit > maxIssueLimit:
		return maxIssueLimit, fmt.Sprintf("Showing the %d most recent issues, the maximum per query. There may be more: use filters or a shorter time range.", maxIssueLimit)
	default:
		return int(*q.Limit), ""
	}
}

func uniqueStrings(in []string) []string {
	seen := make(map[string]struct{}, len(in))
	var out []string
	for _, s := range in {
		s = strings.TrimSpace(s)
		if _, dup := seen[s]; s == "" || dup {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	return out
}
