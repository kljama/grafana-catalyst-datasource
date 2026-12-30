package backend

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/data"
)

// getMapStr safely extracts a string from a map[string]any.
func getMapStr(m map[string]any, k string) string {
	s, _ := m[k].(string)
	return s
}

// getMapNum safely extracts an int64 from a map[string]any, handling float64 and json.Number.
func getMapNum(m map[string]any, k string) int64 {
	switch x := m[k].(type) {
	case float64:
		return int64(x)
	case int64:
		return x
	case json.Number:
		n, _ := x.Int64()
		return n
	}
	return 0
}

// needsSiteList reports whether an issue has a site but does not name it.
func needsSiteList(issues []map[string]any) bool {
	for _, it := range issues {
		if getMapStr(it, "siteId") != "" && getMapStr(it, "siteHierarchy") == "" {
			return true
		}
	}
	return false
}

// issueSiteNames returns the names of the issue's site and of its parent. They
// come from the issue itself (siteName, siteHierarchy such as
// "Global/Area/Building/Floor"). The site list is only a fallback, so names
// still show when it is unavailable. The last resort is the site ID.
func issueSiteNames(ctx context.Context, it map[string]any, sites *SiteTranslator) (name, parent string) {
	id := getMapStr(it, "siteId")
	name = getMapStr(it, "siteName")
	if hierarchy := strings.Split(getMapStr(it, "siteHierarchy"), "/"); hierarchy[0] != "" {
		name = firstNonEmpty(name, hierarchy[len(hierarchy)-1])
		if len(hierarchy) >= 2 {
			parent = hierarchy[len(hierarchy)-2]
		}
	}
	if id != "" && (name == "" || parent == "") {
		if site, err := sites.GetSiteByID(ctx, id); err == nil {
			name = firstNonEmpty(name, site.Name)
			if parent == "" && site.ParentID != "" {
				parent, _ = sites.GetSiteName(ctx, site.ParentID)
			}
		}
	}
	return firstNonEmpty(name, id), parent
}

var macPattern = regexp.MustCompile(`^([0-9a-fA-F]{2}:){5}[0-9a-fA-F]{2}$`)

// issueEntity returns the values for the columns Device ID and MAC. An issue
// identifies its device or client by entityType and entityId (ADR-0012).
func issueEntity(it map[string]any) (deviceID, mac string) {
	id := getMapStr(it, "entityId")
	switch strings.ToLower(getMapStr(it, "entityType")) {
	case "network device", "sensor":
		deviceID = id
		if macPattern.MatchString(id) { // an access point
			mac = id
		}
	case "client":
		mac = id
	}
	return deviceID, mac
}

// IssueResponseToDataFrame transforms a list of assurance issues from the API
// into a Grafana data.Frame. It enriches the data by resolving site IDs to names
// using the provided SiteTranslator.
func IssueResponseToDataFrame(ctx context.Context, issues []map[string]any, refID string, timeRange backend.TimeRange, sites *SiteTranslator) *data.Frame {
	// The columns are filled as plain slices: Field.Append would allocate once
	// per cell.
	n := len(issues)
	times, lastTimes := make([]time.Time, n), make([]*time.Time, n)
	column := func() []string { return make([]string, n) }
	ids, titles, priorities, statuses, categories := column(), column(), column(), column(), column()
	devices, macs, siteNames, parentSites, details := column(), column(), column(), column(), column()
	issueTypes, entityTypes := column(), column()

	for i, it := range issues {
		ms := firstNonZero(getMapNum(it, "timestamp"), getMapNum(it, "firstOccurredTime"), getMapNum(it, "startTime"))
		if ms == 0 {
			ms = timeRange.From.UnixMilli()
		}
		times[i] = time.UnixMilli(ms)
		if last := getMapNum(it, "mostRecentOccurredTime"); last != 0 {
			at := time.UnixMilli(last)
			lastTimes[i] = &at
		}
		ids[i] = firstNonEmpty(getMapStr(it, "issueId"), getMapStr(it, "id"), getMapStr(it, "instanceId"))
		// name is the internal key, for example switch_cpu_high.
		issueTypes[i] = getMapStr(it, "name")
		titles[i] = firstNonEmpty(getMapStr(it, "summary"), issueTypes[i], getMapStr(it, "title"), getMapStr(it, "issueTitle"))
		priorities[i] = firstNonEmpty(getMapStr(it, "priority"), getMapStr(it, "severity"))
		statuses[i] = firstNonEmpty(getMapStr(it, "issueStatus"), getMapStr(it, "status"))
		categories[i] = firstNonEmpty(getMapStr(it, "category"), getMapStr(it, "type"))
		entityTypes[i] = getMapStr(it, "entityType")
		devices[i], macs[i] = issueEntity(it)
		siteNames[i], parentSites[i] = issueSiteNames(ctx, it, sites)
		details[i] = firstNonEmpty(getMapStr(it, "description"), getMapStr(it, "details"), getMapStr(it, "issueDescription"))
	}

	frame := data.NewFrame(refID,
		data.NewField("Time", nil, times),
		data.NewField("Issue ID", nil, ids),
		data.NewField("Title", nil, titles),
		data.NewField("Priority", nil, priorities),
		data.NewField("Status", nil, statuses),
		data.NewField("Category", nil, categories),
		data.NewField("Device ID", nil, devices),
		data.NewField("MAC", nil, macs),
		data.NewField("Site Name", nil, siteNames),
		data.NewField("Parent Site", nil, parentSites),
		data.NewField("Details", nil, details),
		data.NewField("Issue Type", nil, issueTypes),
		data.NewField("Entity Type", nil, entityTypes),
		data.NewField("Last Occurred", nil, lastTimes),
	)
	if n == 0 {
		frame.SetMeta(&data.FrameMeta{Notices: []data.Notice{{
			Severity: data.NoticeSeverityInfo,
			Text:     "No issues found for the selected time range/filters",
		}}})
	}
	return frame
}
