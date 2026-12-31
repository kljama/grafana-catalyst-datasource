package backend

import (
	"net/http"
	"strings"
	"testing"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
)

// A wildcard in a site ID would select more sites than the query shows.
func TestSec_WildcardInSiteIDIsRefused(t *testing.T) {
	wien := fakeUUID(3)
	for _, siteList := range []int{0, http.StatusBadGateway} {
		for _, ids := range [][]string{{"**"}, {"*0*"}, {wien + "*"}, {"*" + wien}, {wien, "*-*"}, {"*", "**"}} {
			f := newFakeCC(t)
			f.SetStatus(epSites, siteList)
			dr := f.runQuery(t, NewDatasource(), "u", map[string]any{"siteId": ids})
			if dr.Error == nil || dr.Status != backend.StatusBadRequest || !strings.Contains(dr.Error.Error(), "wildcard") || f.total() != 0 {
				t.Errorf("%q: error %v (status %d) after %d requests", ids, dr.Error, dr.Status, f.total())
			}
		}
	}
	for _, ids := range [][]string{{"*"}, {" * "}, {"*", wien}} { // "All" of a variable
		f := newFakeCC(t)
		if dr := f.runQuery(t, NewDatasource(), "u", map[string]any{"siteId": ids}); dr.Error != nil || frameRows(dr) != 4 {
			t.Errorf("%q: %d rows, error %v; want all 4", ids, frameRows(dr), dr.Error)
		}
	}
}
