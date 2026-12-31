package backend

// Memory of whole queries, including the JSON encoding of the result (finding N5 of
// the final review of 1.4.0). Without a site type, a site health query holds the
// rows of two lists.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
)

// pagedServer serves pages full pages of rows with the given fields, for each site
// type. Each row has its own ID.
func pagedServer(t *testing.T, pages int, idField, fields string) string {
	return revServer(t, func(w http.ResponseWriter, r *http.Request) {
		var limit, offset int
		_, _ = fmt.Sscan(r.URL.Query().Get("limit"), &limit)
		_, _ = fmt.Sscan(r.URL.Query().Get("offset"), &offset)
		_, _ = io.WriteString(w, `{"response":[`)
		if offset <= pages*limit {
			for i := range limit {
				if i > 0 {
					_, _ = io.WriteString(w, ",")
				}
				_, _ = fmt.Fprintf(w, `{"%s":"%s-%d"%s}`, idField, r.URL.Query().Get("siteType"), offset+i, fields)
			}
		}
		_, _ = io.WriteString(w, `]}`)
	}).URL
}

func manyFields(n int, value string) string {
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, `,"f%03d":%s`, i, value)
	}
	return b.String()
}

// queryAndEncode runs a query and encodes the result as the SDK does for Grafana.
func queryAndEncode(t *testing.T, url, query string) (dr backend.DataResponse, size int, peak uint64) {
	peak = peakHeap(func() {
		dr = secQuery(context.Background(), NewDatasource(), secPC(1, 1, "u", url, false, tokenOnly), query)
		for _, f := range dr.Frames {
			b, err := f.MarshalJSON()
			if err != nil {
				t.Error(err)
			}
			size += len(b)
		}
	})
	return dr, size, peak
}

