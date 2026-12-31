package backend

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"testing"
	"time"
)

// savedAnswer is what a site health query gave: the requests to Catalyst Center and the
// frame, without notices.
type savedAnswer struct {
	Requests []string `json:"requests"`
	Error    string   `json:"error,omitempty"`
	Columns  []string `json:"columns,omitempty"` // name and type
	Values   []string `json:"values,omitempty"`  // one JSON list per column
}

// savedQueries are site health queries that the editor of 1.5.0 can save, or that its
// documentation describes.
func savedQueries() map[string]string {
	id := fakeUUID
	filters := map[string]string{
		"no filter":               ``,
		"Global":                  `,"siteId":["` + id(1) + `"],"siteName":["Global"]`,
		"area":                    `,"siteId":["` + id(2) + `"],"siteName":["Österreich"]`,
		"HQ of Wien, also a name": `,"siteId":["` + id(4) + `"],"siteName":["HQ"]`,
		"HQ of Wien, ID only":     `,"siteId":["` + id(4) + `"]`,
		"building and floor":      `,"siteId":["` + id(4) + `","` + id(5) + `"],"siteName":["HQ","Floor 1"]`,
		"floor":                   `,"siteId":["` + id(5) + `"],"siteName":["Floor 1"]`,
		"deleted site":            `,"siteId":["` + id(99) + `"]`,
		"missing variable":        `,"siteId":["$site"],"siteName":["$site"]`,
		"name":                    `,"siteName":["Wien"]`,
		"two sites with the name": `,"siteName":["HQ"]`,
		"path":                    `,"siteName":["Global/Österreich/Wien/HQ"]`,
		"unknown name":            `,"siteName":["Nowhere"]`,
		"All Sites":               `,"siteName":["All Sites"]`,
		"All Buildings":           `,"siteName":["All Buildings"]`,
		"parent name":             `,"parentSiteName":"Österreich"`,
		"parent ID":               `,"parentSiteId":"` + id(6) + `"`,
		"site and parent":         `,"siteName":["HQ"],"parentSiteName":"Graz"`,
		"empty strings":           `,"siteId":"","siteName":"","parentSiteName":"","parentSiteId":""`,
	}
	metrics := map[string]string{
		"all metrics": ``,
		"counts":      `,"metrics":["clientCount","numberOfClients","numberOfWiredClients","totalNumberOfConnectedWiredClients","numberOfNetworkDevice","healthyNetworkDevicePercentage"]`,
		"score":       `,"metrics":["networkHealthAverage","applicationHealth","parentSiteName"]`,
	}
	types := map[string]string{"": ``, ", AREA": `,"siteType":"AREA"`, ", BUILDING": `,"siteType":"BUILDING"`}
	out := map[string]string{}
	for f, filter := range filters {
		for m, metric := range metrics {
			for ty, siteType := range types {
				out[f+", "+m+ty] = `{"queryType":"siteHealth"` + filter + metric + siteType + `}`
			}
		}
	}
	return out
}

// newSavedCC has two buildings and two floors with the same names, and enough buildings
// for a second page.
func newSavedCC(t *testing.T) *healthCC {
	c := newHealthCC(t, 0, 0, 0)
	c.totals = true
	c.add(1, "Österreich", "area") // 2
	c.add(2, "Wien", "area")       // 3
	c.add(3, "HQ", "building")     // 4
	c.add(4, "Floor 1", "floor")   // 5
	c.add(2, "Graz", "area")       // 6
	c.add(6, "HQ", "building")     // 7
	c.add(7, "Floor 1", "floor")   // 8
	for n := range 60 {
		c.add(6, fmt.Sprint("Branch ", n), "building")
	}
	return c
}

func answerOf(t *testing.T, c *healthCC, query string, from, to time.Time) savedAnswer {
	c.take()
	dr := c.askRange(context.Background(), NewDatasource(), query, from, to)
	a := savedAnswer{Requests: c.requests()}
	if dr.Error != nil {
		a.Error = dr.Error.Error()
		return a
	}
	for _, f := range dr.Frames[0].Fields {
		a.Columns = append(a.Columns, f.Name+":"+f.Type().String())
		values := make([]any, f.Len())
		for i := range values {
			values[i], _ = f.ConcreteAt(i)
			if f.NilAt(i) {
				values[i] = nil
			}
		}
		b, err := json.Marshal(values)
		if err != nil {
			t.Fatal(err)
		}
		a.Values = append(a.Values, string(b))
	}
	return a
}

