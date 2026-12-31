package backend

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
)

// A server that repeats its first page. The site list is cut there, so a name
// that is in it once can exist again in the part that is missing.
func TestSiteNames_IncompleteListDoesNotPickASite(t *testing.T) {
	var sent []string
	srv := revServer(t, func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/sites") {
			sent = append(sent, r.URL.Query()["siteHierarchyId"]...)
			_, _ = io.WriteString(w, `{"response":[]}`)
			return
		}
		sites := []Site{{ID: fakeUUID(1), Name: "Global", Type: "global"}, {ID: fakeUUID(2), Name: "HQ", NameHierarchy: "Global/Wien/HQ", Type: "building"}}
		for n := 3; len(sites) < 500; n++ {
			sites = append(sites, Site{ID: fakeUUID(n), Name: fmt.Sprint("s", n), NameHierarchy: fmt.Sprint("Global/s", n), Type: "area"})
		}
		_ = json.NewEncoder(w).Encode(SiteEnvelope{Response: sites})
	})
	ds, pc := NewDatasource(), secPC(1, 1, "u", srv.URL, false, tokenOnly)
	for _, c := range []struct {
		name, want string // error
		sent       []string
	}{
		{"HQ", "site 'HQ' may be ambiguous: the site list is not complete", nil},
		{"No such site", "site 'No such site' not found; the site list is not complete", nil},
		{"Global/Wien/HQ", "", []string{"*" + fakeUUID(2) + "*"}},
		{"Global", "", nil}, // its name is its full path
	} {
		sent = nil
		dr := secQuery(context.Background(), ds, pc, fmt.Sprintf(`{"siteName":[%q]}`, c.name))
		if (dr.Error != nil) != (c.want != "") || c.want != "" && !strings.Contains(dr.Error.Error(), c.want) || !slices.Equal(sent, c.sent) {
			t.Errorf("%s: error %v, sent %q; want %q, %q", c.name, dr.Error, sent, c.want, c.sent)
		}
	}
}

// The notice counts the rows that are shown, and a known name without rows is
// "no data", not an error.
func TestSiteNames_SiteHealthNoticeIsTrue(t *testing.T) {
	const empty = "No site health data found"
	for _, c := range []struct {
		query, notice, err string
		rows               int
	}{
		{`"siteName":["HQ"]`, "2 sites are named 'HQ' in this result", "", 2},
		{`"siteName":["HQ"],"parentSiteName":"Graz"`, "", "", 1},
		// A floor has the name too, but the name does not select floors only.
		{`"siteName":["Wien"]`, "", "", 2}, // the area and its building
		{`"siteName":["HQ"],"siteType":"AREA"`, empty, "", 0},
		// The API of 1.6.0 has floors.
		{`"siteName":["Floor 1"]`, "2 sites are named 'Floor 1' in this result", "", 2},
		{`"siteName":["Floor 1"],"siteType":"AREA"`, empty, "", 0},
		{`"siteName":["Global/Österreich/Wien/HQ/Floor 1"]`, "", "", 1},
		{`"siteName":["No such site"]`, "", "site 'No such site' not found", 0},
		// Two sites with this path: the path cannot help.
		{`"siteName":["Global/Österreich/Graz/Lab"]`, "", "2 sites have this path; use the site ID", 0},
	} {
		f := newFakeCC(t)
		f.Sites = append(f.Sites,
			fakeSite{ID: fakeUUID(30), ParentID: fakeUUID(7), Name: "Wien", Type: "floor"},
			fakeSite{ID: fakeUUID(31), ParentID: fakeUUID(6), Name: "Lab", Type: "building"},
			fakeSite{ID: fakeUUID(32), ParentID: fakeUUID(2), Name: "Graz/Lab", Type: "building"})
		dr := secQuery(context.Background(), NewDatasource(), f.pluginContext("u"), `{"queryType":"siteHealth",`+c.query+`}`)
		if (dr.Error != nil) != (c.err != "") || c.err != "" && !strings.Contains(dr.Error.Error(), c.err) || frameRows(dr) != c.rows {
			t.Errorf("%s: %d rows, error %v; want %d, %q", c.query, frameRows(dr), dr.Error, c.rows, c.err)
			continue
		}
		if c.notice != "" && !frameHasNotice(dr, c.notice) || c.notice == "" && frameHasNotice(dr, "sites are named") {
			t.Errorf("%s: meta %+v, want notice %q", c.query, dr.Frames[0].Meta, c.notice)
		}
	}
}
