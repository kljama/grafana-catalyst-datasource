package backend

// Parameter checks of the fake Catalyst Center. They follow what a real system
// (2.3.7.10) answered; where the 3.1.6 specification states limits and values, it
// agrees. Not imitated: the aggregate rows of site-health, the odd paging of
// v2/site, and the sort fields of siteHealthSummaries.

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