// Saved panels and alert rules of 1.5.0 must get the same rows, columns and values from
// the same requests (ADR-0018). The files were recorded with the code of 1.5.0:
// RECORD_1_5_0=1 go test ./pkg/backend -run Of150
// in a checkout of v1.5.0 with this file and healthcc_test.go. Never record them with a
// later version.
func TestSiteHealth_SavedQueriesOf150(t *testing.T) {
	compareWith150(t, "testdata/site_health_1.5.0.json", savedQueries(), 86)
}

// A typed "*" has no meaning that it did not have in 1.5.0, alone and next to other
// values (ADR-0017).
func TestFilters_StarOf150(t *testing.T) {
	compareWith150(t, "testdata/star_1.5.0.json", starQueries(), 6)
}

// starQueries have the value "*" in each filter.
func starQueries() map[string]string {
	hq := fakeUUID(4)
	out := map[string]string{}
	for name, filter := range map[string]string{
		"ID":                     `"siteId":["*"]`,
		"ID as text":             `"siteId":" * "`,
		"ID and label":           `"siteId":["*"],"siteName":["*"]`,
		"ID and name":            `"siteId":["*"],"siteName":["HQ"]`,
		"ID after another":       `"siteId":["` + hq + `","*"]`,
		"ID before another":      `"siteId":["*","` + hq + `"]`,
		"ID next to a floor":     `"siteId":["*","` + fakeUUID(5) + `"]`,
		"ID, another and labels": `"siteId":["` + hq + `","*"],"siteName":["HQ","*"]`,
		"ID and parent":          `"siteId":["*"],"parentSiteName":"Graz"`,
		"name":                   `"siteName":["*"]`,
		"name after another":     `"siteName":["Wien","*"]`,
		"parent name":            `"parentSiteName":"*"`,
		"parent ID":              `"parentSiteId":"*"`,
	} {
		for ty, siteType := range map[string]string{"": ``, ", BUILDING": `,"siteType":"BUILDING"`} {
			out["health, "+name+ty] = `{"queryType":"siteHealth","metrics":["networkHealthAverage","numberOfClients"],` + filter + siteType + `}`
		}
		out["issues, "+name] = `{` + filter + `}`
	}
	for _, field := range []string{"macAddress", "networkDeviceId", "networkDeviceIpAddress", "issueName"} {
		for _, text := range []string{"*", " * ", "68:*", "x,*", "*,x", "x, *", "*,*"} {
			out["issues, "+field+" "+text] = fmt.Sprintf(`{%q:%q}`, field, text)
		}
	}
	for field, value := range map[string]string{"priority": "P2", "status": "RESOLVED"} {
		for _, list := range []string{`["*"]`, `"*"`, `["*","` + value + `"]`, `["` + value + `","*"]`, `["*","x"]`} {
			out["issues, "+field+" "+list] = fmt.Sprintf(`{%q:%s}`, field, list)
		}
	}
	for _, field := range []string{"severity", "issueStatus", "deviceId"} {
		out["issues, "+field] = fmt.Sprintf(`{%q:"*"}`, field)
	}
	return out
}

// compareWith150 compares the answers to the queries with the recorded ones in file. At
// least minWithRows of them must have rows.
func compareWith150(t *testing.T, file string, queries map[string]string, minWithRows int) {
	now := time.Now()
	c := newSavedCC(t)
	got := map[string]savedAnswer{}
	for name, q := range queries {
		got[name] = answerOf(t, c, q, now.Add(-6*time.Hour), now)
	}
	got["history"] = answerOf(t, c, `{"queryType":"siteHealth"}`, now.Add(-48*time.Hour), now.Add(-24*time.Hour))

	if os.Getenv("RECORD_1_5_0") != "" {
		b, err := json.MarshalIndent(got, "", " ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, append(b, '\n'), 0o600); err != nil {
			t.Fatal(err)
		}
		return
	}
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var want map[string]savedAnswer
	if err := json.Unmarshal(b, &want); err != nil {
		t.Fatal(err)
	}
	if len(want) != len(got) {
		t.Errorf("%d recorded answers, %d queries", len(want), len(got))
	}
	withRows := 0
	for name, w := range want {
		if len(w.Values) > 0 {
			withRows++
		}
		if g := got[name]; !reflect.DeepEqual(g, w) {
			t.Errorf("%s:\n got %.600s\nwant %.600s", name, fmt.Sprintf("%+v", g), fmt.Sprintf("%+v", w))
		}
	}
	if withRows < minWithRows {
		t.Errorf("only %d of %d recorded answers have rows", withRows, len(want))
	}
}
