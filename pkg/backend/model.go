package backend

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
)

// StringList is a list of strings that also accepts the shapes older query
// editors saved: a single string ("x" becomes ["x"]), an empty string or null
// (both become an empty list). Blank entries are dropped and numbers are kept
// as their decimal text.
type StringList []string

func (l *StringList) UnmarshalJSON(b []byte) error {
	var raw any
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	var items []any
	switch v := raw.(type) {
	case nil:
		*l = nil
		return nil
	case []any:
		items = v
	default:
		items = []any{v}
	}
	var out StringList
	for _, it := range items {
		var s string
		switch v := it.(type) {
		case string:
			s = strings.TrimSpace(v)
		case float64:
			s = strconv.FormatFloat(v, 'f', -1, 64)
		default:
			return errors.New("expected a string or a list of strings")
		}
		if s != "" {
			out = append(out, s)
		}
	}
	*l = out
	return nil
}

// CommaList is a filter with several values, separated by commas: the text of an input
// field. A list, as multi-value variables give it, is accepted too.
type CommaList string

func (l *CommaList) UnmarshalJSON(b []byte) error {
	var text string
	if json.Unmarshal(b, &text) == nil {
		*l = CommaList(text)
		return nil
	}
	var list StringList
	if err := list.UnmarshalJSON(b); err != nil {
		return err
	}
	*l = CommaList(strings.Join(list, ","))
	return nil
}

// Values returns the different values. A text with the value "*" is not split: it goes to
// the API as it is, as in 1.5.0 (ADR-0017).
func (l CommaList) Values() []string {
	values := uniqueStrings(strings.Split(string(l), ","))
	if slices.Contains(values, starValue) {
		return []string{string(l)}
	}
	return values
}

// TriBool is an optional boolean filter (aiDriven, isGlobal). It keeps both
// meanings that saved dashboards use:
//   - JSON true sets the filter to true;
//   - JSON false, null or absent leaves it unset (the current editor's switch "off");
//   - the strings "true" and "false" (written by the v1.0.x editor) set an explicit
//     filter value, so "false" still means "only issues where this is false".
type TriBool struct {
	set   bool
	value bool
}

func (t *TriBool) UnmarshalJSON(b []byte) error {
	var raw any
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	*t = TriBool{}
	switch v := raw.(type) {
	case bool:
		if v {
			*t = TriBool{set: true, value: true}
		}
	case string:
		switch strings.ToLower(strings.TrimSpace(v)) {
		case "true", "yes", "1":
			*t = TriBool{set: true, value: true}
		case "false", "no", "0":
			*t = TriBool{set: true, value: false}
		}
	}
	return nil
}

// Param returns the API parameter value ("true" or "false") and whether the
// filter is set at all.
func (t TriBool) Param() (string, bool) {
	if !t.set {
		return "", false
	}
	return strconv.FormatBool(t.value), true
}

// QueryModel represents the query structure sent from the frontend.
// It is used by the backend to construct API requests.
type QueryModel struct {
	TimeRange backend.TimeRange `json:"timeRange"`
	QueryType string            `json:"queryType,omitempty"`
	Limit     *int64            `json:"limit,omitempty"`
	// Filters for assurance issues
	Priority        StringList `json:"priority,omitempty"`
	Status          StringList `json:"status,omitempty"`
	NetworkDeviceID CommaList  `json:"networkDeviceId,omitempty"`
	NetworkDeviceIP CommaList  `json:"networkDeviceIpAddress,omitempty"`
	MACAddress      CommaList  `json:"macAddress,omitempty"`
	SiteID          StringList `json:"siteId,omitempty"`
	SiteName        StringList `json:"siteName,omitempty"`
	IssueName       CommaList  `json:"issueName,omitempty"`
	AIDriven        TriBool    `json:"aiDriven,omitempty"`
	IsGlobal        TriBool    `json:"isGlobal,omitempty"`

	// Filters for site-health
	SiteType       StringList `json:"siteType,omitempty"` // area, building, floor
	ParentSiteName string     `json:"parentSiteName,omitempty"`
	ParentSiteID   string     `json:"parentSiteId,omitempty"`
	Metrics        StringList `json:"metrics,omitempty"`

	// Legacy fields saved by the v1.0.x query editor. normalize() moves them
	// into the current fields.
	IssueStatus string `json:"issueStatus,omitempty"`
	DeviceID    string `json:"deviceId,omitempty"`
	Severity    string `json:"severity,omitempty"`

	// siteHierarchyIDs is the site filter of an issues query, made from SiteID (see
	// issueSiteFilter).
	siteHierarchyIDs []string

	// notices are user-facing messages produced by normalize(); QueryData adds
	// them to the result frames.
	notices []string

	// fromAlert: the query has the header of the alerting, so it does not use readCache.
	fromAlert bool
	// dataAge is the age of a list that was read for another query at least a second before
	// this one asked. 0: no such list.
	dataAge time.Duration
}

var uuidPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// normalize maps the legacy v1.0.x fields onto the current ones:
//   - issueStatus becomes status (unless status is already set);
//   - severity becomes priority (unless priority is already set);
//   - deviceId becomes networkDeviceId for a device UUID or networkDeviceIpAddress
//     for an IP address; any other value is dropped with a notice (decision D2).
func (q *QueryModel) normalize() {
	if len(q.Status) == 0 && strings.TrimSpace(q.IssueStatus) != "" {
		q.Status = StringList{strings.TrimSpace(q.IssueStatus)}
	}
	q.IssueStatus = ""
	if len(q.Priority) == 0 && strings.TrimSpace(q.Severity) != "" {
		q.Priority = StringList{strings.TrimSpace(q.Severity)}
	}
	q.Severity = ""
	if d := strings.TrimSpace(q.DeviceID); d != "" {
		switch {
		case uuidPattern.MatchString(d):
			if q.NetworkDeviceID == "" {
				q.NetworkDeviceID = CommaList(d)
			}
		case net.ParseIP(d) != nil:
			if q.NetworkDeviceIP == "" {
				q.NetworkDeviceIP = CommaList(d)
			}
		default:
			q.notices = append(q.notices, fmt.Sprintf("Ignored the legacy deviceId filter %q: it is neither a device UUID nor an IP address. Set the Device ID field to a device UUID.", d))
		}
	}
	q.DeviceID = ""
	q.noticeIgnored("priority", q.Priority, func(v string) bool { _, ok := normalizePriority(v, ""); return ok })
	q.noticeIgnored("status", q.Status, func(v string) bool { _, ok := normalizeIssueStatus(v, ""); return ok })
}

// noticeIgnored warns about filter values that the API does not know, for example of a
// variable that does not exist. They are left out, so the panel shows more issues. "*" is
// left out too, but then this is what the user wants.
func (q *QueryModel) noticeIgnored(name string, values []string, known func(string) bool) {
	if q.QueryType == "siteHealth" {
		return
	}
	for _, v := range values {
		if v != starValue && !known(v) {
			q.notices = append(q.notices, fmt.Sprintf("Ignored the unknown %s '%s'.", name, v))
			return // one is enough
		}
	}
}

// Site represents a single site returned by GET /dna/intent/api/v1/sites.
type Site struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	ParentID        string `json:"parentId,omitempty"`
	NameHierarchy   string `json:"nameHierarchy,omitempty"`   // e.g. Global/USA/San Jose/Building1
	Type            string `json:"type,omitempty"`            // global, area, building, floor
	SiteHierarchyID string `json:"siteHierarchyId,omitempty"` // site IDs from Global down to this site, joined by "/"
}
