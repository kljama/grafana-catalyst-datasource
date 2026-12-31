package backend

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
)

func TestPathPrefix_URLs(t *testing.T) {
	for base, want := range map[string]string{
		"https://h/":                   "https://h",
		"https://h/dna":                "https://h",
		"https://h/dna/home#/x":        "https://h", // address of the web UI
		"https://gw/dnac":              "https://gw/dnac",
		"https://gw/proxy/dnac":        "https://gw/proxy/dnac",
		"https://gw/proxy/dnac/":       "https://gw/proxy/dnac",
		"https://gw/proxy/dnac?x=1#y":  "https://gw/proxy/dnac",
		"https://gw/proxy/dnac/dna":    "https://gw/proxy/dnac",
		"https://gw/a%20b/":            "https://gw/a%20b",
		"  https://gw:8443/proxy/  \t": "https://gw:8443/proxy",
	} {
		s, err := ParseInstanceSettings([]byte(fmt.Sprintf(`{"baseUrl":%q}`, base)), nil)
		if err != nil {
			t.Errorf("%q: %v", base, err)
			continue
		}
		if got, err := IssuesURL(s.BaseURL); err != nil || got != want+issuesPath {
			t.Errorf("IssuesURL(%q) = %q, %v; want %q", base, got, err, want+issuesPath)
		}
	}
}

// A gateway that serves Catalyst Center below a path. The base URL may end with the
// path or go on with /dna (ADR-0014).
func TestPathPrefix_AllAPIs(t *testing.T) {
	for _, suffix := range []string{"", "/", "/dna", "/dna/intent/api/v1", "?x=1#y"} {
		f := newFakeCC(t)
		f.Prefix = "/proxy/dnac"
		pc := f.pluginContext("u")
		pc.DataSourceInstanceSettings.JSONData, _ = json.Marshal(map[string]any{"allowInsecureHttp": true, "baseUrl": f.URL() + suffix + " "})
		ds := NewDatasource()
		h, err := ds.CheckHealth(context.Background(), &backend.CheckHealthRequest{PluginContext: pc})
		if err != nil || h.Status != backend.HealthStatusOk || strings.Contains(h.Message, "Warning") {
			t.Errorf("%q: health %+v, %v", suffix, h, err)
		}
		for _, q := range []string{`{}`, `{"queryType":"siteHealth"}`} {
			if dr := secQuery(context.Background(), ds, pc, q); dr.Error != nil || frameRows(dr) == 0 {
				t.Errorf("%q: %s: %d rows, %v", suffix, q, frameRows(dr), dr.Error)
			}
		}
	}
}

// "https://admin/pw@host" parses as host "admin" with a path. That path is part of
// the requests now, so it must not get into the log or an error (ADR-0008).
func TestSec_PathPrefixIsNotLogged(t *testing.T) {
	l := secCaptureLogs(t)
	f := newFakeCC(t)
	f.Prefix = "/Sesame/h"
	pc := f.pluginContext("u")
	shown := ""
	for _, status := range []int{0, 500} {
		f.SetStatus(epIssues, status)
		shown += fmt.Sprint(secQuery(context.Background(), NewDatasource(), pc, `{}`).Error)
	}
	f.srv.Close()
	shown += fmt.Sprint(secQuery(context.Background(), NewDatasource(), pc, `{}`).Error)
	if len(f.Requests(epIssues)) != 2 {
		t.Fatalf("%d requests with the prefix, want 2; the test proves nothing", len(f.Requests(epIssues)))
	}
	if x := l.find("Sesame") + shown; strings.Contains(x, "Sesame") {
		t.Errorf("path of the base URL in the log or an error: %s", x)
	}
	if l.find(issuesPath) == "" {
		t.Error("the API path is missing in the log")
	}
}
