package backend

// Small answers that need a lot of memory (finding R2 of the review of 1.4.0). A
// limit on the size of a body is not enough: "0," or "{}," is 2 or 3 bytes on the
// wire (less with gzip) and up to 300 bytes as a decoded element.

import (
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"net/http"
	"runtime"
	"runtime/metrics"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// maxTestHeap is the limit for one request. GitHub's runners have 16 GiB, but the
// plugin shares the host with Grafana.
const maxTestHeap = 200 << 20

// peakHeap returns the highest heap size while f runs, including garbage that is
// not collected yet.
func peakHeap(f func()) uint64 {
	runtime.GC()
	var peak uint64
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		heap := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}
		for {
			metrics.Read(heap)
			peak = max(peak, heap[0].Value.Uint64())
			select {
			case <-stop:
				return
			case <-time.After(2 * time.Millisecond):
			}
		}
	}()
	f()
	close(stop)
	<-done
	return peak
}

// gzipRepeat returns start, item repeated up to size bytes, and end, compressed.
func gzipRepeat(start, item, end string, size int) []byte {
	var z bytes.Buffer
	zw := gzip.NewWriter(&z)
	_, _ = io.WriteString(zw, start)
	chunk := strings.Repeat(item, 1000)
	for n := 0; n+len(chunk) <= size; n += len(chunk) {
		_, _ = io.WriteString(zw, chunk)
	}
	_, _ = io.WriteString(zw, end)
	_ = zw.Close()
	return z.Bytes()
}

func TestSec_R2_SmallAnswerNeedsLittleMemory(t *testing.T) {
	const kb = 1 << 10
	payloads := []struct {
		name             string
		start, item, end string
		status           int
	}{
		{"numbers", `{"response":[`, `0,`, `{}]}`, 200},
		{"empty objects", `{"response":[`, `{},`, `{}]}`, 200},
		{"plain array", `[`, `{},`, `{}]`, 200},
		{"null", `{"response":[`, `null,`, `{}]}`, 200},
		{"one object with a long list", `{"response":[{"siteId":"1","a":[`, `0,`, `0]}]}`, 200},
		{"one object with nested objects", `{"response":[{"siteId":"1","a":[`, `{"":{}},`, `0]}]}`, 200},
		{"one object with many fields", `{"response":[{`, `"siteId":0,`, `"a":0}]}`, 200},
		{"list before the response", `{"x":[`, `{},`, `{}],"response":[]}`, 200},
		{"error with a list", `{"response":[`, `{},`, `{}]}`, 500},
		{"error with many codes", `{"response":[`, `{"errorCode":1},`, `{}]}`, 500},
	}
	calls := map[string]func(ds *Datasource, base string) string{
		"sites": func(ds *Datasource, base string) string {
			return string(secResource(context.Background(), ds, secPC(1, 1, "u", base, false, tokenOnly), "GET", "sites", "sites").Body)
		},
		"issues resource": func(ds *Datasource, base string) string {
			return string(secResource(context.Background(), ds, secPC(1, 1, "u", base, false, tokenOnly), "GET", "issues", "issues").Body)
		},
		"issues": func(ds *Datasource, base string) string {
			return fmt.Sprint(secQuery(context.Background(), ds, secPC(1, 1, "u", base, false, tokenOnly), `{}`).Error)
		},
		"siteHealth": func(ds *Datasource, base string) string {
			return fmt.Sprint(secQuery(context.Background(), ds, secPC(1, 1, "u", base, false, tokenOnly), `{"queryType":"siteHealth","siteType":"AREA"}`).Error)
		},
	}
	// The second size is the body that the review used.
	for _, size := range []int{maxBodyBytes - kb, 32<<20 - kb} {
		for i, p := range payloads {
			if size > maxBodyBytes && i > 1 {
				break // all are refused at the same point
			}
			wire := gzipRepeat(p.start, p.item, p.end, size)
			srv := revServer(t, func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Encoding", "gzip")
				w.WriteHeader(p.status)
				_, _ = w.Write(wire)
			})
			for name, call := range calls {
				t.Run(fmt.Sprintf("%dMiB/%s/%s", (size+kb)>>20, p.name, name), func(t *testing.T) {
					var result string
					peak := peakHeap(func() { result = call(NewDatasource(), srv.URL) })
					t.Logf("%d bytes on the wire, peak heap %d MiB, result %.80q", len(wire), peak>>20, result)
					if peak > maxTestHeap {
						t.Errorf("%d KiB on the wire need %d MiB of heap for one request", len(wire)>>10, peak>>20)
					}
				})
			}
		}
	}
}

