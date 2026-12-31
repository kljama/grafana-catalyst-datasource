package backend

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// A server that repeats the path in its answer. The path of the base URL can be a
// mistyped password (ADR-0014).
func TestSec_PathPrefixInAnswerIsNotLogged(t *testing.T) {
	quote := map[string]string{"JSON": `"`} // before the path
	const prefix = "/Ses&me 1/xh"           // no "@": the test server has a port, see validateBaseURL
	for name, show := range map[string]func(*http.Request) string{
		"plain":       func(r *http.Request) string { return r.URL.Path },
		"escaped":     func(r *http.Request) string { return r.URL.EscapedPath() },
		"query":       func(r *http.Request) string { return url.QueryEscape(r.URL.Path) },
		"HTML":        func(r *http.Request) string { return strings.ReplaceAll(r.URL.Path, "&", "&amp;") },
		"JSON":        func(r *http.Request) string { b, _ := json.Marshal(r.URL.Path); return string(b) },
		"JSON slash":  func(r *http.Request) string { return strings.ReplaceAll(r.URL.Path, "/", `\/`) },
		"prefix only": func(r *http.Request) string { return strings.Split(r.URL.Path, "/dna/")[0] },
	} {
		l := secCaptureLogs(t)
		srv := revServer(t, func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusNotFound)
			_, _ = fmt.Fprint(w, "Cannot GET ", show(r), " END")
		})
		for _, secrets := range []map[string]string{{"apiToken": "manual-0123"}, secCreds} {
			dr := secQuery(context.Background(), NewDatasource(), secPC(1, 1, "u", srv.URL+(&url.URL{Path: prefix}).EscapedPath(), false, secrets), `{}`)
			if x := l.find("Ses") + fmt.Sprint(dr.Error); strings.Contains(x, "Ses") {
				t.Errorf("%s: path of the base URL in the log or the error: %s", name, x)
			}
		}
		if l.find("GET "+quote[name]+"[removed]") == "" {
			t.Errorf("%s: the excerpt is missing, the test proves nothing", name)
		}
	}
}

// A short prefix can be a part of the token. Its removal must not split the token, so
// that the rest of it stays in the log.
func TestSec_PathPrefixDoesNotUncoverTheToken(t *testing.T) {
	l := secCaptureLogs(t)
	srv := revServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = fmt.Fprint(w, "rejected ", strings.ReplaceAll(r.Header.Get("X-Auth-Token"), "/", `\/`), " END")
	})
	secQuery(context.Background(), NewDatasource(), secPC(1, 1, "u", srv.URL+"/a", false, map[string]string{"apiToken": "first/aSecond"}), `{}`)
	if l.find("rejected [removed] END") == "" || l.find("Second") != "" {
		t.Errorf("the token is not removed as a whole: %s", l.find("rejected"))
	}
}

// A wrong path in the base URL that answers 404 (ADR-0014).
func TestWrongPrefixNamesTheBaseURL(t *testing.T) {
	srv := revServer(t, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNotFound) })
	for name, secrets := range map[string]map[string]string{"login": secCreds, "API token": tokenOnly} {
		pc := secPC(1, 1, "u", srv.URL+"/login", false, secrets)
		texts := map[string]string{"health": health(t, NewDatasource(), pc).Message}
		for _, q := range []string{`{}`, `{"queryType":"siteHealth"}`, `{"siteName":["x"]}`} {
			texts[q] = fmt.Sprint(secQuery(context.Background(), NewDatasource(), pc, q).Error)
		}
		for call, text := range texts {
			if !strings.Contains(text, "check the base URL") || strings.Contains(text, "/login") {
				t.Errorf("%s, %s: %s", name, call, text)
			}
		}
	}
}
