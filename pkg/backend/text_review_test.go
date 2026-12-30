package backend

// Texts of the other side in errors and logs (R9 of the review of 1.4.0).

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

// The target of a redirect is upstream text: it can carry the token in any form.
func TestSec_R9_RedirectErrorHasNoUpstreamText(t *testing.T) {
	const token = "SECRETTOKEN"
	for name, c := range map[string]struct{ location, want string }{
		"other host":           {"https://%s.example/x", "redirects to another host"},
		"other host, encoded":  {"https://" + base64.RawURLEncoding.EncodeToString([]byte(token)) + ".example/", "redirects to another host"},
		"other port":           {"http://127.0.0.1:1/%s", "redirects to another port"},
		"other scheme":         {"ftp://127.0.0.1/%s", "redirects to another scheme"},
		"invalid":              {"https://%s:x/", "could not be reached"},
		"loop on the same URL": {"/dna/%s", "too many redirects"},
	} {
		l := secCaptureLogs(t)
		srv := revServer(t, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Location", strings.Replace(c.location, "%s", r.Header.Get("X-Auth-Token"), 1))
			w.WriteHeader(http.StatusFound)
		})
		pc := secPC(1, 1, "u", srv.URL, false, map[string]string{"apiToken": token})
		e := fmt.Sprint(secQuery(context.Background(), NewDatasource(), pc, `{}`).Error)
		if !strings.Contains(e, c.want) || strings.Contains(e, "example") || strings.Contains(e, token) {
			t.Errorf("%s: user sees %q, want %q", name, e, c.want)
		}
		if x := l.find(token); x != "" {
			t.Errorf("%s: log has the token: %s", name, x)
		}
		if name == "other host, encoded" && l.find(".example") == "" {
			t.Error("the log does not name the target")
		}
	}
}

// The DEBUG excerpt of an error body that repeats the credentials.
func TestSec_R9_ExcerptRemovesEscapedSecrets(t *testing.T) {
	const password = "Pa\"\ts\\s&W<0>rd/ö😀end"
	htmlSafe, _ := json.Marshal(password)
	var plain strings.Builder
	enc := json.NewEncoder(&plain)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(password)
	twice, _ := json.Marshal(string(htmlSafe))
	for name, body := range map[string]string{
		"raw":                password,
		"JSON":               string(htmlSafe),
		"JSON without HTML":  plain.String(),
		"escaped slash":      strings.ReplaceAll(string(htmlSafe), "/", `\/`),
		"ASCII only":         strings.NewReplacer("ö", `\u00f6`, "😀", `\ud83d\ude00`).Replace(string(htmlSafe)),
		"upper-case hex":     strings.NewReplacer("ö", `\u00F6`, "😀", `\uD83D\uDE00`).Replace(string(htmlSafe)),
		"JSON inside JSON":   string(twice),
		"after broken texts": `\u12 \x \ud800 \` + string(htmlSafe),
	} {
		got := excerpt("before "+body+" after", password)
		if strings.Contains(got, "rd") || strings.Contains(got, "Pa") || !strings.Contains(got, "[removed]") || !strings.Contains(got, "after") {
			t.Errorf("%s: %q", name, got)
		}
	}
	// A backslash that belongs to the text, not to JSON.
	if got := excerpt(`x C:\new\secret y`, `C:\new\secret`); got != "x [removed] y" {
		t.Errorf("backslashes: %q", got)
	}
}
