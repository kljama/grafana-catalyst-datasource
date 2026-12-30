package backend

import (
	"context"
	"net/http"
	"slices"
	"testing"
	"time"
)

// The example of IssuesList 3.1.6 (IssuesQueryListResponseExample1), shortened and
// with a later mostRecentOccurredTime, and issues of the other entity types.
const specIssues = `{"response":[
{"issueId":"c5b7bf20-17e2-413f-81af-ff0304490cc9","name":"switch_cpu_high",
 "description":"Network device \"assur-sw-23.cisco.com\" is experiencing high CPU utilization of 4%",
 "summary":"Network Device assur-sw-23.cisco.com is experiencing high CPU utilization",
 "priority":"P3","severity":"high","deviceType":"access","category":"device",
 "entityType":"network device","entityId":"c30cd70d-6665-4985-b27c-0f2e3c00edd1",
 "firstOccurredTime":1711647900000,"mostRecentOccurredTime":1711648900000,"status":"active","isGlobal":true,
 "siteId":"fa08a067-807d-475b-83f8-139c616dbead",
 "siteHierarchyId":"/99d370e2-dad1-41c2-9730-e08f62cb53a0/f5ec4526-20b9-4542-9486-fd906c05d7e3/f8d85686-9405-4791-a08f-7fb88c119320/fa08a067-807d-475b-83f8-139c616dbead/",
 "siteName":"Floor1","siteHierarchy":"Global/California/SJC24/Floor1",
 "suggestedActions":[{"message":"Verify configuration is compliant."}],
 "additionalAttributes":[{"key":"managementIpAddr","value":"121.7.180.1"}]},
{"issueId":"2","name":"ap_down","summary":"AP down","entityType":"network device","entityId":"a0:b1:c2:d3:e4:f5","firstOccurredTime":1711647900000},
{"issueId":"3","name":"client_rssi","entityType":"client","entityId":"68:ca:e4:79:3f:20","mostRecentOccurredTime":1711648900000},
{"issueId":"4","name":"sensor_x","summary":"","entityType":"sensor","entityId":"4de02167-901b-43cf-8822-cffd3caa286f"},
{"issueId":"5","name":"app_x","summary":"App","entityType":"application","entityId":"webex"},
{"issueId":"6","name":null,"summary":null,"entityType":null,"entityId":null}
],"page":{"limit":10,"offset":1,"count":6},"version":"1.0"}`

func TestIssueFrame_SpecExample(t *testing.T) {
	srv := revServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != issuesPath { // no site list
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		_, _ = w.Write([]byte(specIssues))
	})
	dr := secQuery(context.Background(), NewDatasource(), secPC(1, 1, "u", srv.URL, false, tokenOnly), `{}`)
	if dr.Error != nil || frameRows(dr) != 6 {
		t.Fatalf("%d rows, %v", frameRows(dr), dr.Error)
	}
	var names []string
	for _, f := range dr.Frames[0].Fields {
		names = append(names, f.Name)
	}
	// The order of 1.4.0 without Rule, and the new columns at the end (ADR-0012).
	if want := []string{"Time", "Issue ID", "Title", "Priority", "Status", "Category", "Device ID", "MAC", "Site Name", "Parent Site", "Details", "Issue Type", "Entity Type", "Last Occurred"}; !slices.Equal(names, want) {
		t.Fatalf("columns %q, want %q", names, want)
	}
	for column, want := range map[string][]any{
		"Title":       {"Network Device assur-sw-23.cisco.com is experiencing high CPU utilization", "AP down", "client_rssi", "sensor_x", "App", ""},
		"Issue Type":  {"switch_cpu_high", "ap_down", "client_rssi", "sensor_x", "app_x", ""},
		"Entity Type": {"network device", "network device", "client", "sensor", "application", ""},
		"Device ID":   {"c30cd70d-6665-4985-b27c-0f2e3c00edd1", "a0:b1:c2:d3:e4:f5", "", "4de02167-901b-43cf-8822-cffd3caa286f", "", ""},
		"MAC":         {"", "a0:b1:c2:d3:e4:f5", "68:ca:e4:79:3f:20", "", "", ""},
		"Site Name":   {"Floor1", "", "", "", "", ""},
		"Parent Site": {"SJC24", "", "", "", "", ""},
	} {
		if got := fieldValues(t, dr, column); !slices.Equal(got, want) {
			t.Errorf("%s = %q, want %q", column, got, want)
		}
	}
	last, _ := dr.Frames[0].FieldByName("Last Occurred")
	if at, _ := last.ConcreteAt(0); !at.(time.Time).Equal(time.UnixMilli(1711648900000)) {
		t.Errorf("Last Occurred = %v", at)
	}
	if _, set := last.ConcreteAt(1); set {
		t.Error("an issue without mostRecentOccurredTime must have no Last Occurred")
	}
}
