package backend

// Benchmarks for the hot path of an issues query. The first group was added for
// v1.0.5 and lost in a later merge. Run:
//
//	go test -run '^$' -bench . ./pkg/backend

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	log "github.com/grafana/grafana-plugin-sdk-go/backend/log"
)

func benchmarkIssues(n int) []map[string]any {
	items := make([]map[string]any, n)
	for i := range items {
		items[i] = map[string]any{
			"issueId":   fmt.Sprintf("ID-%d", i),
			"name":      "Issue Name",
			"timestamp": float64(1678886400000) + float64(i),
			"siteId":    "site-1",
			"priority":  "P1",
			"status":    "Open",
		}
	}
	return items
}

// decodeListTwice is the former way: decode as an envelope, then again as a
// plain array if the first attempt gave no items.
func decodeListTwice(body []byte) []map[string]any {
	var env IssuesEnvelope
	if err := json.Unmarshal(body, &env); err == nil && len(env.Response) > 0 {
		return env.Response
	}
	var arr []map[string]any
	_ = json.Unmarshal(body, &arr)
	return arr
}

func BenchmarkDecodeList(b *testing.B) {
	envelope, _ := json.Marshal(IssuesEnvelope{Response: benchmarkIssues(25)})
	array, _ := json.Marshal(benchmarkIssues(25))
	for _, c := range []struct {
		name string
		body []byte
	}{
		{"envelope25", envelope}, {"array25", array}, {"emptyEnvelope", []byte(`{"response": []}`)}, {"emptyArray", []byte(`[]`)},
	} {
		b.Run(c.name+"/former", func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				_ = decodeListTwice(c.body)
			}
		})
		b.Run(c.name+"/current", func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if _, err := decodeList(apiIssues, &response{status: 200, body: c.body}, 25, fieldDecoder()); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkDeriveExpiryFromJSON_RFC(b *testing.B) {
	body := tokenBody{ExpireTimeRFC: time.Now().Add(2 * time.Hour).Format(time.RFC3339)}
	b.ReportAllocs()
	for b.Loop() {
		_, _ = deriveExpiryFromJSON(body)
	}
}

func BenchmarkParseExpiryFromHeaders_ExpiresHeader(b *testing.B) {
	h := http.Header{}
	h.Set("Expires", time.Now().Add(2*time.Hour).Format(time.RFC1123))
	b.ReportAllocs()
	for b.Loop() {
		_, _ = parseExpiryFromHeaders(h)
	}
}

func benchmarkFake(b *testing.B, n int) *fakeCC {
	old := log.DefaultLogger
	log.DefaultLogger = log.NewNullLogger()
	f := newFakeCC(&testing.T{})
	f.addIssues(n, f.Sites[3])
	b.Cleanup(func() {
		f.srv.Close()
		log.DefaultLogger = old
	})
	return f
}

// Decoded issues to data frame.
func BenchmarkIssueFrame(b *testing.B) {
	for _, n := range []int{100, 1000} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			f := benchmarkFake(b, n)
			raw, _ := json.Marshal(f.Issues[:n])
			var issues []map[string]any
			_ = json.Unmarshal(raw, &issues)
			sites := NewSiteTranslator(nil)
			b.ReportAllocs()
			for b.Loop() {
				if rows, _ := IssueResponseToDataFrame(context.Background(), issues, "A", fakeTimeRange, sites).RowLen(); rows != n {
					b.Fatal(rows)
				}
			}
		})
	}
}

// A whole query with a cached token against the in-process fake. The numbers
// include the work of the fake.
func BenchmarkQueryData(b *testing.B) {
	for _, n := range []int{100, 1000} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			f := benchmarkFake(b, n)
			ds := NewDatasource()
			req := &backend.QueryDataRequest{PluginContext: f.pluginContext("b"), Queries: []backend.DataQuery{{
				RefID: "A", TimeRange: fakeTimeRange, JSON: fmt.Appendf(nil, `{"limit":%d}`, n)}}}
			b.ReportAllocs()
			for b.Loop() {
				r, err := ds.QueryData(context.Background(), req)
				if err != nil || r.Responses["A"].Error != nil || frameRows(r.Responses["A"]) != n {
					b.Fatal(err, r.Responses["A"].Error)
				}
			}
		})
	}
}