// Many full pages of rows with as many fields as fit: the limit for all pages of a
// list must end this, not the memory.
func TestSec_R2_ManyFields(t *testing.T) {
	for _, c := range []struct{ rows, fields int }{{siteHealthPageSize, 2000}, {8, 120000}} {
		var fields strings.Builder
		for i := range c.fields {
			fmt.Fprintf(&fields, `,"%x":0`, i)
		}
		var n atomic.Int64
		srv := revServer(t, func(w http.ResponseWriter, _ *http.Request) {
			page := n.Add(1)
			_, _ = io.WriteString(w, `{"response":[`)
			for i := range c.rows {
				if i > 0 {
					_, _ = io.WriteString(w, ",")
				}
				_, _ = fmt.Fprintf(w, `{"siteId":"%d-%d"%s}`, page, i, fields.String())
			}
			_, _ = io.WriteString(w, `]}`)
		})
		var err error
		peak := peakHeap(func() {
			err = secQuery(context.Background(), NewDatasource(), secPC(1, 1, "u", srv.URL, false, tokenOnly), `{"queryType":"siteHealth","siteType":"AREA"}`).Error
		})
		t.Logf("%d rows with %d fields: %d pages, peak heap %d MiB, error %v", c.rows, c.fields, n.Load(), peak>>20, err)
		if err == nil || !strings.Contains(err.Error(), "more data than the plugin accepts") || peak > maxTestHeap {
			t.Errorf("%d rows with %d fields: %d pages, peak heap %d MiB, error %v", c.rows, c.fields, n.Load(), peak>>20, err)
		}
	}
}

func TestDecodeList_StopsAtTheLimitAndRejectsOtherElements(t *testing.T) {
	list := func(body string, limit int) (int, error) {
		p, err := decodeList(apiIssues, &response{body: []byte(body)}, limit, fieldDecoder())
		return len(p.items), err
	}
	// The rest after the needed elements is not read, so it is not checked either.
	if n, err := list(`{"response":[{"a":1},{"a":2},broken`, 2); n != 2 || err != nil {
		t.Errorf("stop at the limit: %d, %v", n, err)
	}
	for _, body := range []string{`{"response":[0]}`, `{"response":[{},"x"]}`, `{"response":[null]}`, `[[]]`, `[true]`, `{"response":[{}]} x`, `{"response":[{}],"x":}`} {
		if n, err := list(body, 10); err == nil {
			t.Errorf("%s: %d elements, want an error", body, n)
		}
	}
	if _, err := list(`[{"a":"`+strings.Repeat("x", maxItemBytes)+`"}]`, 10); err == nil || !strings.Contains(err.Error(), "more data than the plugin accepts") {
		t.Errorf("huge element: %v", err)
	}
	// Lists and objects inside an element have no column. The name stays.
	p, err := decodeList(apiSiteHealth, &response{body: []byte(`[{"s":"x","n":1.5,"b":true,"z":null,"l":[1],"o":{"a":1}}]`)}, 10, fieldDecoder())
	if err != nil || fmt.Sprint(p.items) != `[map[b:true l:<nil> n:1.5 o:<nil> s:x z:<nil>]]` {
		t.Errorf("fields: %v, %v", p.items, err)
	}
}

// A page can repeat although its rows have no ID, or although one row without an
// ID looks new each time.
func TestSec_R5_RepeatedPagesAreDetected(t *testing.T) {
	for name, item := range map[string]string{
		"no IDs":     `{"x":1}`,
		"one has no": `{"siteId":"1","t":%[1]d},{"t":%[1]d}`,
	} {
		var n atomic.Int64
		srv := revServer(t, func(w http.ResponseWriter, r *http.Request) {
			page := n.Add(1)
			var limit int
			_, _ = fmt.Sscan(r.URL.Query().Get("limit"), &limit)
			it := strings.ReplaceAll(item, "%[1]d", fmt.Sprint(page))
			_, _ = io.WriteString(w, `{"response":[`+strings.TrimSuffix(strings.Repeat(it+",", limit), ",")+`]}`)
		})
		dr := secQuery(context.Background(), NewDatasource(), secPC(1, 1, "u", srv.URL, false, tokenOnly), `{"queryType":"siteHealth","siteType":"AREA"}`)
		if n.Load() != 2 || frameRows(dr) > siteHealthPageSize || !frameHasNotice(dr, "not complete") {
			t.Errorf("%s: %d requests, %d rows, error %v; want 2 requests and the rows of one page", name, n.Load(), frameRows(dr), dr.Error)
		}
	}
}
