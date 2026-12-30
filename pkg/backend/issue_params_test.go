package backend

import (
	"slices"
	"testing"
)

// Catalyst Center ignores unknown parameters without an error. So each filter is
// checked twice: it has the name and value of the specification (the fake reports
// other names), and it changes the result.
func TestIssues_EachFilterReachesTheAPI(t *testing.T) {
	device := fakeUUID(101)
	for _, c := range []struct {
		field string
		value any
		param string
		want  []string
		rows  int
	}{
		{"priority", []string{"p2"}, "priority", []string{"P2"}, 2},
		{"priority", []string{"P1", "P3"}, "priority", []string{"P1", "P3"}, 2},
		{"severity", "p1", "priority", []string{"P1"}, 1}, // v1.0.x
		{"status", []string{"RESOLVED"}, "status", []string{"resolved"}, 1},
		{"issueStatus", "ACTIVE", "status", []string{"active"}, 3}, // v1.0.x
		{"networkDeviceId", device, "networkDeviceId", []string{device}, 1},
		{"deviceId", device, "networkDeviceId", []string{device}, 1}, // v1.0.x
		{"networkDeviceIpAddress", "10.0.0.1", "networkDeviceIpAddress", []string{"10.0.0.1"}, 1},
		{"deviceId", "10.0.0.1", "networkDeviceIpAddress", []string{"10.0.0.1"}, 1}, // v1.0.x
		{"macAddress", "68:ca:e4:79:3f:20", "macAddress", []string{"68:ca:e4:79:3f:20"}, 1},
		{"issueName", "ap_down", "name", []string{"ap_down"}, 1},
		{"aiDriven", true, "aiDriven", []string{"true"}, 1},
		{"aiDriven", "false", "aiDriven", []string{"false"}, 3}, // v1.0.x
		{"isGlobal", true, "isGlobal", []string{"true"}, 1},
		{"siteId", []string{fakeUUID(6)}, "siteHierarchyId", []string{"*" + fakeUUID(6) + "*"}, 2},
		{"siteName", []string{"graz"}, "siteHierarchyId", []string{"*" + fakeUUID(6) + "*"}, 2},
	} {
		f := newFakeCC(t)
		f.AIDriven = map[string]bool{fakeUUID(1003): true}
		f.Issues[0]["additionalAttributes"] = []any{map[string]any{"key": "managementIpAddr", "value": "10.0.0.1"}}
		dr := f.runQuery(t, NewDatasource(), "u", map[string]any{c.field: c.value})
		if dr.Error != nil || frameRows(dr) != c.rows {
			t.Errorf("%s=%v: %d rows, error %v; want %d", c.field, c.value, frameRows(dr), dr.Error, c.rows)
		}
		reqs := f.Requests(epIssues)
		if len(reqs) != 1 || !slices.Equal(reqs[0].Query[c.param], c.want) {
			t.Errorf("%s=%v: requests %v, want %s=%v", c.field, c.value, reqs, c.param, c.want)
		}
	}
}
