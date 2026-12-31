package backend

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
)

// A selected site includes the sites below it (ADR-0011). Both spellings of
// siteHierarchyId that the specification has must work.
func TestIssues_SiteFilterIncludesSitesBelow(t *testing.T) {
	for _, plain := range []bool{false, true} {
		for _, c := range []struct {
			sites []string
			rows  int
		}{
			{[]string{"Global/Österreich"}, 5},
			{[]string{"Global/Österreich/Wien"}, 2},                                      // area: building and floor
			{[]string{"Global/Österreich/Wien/HQ"}, 2},                                   // building and its floor
			{[]string{"Global/Österreich/Wien/HQ/Floor 1"}, 1},                           // the floor only
			{[]string{"Global/Österreich/Graz/HQ"}, 1},                                   // not the HQ in Wien
			{[]string{"Global/Österreich/Graz", "Global/Österreich/Wien/HQ/Floor 1"}, 4}, // OR
			{[]string{"Global/Österreich/Graz", "Global/Österreich/Graz/HQ"}, 3},         // no duplicates
		} {
			f := newFakeCC(t)
			f.PlainHierarchyIDs = plain
			f.Issues = append(f.defaultIssues(), f.issue(5, f.site("Global/Österreich/Graz"), "x", "X", "P4", "active", "application", "app"))
			var ids []string
			for _, s := range c.sites {
				ids = append(ids, f.site(s).ID)
			}
			dr := f.runQuery(t, NewDatasource(), "u", map[string]any{"siteId": ids})
			if dr.Error != nil || frameRows(dr) != c.rows || dr.Frames[0].Meta != nil {
				t.Errorf("plain=%v %v: %d rows, want %d; error %v", plain, c.sites, frameRows(dr), c.rows, dr.Error)
			}
			for _, r := range f.Requests(epIssues) {
				if r.Query.Has("siteId") || len(r.Query["siteHierarchyId"]) != len(ids) {
					t.Errorf("request %v", r.Query)
				}
			}
		}
	}
}

func TestIssues_SiteFilterSpecialCases(t *testing.T) {
	wien, global := fakeUUID(3), fakeUUID(1)
	const (
		linz    = "00000000-0000-4000-8000-00000000000a"
		missing = "99d370e2-dad1-41c2-9730-e08f62cb53a0"
		unknown = "not in the site list"
	)
	for _, c := range []struct {
		name     string
		ids      []string
		siteList int
		want     []string // siteHierarchyId
		rows     int
		notice   string
	}{
		// Global has no hierarchy ID in the site list, and an issue may have no site.
		{"Global", []string{global}, 0, nil, 6, ""},
		{"Global and another site", []string{wien, global}, 0, nil, 6, ""},
		{"all value of a variable", []string{"*"}, 0, nil, 6, ""},
		{"deleted site", []string{missing}, 0, []string{"*" + missing + "*"}, 0, "1 of 1 selected sites"},
		{"one of two is deleted", []string{wien, missing}, 0, []string{"*" + wien + "*", "*" + missing + "*"}, 2, "1 of 2 selected sites"},
		// Without the list the filter is the same. Nobody can tell if a site is missing.
		{"site list is down", []string{wien}, http.StatusBadGateway, []string{"*" + wien + "*"}, 2, ""},
		// A part of an ID must not match many sites.
		{"not an ID", []string{"0"}, 0, []string{"0"}, 0, unknown},
		{"undefined variable", []string{"$site"}, 0, []string{"$site"}, 0, unknown},
		{"not an ID, site list is down", []string{"0"}, http.StatusBadGateway, []string{"0"}, 0, ""},
		{"upper case", []string{strings.ToUpper(linz)}, 0, []string{"*" + linz + "*"}, 1, ""},
	} {
		f := newFakeCC(t)
		f.Sites = append(f.Sites, fakeSite{ID: linz, ParentID: fakeUUID(2), Name: "Linz", Type: "area"})
		noSite := f.issue(6, f.site("Global"), "y", "Y", "P4", "active", "application", "app")
		for _, name := range []string{"siteId", "siteHierarchyId", "siteName", "siteHierarchy"} {
			delete(noSite, name)
		}
		f.Issues = append(f.defaultIssues(), f.issue(5, f.site("Global/Österreich/Linz"), "x", "X", "P4", "active", "application", "app"), noSite)
		f.SetStatus(epSites, c.siteList)
		dr := f.runQuery(t, NewDatasource(), "u", map[string]any{"siteId": c.ids})
		if dr.Error != nil || frameRows(dr) != c.rows {
			t.Errorf("%s: %d rows, error %v; want %d", c.name, frameRows(dr), dr.Error, c.rows)
			continue
		}
		if frameHasNotice(dr, unknown) != (c.notice != "") || c.notice != "" && !frameHasNotice(dr, c.notice) {
			t.Errorf("%s: notices %+v, want %q", c.name, dr.Frames[0].Meta, c.notice)
		}
		for _, r := range f.Requests(epIssues) {
			if r.Query.Has("siteId") || !slices.Equal(r.Query["siteHierarchyId"], c.want) {
				t.Errorf("%s: request %v, want %v", c.name, r.Query, c.want)
			}
		}
	}
}

// The site list only improves the filter, so a slow one must not hold up the issues.
func TestIssues_SlowSiteListDoesNotBlockTheFilter(t *testing.T) {
	release := make(chan struct{})
	srv := revServer(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/sites") {
			select {
			case <-release:
			case <-r.Context().Done():
			}
		}
		_, _ = fmt.Fprint(w, `{"response":[]}`)
	})
	defer close(release)
	start := time.Now()
	dr := secQuery(context.Background(), NewDatasource(), secPC(1, 1, "u", srv.URL, false, tokenOnly), `{"siteId":["`+fakeUUID(3)+`"]}`)
	if d := time.Since(start); dr.Error != nil || d > siteLookupTimeout+2*time.Second {
		t.Errorf("the query took %v, error %v", d, dr.Error)
	}
}
