package backend

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestParseInstanceSettings_BaseURL(t *testing.T) {
	cases := []struct {
		name, json string
		want       error
		base       string
	}{
		{"https", `{"baseUrl":"https://cc.example/"}`, nil, "https://cc.example"},
		{"spaces are trimmed", `{"baseUrl":"  https://cc.example/ "}`, nil, "https://cc.example"},
		{"upper-case scheme", `{"baseUrl":"HTTPS://cc.example"}`, nil, "HTTPS://cc.example"},
		{"missing", `{}`, errBaseURLMissing, ""},
		{"no settings at all", ``, errBaseURLMissing, ""},
		{"no scheme", `{"baseUrl":"cc.example"}`, errBaseURLInvalid, ""},
		{"other scheme", `{"baseUrl":"file:///etc/passwd"}`, errBaseURLInvalid, ""},
		{"no host", `{"baseUrl":"https://:443"}`, errBaseURLInvalid, ""},
		{"opaque", `{"baseUrl":"https:cc.example"}`, errBaseURLInvalid, ""},
		{"IPv6 zone that does not survive String()", `{"baseUrl":"https://[fe80::1%25ö]"}`, errBaseURLInvalid, ""},
		{"not JSON", `{`, errSettingsInvalid, ""},

		// ADR-0003
		{"http without opt-in", `{"baseUrl":"http://cc.example"}`, errBaseURLHTTP, ""},
		{"http, upper case", `{"baseUrl":"HTTP://cc.example"}`, errBaseURLHTTP, ""},
		{"http, opt-in off", `{"baseUrl":"http://cc.example","allowInsecureHttp":false}`, errBaseURLHTTP, ""},
		{"http, opt-in is not a boolean", `{"baseUrl":"http://cc.example","allowInsecureHttp":"true"}`, errBaseURLHTTP, ""},
		{"http with opt-in", `{"baseUrl":"http://cc.example","allowInsecureHttp":true}`, nil, "http://cc.example"},

		// ADR-0004
		{"user and secret", `{"baseUrl":"https://u:Sesame@cc.example"}`, errBaseURLUserinfo, ""},
		{"user only", `{"baseUrl":"https://u@cc.example"}`, errBaseURLUserinfo, ""},
		{"empty userinfo", `{"baseUrl":"https://@cc.example"}`, errBaseURLUserinfo, ""},
		{"unparsable userinfo", `{"baseUrl":"https://u:Sesame%x@cc.example"}`, errBaseURLInvalid, ""},
	}
	for _, c := range cases {
		s, err := ParseInstanceSettings(json.RawMessage(c.json), nil)
		if !errors.Is(err, c.want) {
			t.Errorf("%s: error = %v, want %v", c.name, err, c.want)
			continue
		}
		if err == nil && s.BaseURL != c.base {
			t.Errorf("%s: BaseURL = %q, want %q", c.name, s.BaseURL, c.base)
		}
		if err != nil && strings.Contains(err.Error(), "Sesame") {
			t.Errorf("%s: the error repeats the password: %v", c.name, err)
		}
	}
}

func TestParseInstanceSettings_TLSAndToken(t *testing.T) {
	// The option without a certificate must not fall back to the system roots.
	if _, err := ParseInstanceSettings(json.RawMessage(`{"baseUrl":"https://cc","tlsAuthWithCACert":true}`), nil); !errors.Is(err, errCACertMissing) {
		t.Errorf("CA option without a certificate: %v", err)
	}
	s, err := ParseInstanceSettings(json.RawMessage(`{"baseUrl":"https://cc"}`), map[string]string{"apiToken": " tok "})
	if err != nil || s.APIToken != "tok" || s.InsecureSkipVerify {
		t.Errorf("got %+v, %v", s, err)
	}
	_, err = ParseInstanceSettings(json.RawMessage(`{"baseUrl":"https://cc"}`), map[string]string{"apiToken": "Sesame\nX: y"})
	if !errors.Is(err, errAPITokenInvalid) || strings.Contains(err.Error(), "Sesame") {
		t.Errorf("token with a line break: %v", err)
	}
}

func TestEndpointURLs(t *testing.T) {
	for base, want := range map[string]string{
		"https://h":                             "https://h/dna/intent/api/v1/site-health",
		"https://h?x=1#y":                       "https://h/dna/intent/api/v1/site-health",
		"https://h/p?x=1#y":                     "https://h/p/dna/intent/api/v1/site-health",
		"https://h/p/dna/intent?":               "https://h/p/dna/intent/api/v1/site-health",
		"https://gw/proxy/dnac/dna/data/api/v1": "https://gw/proxy/dnac/dna/intent/api/v1/site-health",
	} {
		if got, err := HealthSummariesURL(base); err != nil || got != strings.Replace(want, "/dna/intent/api/v1/site-health", "/dna/data/api/v1/siteHealthSummaries", 1) {
			t.Errorf("HealthSummariesURL(%q) = %q, %v", base, got, err)
		}
		if got, err := SiteHealthURL(base); err != nil || got != want {
			t.Errorf("SiteHealthURL(%q) = %q, %v; want %q", base, got, err, want)
		}
	}
}