func TestSec_N5_MemoryOfAllSiteTypes(t *testing.T) {
	str := func(n int) string { return `"` + strings.Repeat("v", n) + `"` }
	payloads := []struct {
		name   string
		pages  int
		fields string
		types  []string
	}{
		// The payloads of the review. "" reads AREA and BUILDING. The last one was the
		// worst (346 MiB) and runs with every site type; with -race each run takes seconds.
		{"190 short texts, 70 pages", 70, manyFields(190, str(1)), []string{"", "AREA"}},
		{"60 short texts, 190 pages", 190, manyFields(60, str(1)), []string{"", "AREA"}},
		{"190 long texts, 20 pages", 20, manyFields(190, str(200)), []string{"", "AREA", "BUILDING", "FLOOR"}},
		// Just below or above a limit of this version.
		{"190 long texts, 5 pages", 5, manyFields(190, str(200)), []string{""}},
		{"56 numbers, 165 pages", 165, manyFields(56, "1.2345678901234567"), []string{""}},
		{"4 texts, 200 pages", 200, manyFields(4, str(230)), []string{""}},
		{"1 long text, 6 pages", 6, manyFields(1, str(35000)), []string{""}},
		{"control characters", 10, manyFields(1, `"`+strings.Repeat(`\u0001`, 6000)+`"`), []string{"AREA"}},
		{"characters that JSON escapes", 45, manyFields(1, `"`+strings.Repeat(`<`, 9000)+`"`), []string{""}},
	}
	// One text in as many columns as possible: metrics match in any case.
	var variants []string
	for i := range maxMetrics {
		name := []byte("ffffffff")
		for bit := range name {
			if i>>bit&1 == 1 {
				name[bit] = 'F'
			}
		}
		variants = append(variants, string(name))
	}
	metrics, _ := json.Marshal(variants)

	worst := uint64(0)
	run := func(name, url, query string) {
		dr, size, peak := queryAndEncode(t, url, query)
		worst = max(worst, peak)
		t.Logf("%s, %.60s: peak heap %d MiB, %d rows, %d KiB of JSON, error %v", name, query, peak>>20, frameRows(dr), size>>10, dr.Error)
		if peak > maxTestHeap {
			t.Errorf("%s, %.60s: peak heap %d MiB", name, query, peak>>20)
		}
	}
	for _, p := range payloads {
		url := pagedServer(t, p.pages, "siteId", p.fields)
		for _, siteType := range p.types {
			run(p.name, url, `{"queryType":"siteHealth","siteType":"`+siteType+`"}`)
		}
	}
	url := pagedServer(t, 200, "siteId", `,"ffffffff":"`+strings.Repeat("v", 1000)+`"`)
	run("one text in 200 columns", url, `{"queryType":"siteHealth","metrics":`+string(metrics)+`}`)
	url = pagedServer(t, 100, "siteId", "")
	run("200 empty columns", url, `{"queryType":"siteHealth","metrics":`+string(metrics)+`}`)
	url = pagedServer(t, 200, "siteId", `,"ffffffff":"v"`)
	run("200 short columns, one site type", url, `{"queryType":"siteHealth","siteType":"AREA","metrics":`+string(metrics)+`}`)

	// The site health summaries: at most 41 pages are read. The payloads fit just below
	// and above the limits.
	const floors = `{"queryType":"siteHealth","siteType":"floor"`
	run("summaries, all columns, 40 pages", pagedServer(t, 40, "id", summaryFields("1.2345678901234567")), floors+`}`)
	run("summaries, large rows, 40 pages", pagedServer(t, 40, "id", manyFields(190, str(100))), floors+`}`)
	run("summaries, one text in 200 columns, 40 pages", pagedServer(t, 40, "id", `,"ffffffff":"`+strings.Repeat("v", 1000)+`"`), floors+`,"metrics":`+string(metrics)+`}`)
	run("summaries, all columns, 500 pages", pagedServer(t, 500, "id", summaryFields("1.2345678901234567")), floors+`}`)
	run("summaries, long texts", pagedServer(t, 60, "id", manyFields(190, str(200))), floors+`}`)
	run("summaries, short texts", pagedServer(t, 450, "id", manyFields(60, str(1))), floors+`}`)
	run("summaries, one text in 200 columns", pagedServer(t, 500, "id", `,"ffffffff":"`+strings.Repeat("v", 1000)+`"`), floors+`,"metrics":`+string(metrics)+`}`)
	run("summaries, long paths", pagedServer(t, 100, "id", `,"siteHierarchy":"`+strings.Repeat("v/", 4000)+`x"`), floors+`}`)

	// Issues: at most 1000 rows.
	url = pagedServer(t, 40, "issueId", `,"name":`+str(40000)+`,"description":`+str(20000))
	run("issues with long texts", url, `{"limit":1000}`)
	url = pagedServer(t, 40, "issueId", manyFields(1500, "0"))
	run("issues with many fields", url, `{"limit":1000}`)
	t.Logf("highest peak heap: %d MiB", worst>>20)
}

// summaryFields has all fields of a site health summary with the same value.
func summaryFields(value string) string {
	var b strings.Builder
	for _, name := range fakeSummaryAttributes {
		if !strings.HasPrefix(name, "site") && name != "id" {
			fmt.Fprintf(&b, `,"%s":%s`, name, value)
		}
	}
	return b.String()
}

// The site list stays in memory and goes to the browser as a whole.
func TestSec_N5_MemoryOfTheSiteList(t *testing.T) {
	for _, c := range []struct {
		name  string
		pages int
		text  string
	}{
		{"short", 85, "x"}, {"long", 14, strings.Repeat("v", 3000)}, {"escaped in JSON", 14, strings.Repeat("<", 500)}, {"too many", 200, "x"},
	} {
		url := pagedServer(t, c.pages, "id", `,"name":"`+c.text+`"`)
		var resp *backend.CallResourceResponse
		peak := peakHeap(func() {
			resp = secResource(context.Background(), NewDatasource(), secPC(1, 1, "u", url, false, tokenOnly), "GET", "sites", "sites")
		})
		t.Logf("%s: peak heap %d MiB, status %d, %d KiB of JSON", c.name, peak>>20, resp.Status, len(resp.Body)>>10)
		if tooMany := c.name == "too many"; peak > maxTestHeap || (resp.Status == http.StatusOK) == tooMany {
			t.Errorf("%s: peak heap %d MiB, status %d", c.name, peak>>20, resp.Status)
		}
	}
}

