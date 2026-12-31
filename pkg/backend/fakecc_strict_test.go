package backend

// Parameter checks of the fake Catalyst Center. They follow what a real system
// (2.3.7.10) answered; where the 3.1.6 specification states limits and values, it
// agrees. Not imitated: the aggregate rows of site-health, the odd paging of
// v2/site. siteHealthSummaries takes any siteType, as the real API does.

import (
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Error codes of /dna/data.
const (
	fakeErrMAC       = 1001
	fakeErrTimeOrder = 1003
	fakeErrLimit     = 2005
	fakeErrRange     = 2007
	fakeErrValue     = 2048
	fakeErrOffset    = 2049
	fakeErrIP        = 2059
)

// writeFakeError writes the simple error body of the API gateway.
func writeFakeError(w http.ResponseWriter, status int, msg string) {
	writeFakeJSON(w, status, map[string]any{"message": msg})
}

// writeFakeDataError writes a 400 of the /dna/data APIs.
func writeFakeDataError(w http.ResponseWriter, code int, msg string) {
	writeFakeJSON(w, http.StatusBadRequest, map[string]any{
		"response": []any{map[string]any{"errorCode": code, "message": msg, "detail": nil}},
		"version":  "1.0",
	})
}

// writeFakeIntentError writes a 400 of /dna/intent/api/v1/sites: response is an
// object and the code is not a number.
func writeFakeIntentError(w http.ResponseWriter, detail string) {
	writeFakeJSON(w, http.StatusBadRequest, map[string]any{
		"response": map[string]any{"errorCode": "NCND10307", "message": "NCND10307: Your request has validation errors.", "detail": detail},
		"version":  "1.0",
	})
}

// writeFakePagingError reports a limit or offset outside the range of ep.
func writeFakePagingError(w http.ResponseWriter, ep fakeEndpoint, name string, max int) {
	msg := fmt.Sprintf("Parameter '%s' has invalid value. Value must be in the range 1-%d.", name, max)
	switch {
	case ep == epSites:
		writeFakeIntentError(w, msg)
	case name == "offset":
		writeFakeDataError(w, fakeErrOffset, msg)
	default:
		writeFakeDataError(w, fakeErrLimit, msg)
	}
}

// writeFakeUnparsable is the answer to a parameter that is not a number.
func writeFakeUnparsable(w http.ResponseWriter, ep fakeEndpoint) {
	if ep == epSites {
		writeFakeIntentError(w, "not a number")
		return
	}
	w.WriteHeader(http.StatusNotFound)
	_, _ = w.Write([]byte("Http Error Code:404"))
}

// writeFakeUnknownPath: unknown APIs answer 404, but every other path answers
// 200 with the HTML of the web UI.
func writeFakeUnknownPath(w http.ResponseWriter, path string) {
	if strings.HasPrefix(path, "/dna/intent/api/") || strings.HasPrefix(path, "/dna/data/api/") {
		writeFakeJSON(w, http.StatusNotFound, map[string]any{"error": "BAPI not found"})
		return
	}
	writeFakeHTML(w)
}

func writeFakeHTML(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/html")
	_, _ = w.Write([]byte("<!DOCTYPE html><html><body>Please log in</body></html>"))
}

var (
	fakeIssueSortFields = []string{"name", "priority", "severity", "deviceType", "category", "entityType", "entityId", "firstOccurredTime", "mostRecentOccurredTime", "status", "updatedBy", "updatedTime"}
	fakeIPPattern       = regexp.MustCompile(`^[0-9a-fA-F:.*]+$`)
	fakeMACPattern      = regexp.MustCompile(`^([0-9a-fA-F]{2}:){5}[0-9a-fA-F]{2}$|^[0-9a-fA-F:]*\*$`)
)

// fakeParams are the query parameters of the APIs: those of the issues list in
// IssuesList 3.1.6, and the documented ones of the site list and site-health.
var fakeParams = map[fakeEndpoint][]string{
	epIssues: {
		"startTime", "endTime", "limit", "offset", "sortBy", "order", "isGlobal", "priority", "severity", "status",
		"entityType", "category", "deviceType", "name", "issueId", "entityId", "updatedBy", "siteHierarchy",
		"siteHierarchyId", "siteId", "fabricSiteId", "fabricVnName", "fabricTransitSiteId", "networkDeviceId",
		"networkDeviceIpAddress", "macAddress", "view", "attribute", "aiDriven", "fabricDriven", "fabricSiteDriven",
		"fabricVnDriven", "fabricTransitDriven",
	},
	epSites:        {"name", "nameHierarchy", "type", "offset", "limit"},
	epSiteHealthV1: {"timestamp", "siteType", "offset", "limit"},
	// siteHealthSummaries 1.0.3
	epSiteHealthSummaries: {"startTime", "endTime", "limit", "offset", "sortBy", "order", "siteHierarchy", "siteHierarchyId", "siteType", "id", "view", "attribute"},
}

// fakeSummaryAttributes are the attributes of siteHealthSummaries as a real system lists
// them in an error (lab sample sitehealthsummaries-400-attribute.json).
var fakeSummaryAttributes = strings.Fields(`id siteHierarchy siteHierarchyId siteType latitude longitude
	networkDeviceGoodHealthPercentage clientGoodHealthPercentage wiredClientGoodHealthPercentage wirelessClientGoodHealthPercentage
	clientCount clientGoodHealthCount wiredClientCount wirelessClientCount wiredClientGoodHealthCount wirelessClientGoodHealthCount
	networkDeviceCount networkDeviceGoodHealthCount accessDeviceCount accessDeviceGoodHealthCount coreDeviceCount coreDeviceGoodHealthCount
	distributionDeviceCount distributionDeviceGoodHealthCount routerDeviceCount routerDeviceGoodHealthCount wirelessDeviceCount
	wirelessDeviceGoodHealthCount apDeviceCount apDeviceGoodHealthCount wlcDeviceCount wlcDeviceGoodHealthCount switchDeviceCount
	switchDeviceGoodHealthCount accessDeviceGoodHealthPercentage coreDeviceGoodHealthPercentage distributionDeviceGoodHealthPercentage
	routerDeviceGoodHealthPercentage apDeviceGoodHealthPercentage wlcDeviceGoodHealthPercentage switchDeviceGoodHealthPercentage
	wirelessDeviceGoodHealthPercentage clientDataUsage p1IssueCount p2IssueCount p3IssueCount p4IssueCount issueCount`)

// fakeSiteHealthFields are the fields of a real site-health row (lab sample
// sitehealth-v1-200-area.json).
var fakeSiteHealthFields = strings.Fields(`siteName siteId parentSiteId parentSiteName siteType latitude longitude
	healthyNetworkDevicePercentage healthyClientsPercentage clientHealthWired clientHealthWireless numberOfClients numberOfNetworkDevice
	networkHealthAverage networkHealthAccess networkHealthCore networkHealthDistribution networkHealthRouter networkHealthAP networkHealthWLC
	networkHealthSwitch networkHealthWireless networkHealthOthers numberOfWiredClients numberOfWirelessClients
	totalNumberOfConnectedWiredClients totalNumberOfActiveWirelessClients wiredGoodClients wirelessGoodClients overallGoodDevices
	accessGoodCount accessTotalCount coreGoodCount coreTotalCount distributionGoodCount distributionTotalCount routerGoodCount routerTotalCount
	wirelessDeviceGoodCount wirelessDeviceTotalCount apDeviceGoodCount apDeviceTotalCount wlcDeviceGoodCount wlcDeviceTotalCount
	switchDeviceGoodCount switchDeviceTotalCount applicationHealth applicationGoodCount applicationTotalCount applicationBytesTotalCount
	dnacInfo usage applicationHealthStats`)

// checkFakeParamNames fails the test for an unknown parameter. The real API ignores
// it without an error, so a misspelt filter would go unnoticed.
func (f *fakeCC) checkFakeParamNames(ep fakeEndpoint, q url.Values) {
	known, ok := fakeParams[ep]
	for name := range q {
		if ok && !slices.Contains(known, name) {
			f.t.Errorf("fakeCC: %s has no parameter %q; the real API would ignore it", ep, name)
		}
	}
}

// fakeIssueEnums are the values of these issue fields in IssuesList 3.1.6.
var fakeIssueEnums = map[string][]string{
	"entityType": {"network device", "client", "application", "sensor"},
	"category":   {"onboarding", "connectivity", "connected", "device", "availability", "utilization", "application", "sensor test", "ap anomaly", "system", "beta analytics", "unknown"},
	"deviceType": {"access point", "border router", "access", "core", "wireless controller", "sensor", "distribution", "wireless", "wired"},
}

// fakeAttribute returns an entry of the issue's additionalAttributes.
func fakeAttribute(issue map[string]any, key string) string {
	attributes, _ := issue["additionalAttributes"].([]any)
	for _, a := range attributes {
		if m, _ := a.(map[string]any); m["key"] == key {
			return fakeString(m, "value")
		}
	}
	return ""
}

// checkFakeSummaryParams answers invalid siteHealthSummaries parameters like the real API.
func checkFakeSummaryParams(w http.ResponseWriter, q url.Values) bool {
	if s := q.Get("sortBy"); s != "" && !slices.Contains([]string{"siteHierarchy", "siteHierarchyId", "latitude", "id", "siteType", "longitude"}, s) {
		writeFakeDataError(w, 13005, "sorting only supported on site specific fields")
		return false
	}
	if o := q.Get("order"); o != "" && o != "asc" && o != "desc" {
		writeFakeDataError(w, 14002, "Provided sort: '"+o+"' is not valid.")
		return false
	}
	start, _ := strconv.ParseInt(q.Get("startTime"), 10, 64)
	end, _ := strconv.ParseInt(q.Get("endTime"), 10, 64)
	if start > 0 && end > 0 && end-start > 180*24*3600*1000 {
		writeFakeDataError(w, fakeErrRange, "Time range exceeds 180 days.")
		return false
	}
	return true
}

// checkFakeIssueParams answers invalid issue parameters like the real API. All
// values are case-sensitive.
func checkFakeIssueParams(w http.ResponseWriter, q url.Values) bool {
	for _, p := range []struct {
		name    string
		allowed []string
	}{
		{"status", []string{"active", "resolved", "ignored"}},
		{"priority", []string{"P1", "P2", "P3", "P4"}},
		{"severity", []string{"high", "medium", "low"}},
		{"sortBy", fakeIssueSortFields},
		{"order", []string{"asc", "desc"}},
	} {
		for _, v := range q[p.name] {
			if !slices.Contains(p.allowed, v) {
				writeFakeDataError(w, fakeErrValue, fmt.Sprintf("Parameter '%s' has invalid value '%s'.", p.name, v))
				return false
			}
		}
	}
	for _, v := range q["networkDeviceIpAddress"] {
		if !fakeIPPattern.MatchString(v) {
			writeFakeDataError(w, fakeErrIP, "Query parameter 'networkDeviceIpAddress' has invalid IP address: '"+v+"'.")
			return false
		}
	}
	for _, v := range q["macAddress"] {
		if !fakeMACPattern.MatchString(v) {
			writeFakeDataError(w, fakeErrMAC, "MAC address '"+v+"' is incorrectly formatted.")
			return false
		}
	}
	var times [2]int64
	for i, name := range []string{"startTime", "endTime"} {
		if !q.Has(name) {
			continue
		}
		n, err := strconv.ParseInt(q.Get(name), 10, 64)
		if err != nil {
			writeFakeUnparsable(w, epIssues)
			return false
		}
		times[i] = n
	}
	if start, end := times[0], times[1]; q.Has("startTime") && q.Has("endTime") {
		if end < start {
			writeFakeDataError(w, fakeErrTimeOrder, "End time cannot be before start time.")
			return false
		}
		if end-start > 180*24*3600*1000 {
			writeFakeDataError(w, fakeErrRange, fmt.Sprintf("Time range (%d, %d) exceeds 180 days.", start, end))
			return false
		}
	}
	return true
}
