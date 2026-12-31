package backend

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
)

// A site filter that cannot be applied is an error (R7). Without the filter the
// panel would show the issues of all sites.
func TestSec_R7_UnresolvedSiteNameIsAnError(t *testing.T) {
	for _, c := range []struct {
		name, query string
		siteList    int // status of the site list API
		want        string
		rows        int
		status      backend.Status
	}{
		{"unknown name", `{"siteName":["No such site"]}`, 0, "site 'No such site' not found", 0, backend.StatusBadRequest},
		{"one of two is unknown", `{"siteName":["Graz","No such site"]}`, 0, "site 'No such site' not found", 0, backend.StatusBadRequest},
		{"variable without a value", `{"siteName":["$site"]}`, 0, "site '$site' not found", 0, backend.StatusBadRequest},
		{"site list is down", `{"siteName":["Graz"]}`, http.StatusBadGateway, "site 'Graz' could not be looked up: site list API returned 502", 0, backend.StatusBadGateway},
		// Graz and its floor: a site includes the sites below it (ADR-0011).
		{"known name", `{"siteName":["graz"]}`, 0, "", 2, 0},
		{"blank names are no filter", `{"siteName":[""," "]}`, 0, "", 4, 0},
		{"IDs count, names are labels", `{"siteId":["` + fakeUUID(6) + `"],"siteName":["Old name"]}`, 0, "", 2, 0},

		{"site health, unknown name", `{"queryType":"siteHealth","siteName":["No such site"]}`, 0, "site 'No such site' not found", 0, backend.StatusBadRequest},
		{"site health, known name", `{"queryType":"siteHealth","siteName":["Graz"]}`, 0, "", -1, 0},
		{"site health, part of the hierarchy", `{"queryType":"siteHealth","siteName":["Österreich/Graz"]}`, 0, "", -1, 0},
		{"site health, site list is down", `{"queryType":"siteHealth","siteName":["Graz"]}`, http.StatusBadGateway, "", -1, 0},
		{"site health, unknown name, site list is down", `{"queryType":"siteHealth","siteName":["No such site"]}`, http.StatusBadGateway, "could not be looked up", 0, backend.StatusBadGateway},
	} {
		f := newFakeCC(t)
		// Some versions send the hierarchy as the name.
		f.LegacySiteHealth = append(f.defaultLegacySiteHealth(), map[string]any{"siteId": "x", "siteName": "Global/Österreich/Graz", "siteType": "AREA"})
		f.SetStatus(epSites, c.siteList)
		dr := secQuery(context.Background(), NewDatasource(), f.pluginContext("u"), c.query)
		if c.want != "" {
			if dr.Error == nil || !strings.Contains(dr.Error.Error(), c.want) || dr.Status != c.status || len(dr.Frames) != 0 {
				t.Errorf("%s: error %v (status %d), %d frames; want %q", c.name, dr.Error, dr.Status, len(dr.Frames), c.want)
			}
			continue
		}
		if dr.Error != nil || c.rows >= 0 && frameRows(dr) != c.rows || c.rows < 0 && (frameRows(dr) == 0 || frameRows(dr) > 3) {
			t.Errorf("%s: %d rows, error %v; want %d", c.name, frameRows(dr), dr.Error, c.rows)
		}
	}
}