// A system with 10,000 sites, the most that Cisco supports, must not hit a limit.
// The rows have the fields of a real answer (lab, Catalyst Center 2.3.7), here all
// with values and long names.
func TestLimits_LargestSupportedSystemFits(t *testing.T) {
	name := `Global/` + strings.Repeat("Long area name/", 10) + `Building`
	id := `aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee`
	health := `,"siteName":"` + name + `","parentSiteId":"` + id + `","parentSiteName":"` + name + `","siteType":"building"` +
		manyFields(47, "100") + `,"applicationHealthStats":{"appTotalCount":0,"businessRelevantAppCount":{"poor":0,"fair":0,"good":0}}`
	// 5,000 areas and 5,000 buildings.
	dr, size, peak := queryAndEncode(t, pagedServer(t, 100, "siteId", health), `{"queryType":"siteHealth"}`)
	t.Logf("site health: %d rows, %d KiB of JSON, peak heap %d MiB", frameRows(dr), size>>10, peak>>20)
	if dr.Error != nil || frameRows(dr) != 10000 || frameHasNotice(dr, "missing") || frameHasNotice(dr, "not complete") {
		t.Errorf("site health: %d rows, error %v", frameRows(dr), dr.Error)
	}

	summary := `,"siteType":"building","siteHierarchy":"` + name + `","siteHierarchyId":"/` + strings.Repeat(id+"/", 11) + `"` + summaryFields("100")
	// The site health summaries allow 800 sites per query (ADR-0018). More is an error.
	for pages, rows := range map[int]int{maxSummaryPages: maxSummaryRows, 500: 0} {
		dr, size, peak = queryAndEncode(t, pagedServer(t, pages, "id", summary), `{"queryType":"siteHealth","siteType":["building","floor"]}`)
		t.Logf("site health summaries, %d pages: %d rows, %d KiB of JSON, peak heap %d MiB", pages, frameRows(dr), size>>10, peak>>20)
		if (dr.Error != nil) != (rows == 0) || frameRows(dr) != rows || peak > maxTestHeap {
			t.Errorf("site health summaries, %d pages: %d rows, peak heap %d MiB, error %v", pages, frameRows(dr), peak>>20, dr.Error)
		}
	}

	site := `,"name":"Building","parentId":"` + id + `","nameHierarchy":"` + name + `","type":"building","siteHierarchyId":"` + strings.Repeat(id+"/", 11) + `"`
	url := pagedServer(t, 20, "id", site)
	resp := secResource(context.Background(), NewDatasource(), secPC(1, 1, "u", url, false, tokenOnly), "GET", "sites", "sites")
	var sites []Site
	if err := json.Unmarshal(resp.Body, &sites); err != nil || len(sites) != 10000 {
		t.Errorf("site list: status %d, %d sites, %v, %.100s", resp.Status, len(sites), err, resp.Body)
	}

	issue := `,"name":"` + strings.Repeat("n", 200) + `","description":"` + strings.Repeat("d", 5000) + `","additionalAttributes":[` +
		strings.TrimSuffix(strings.Repeat(`{"key":"some key","value":"some value"},`, 300), ",") + `]` + manyFields(40, "1")
	dr, size, _ = queryAndEncode(t, pagedServer(t, 100, "issueId", issue), `{"limit":1000}`)
	if dr.Error != nil || frameRows(dr) != 1000 {
		t.Errorf("issues: %d rows, %d KiB of JSON, error %v", frameRows(dr), size>>10, dr.Error)
	}
}
