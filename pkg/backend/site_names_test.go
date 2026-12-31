package backend

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
)

// Two sites can have the same name. The plugin must not pick one of them (ADR-0013).
func TestSiteNames_AmbiguousNameIsAnError(t *testing.T) {
	const ambiguous = "site 'HQ' is ambiguous: 2 sites have this name"
	for _, c := range []struct {
		name, query string
		want        string // error
		site        string // the only site in the request
	}{
		{"two sites", `{"siteName":["HQ"]}`, ambiguous, ""},
		{"one of the names", `{"siteName":["Graz","HQ"]}`, ambiguous, ""},
		{"full path", `{"siteName":["Global/Österreich/Graz/HQ"]}`, "", fakeUUID(7)},
		{"full path, other case", `{"siteName":["global/österreich/wien/hq"]}`, "", fakeUUID(4)},
		{"unique name", `{"siteName":["wien"]}`, "", fakeUUID(3)},
		{"part of a path", `{"siteName":["Graz/HQ"]}`, "site 'Graz/HQ' not found", ""},
		{"ID and name from the picker", `{"siteId":["` + fakeUUID(7) + `"],"siteName":["HQ"]}`, "", fakeUUID(7)},
	} {
		f := newFakeCC(t)
		dr := secQuery(context.Background(), NewDatasource(), f.pluginContext("u"), c.query)
		reqs := f.Requests(epIssues)
		if c.want != "" {
			if dr.Error == nil || !strings.Contains(dr.Error.Error(), c.want) || dr.Status != backend.StatusBadRequest || len(reqs) != 0 {
				t.Errorf("%s: error %v (status %d), %d issue requests; want %q", c.name, dr.Error, dr.Status, len(reqs), c.want)
			}
			// Texts of Catalyst Center do not belong in an error (ADR-0008).
			if dr.Error != nil && strings.Contains(dr.Error.Error(), "Wien") {
				t.Errorf("%s: the error shows names from the site list: %v", c.name, dr.Error)
			}
			continue
		}
		if dr.Error != nil || len(reqs) != 1 || !f.filtersSite(reqs[0], f.siteWithID(c.site)) {
			t.Errorf("%s: error %v, requests %v; want site %s", c.name, dr.Error, reqs, c.site)
		}
		for _, other := range []string{fakeUUID(4), fakeUUID(7)} {
			if c.site != fakeUUID(3) && other != c.site && len(reqs) == 1 && f.filtersSite(reqs[0], f.siteWithID(other)) {
				t.Errorf("%s: the other site is selected too: %v", c.name, reqs[0].Query)
			}
		}
	}
}

func (f *fakeCC) siteWithID(id string) fakeSite {
	s, ok := f.siteByID(id)
	if !ok {
		f.t.Fatalf("fakeCC: no site %s", id)
	}
	return s
}

// Site health filters by name itself. It shows all sites with the name and says so.
func TestSiteNames_SiteHealth(t *testing.T) {
	for query, want := range map[string]struct {
		ids    []any
		notice bool
	}{
		`{"queryType":"siteHealth","siteName":["HQ"]}`:                        {[]any{fakeUUID(4), fakeUUID(7)}, true},
		`{"queryType":"siteHealth","siteName":["Global/Österreich/Graz/HQ"]}`: {[]any{fakeUUID(7)}, false},
	} {
		f := newFakeCC(t)
		dr := secQuery(context.Background(), NewDatasource(), f.pluginContext("u"), query)
		if dr.Error != nil {
			t.Errorf("%s: %v", query, dr.Error)
			continue
		}
		if got := fieldValues(t, dr, "siteId"); !slices.Equal(got, want.ids) || frameHasNotice(dr, "2 sites are named 'HQ'") != want.notice {
			t.Errorf("%s: sites %v, meta %+v; want %v", query, got, dr.Frames[0].Meta, want)
		}
	}
}

// Global has no nameHierarchy. Names that differ only in case are ambiguous too.
func TestSiteNames_Lookup(t *testing.T) {
	f := newFakeCC(t)
	f.Sites = append(f.Sites, fakeSite{ID: "b1", ParentID: fakeUUID(3), Name: "Lab", Type: "building"}, fakeSite{ID: "b2", ParentID: fakeUUID(3), Name: "LAB", Type: "building"})
	s, err := ParseInstanceSettings(f.settings("u").JSONData, f.settings("u").DecryptedSecureJSONData)
	if err != nil {
		t.Fatal(err)
	}
	st := NewSiteTranslator(NewClient(http.DefaultClient, s))
	for name, want := range map[string]string{"global": fakeUUID(1), "Lab": "", "Global/Österreich/Wien/Lab": "", "": ""} {
		if id, err := st.GetSiteID(context.Background(), name); id != want || (err == nil) != (want != "") {
			t.Errorf("%q: %q, %v; want %q", name, id, err, want)
		}
	}
}

func TestResource_SitesCarryHierarchyAndType(t *testing.T) {
	f := newFakeCC(t)
	r := secResource(context.Background(), NewDatasource(), f.pluginContext("u"), "GET", "sites", "sites")
	hq := f.site("Global/Österreich/Wien/HQ")
	want := `{"id":"` + hq.ID + `","name":"HQ","parentId":"` + hq.ParentID + `","nameHierarchy":"Global/Österreich/Wien/HQ","type":"building","siteHierarchyId":"` + f.siteHierarchyID(hq) + `"}`
	if r.Status != 200 || !strings.Contains(string(r.Body), want) {
		t.Errorf("status %d, body %s; want %s", r.Status, r.Body, want)
	}
}
