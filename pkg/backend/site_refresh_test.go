package backend

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// The site service hangs while an old list is in the cache.
func TestSites_HangingRefreshDoesNotDelayQueries(t *testing.T) {
	var hang, siteRequests atomic.Int32
	release := make(chan struct{})
	srv := revServer(t, func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/sites") {
			_, _ = io.WriteString(w, `{"response":[]}`)
			return
		}
		siteRequests.Add(1)
		name := "Old"
		if hang.Load() != 0 {
			name = "New"
			select {
			case <-release:
			case <-r.Context().Done():
				return
			}
		}
		_, _ = fmt.Fprintf(w, `{"response":[{"id":%q,"name":%q,"type":"area"}]}`, fakeUUID(3), name)
	})
	ds, pc := NewDatasource(), secPC(1, 1, "u", srv.URL, false, tokenOnly)
	run := func(q string) time.Duration {
		start := time.Now()
		if dr := secQuery(context.Background(), ds, pc, q); dr.Error != nil {
			t.Errorf("%s: %v", q, dr.Error)
		}
		return time.Since(start)
	}
	byID, byName := `{"siteId":["`+fakeUUID(3)+`"]}`, `{"siteName":["Old"]}`
	run(byID)
	inst, err := ds.instance(context.Background(), pc)
	if err != nil {
		t.Fatal(err)
	}
	inst.sites.mu.Lock()
	inst.sites.lastRefresh = time.Now().Add(-inst.sites.cacheTTL - time.Minute)
	inst.sites.mu.Unlock()
	hang.Store(1)

	if d := run(byID); d > staleListWait+time.Second {
		t.Errorf("the first query took %v", d)
	}
	start := time.Now()
	for range 10 {
		run(byID)
		run(byName)
	}
	if d := time.Since(start); d > time.Second {
		t.Errorf("20 more queries took %v", d)
	}
	if n := siteRequests.Load(); n != 2 {
		t.Errorf("%d site list requests, want 2", n)
	}

	// The refresh goes on in the background and its result is used.
	close(release)
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if name, _ := inst.sites.GetSiteName(context.Background(), fakeUUID(3)); name == "New" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the new site list was not stored")
		}
	}
}
