package backend

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/backend/log"
)

// InstanceSettings holds the configuration for a single instance of the datasource.
// The TLS options for a private CA (tlsAuthWithCACert, tlsCACert, serverName)
// are read by the plugin SDK, see newHTTPClient.
type InstanceSettings struct {
	// BaseURL is the root URL of the Catalyst Center API.
	// Example: https://catalyst.example.com
	BaseURL string
	// InsecureSkipVerify allows the user to disable TLS certificate verification.
	// This should only be used in development.
	InsecureSkipVerify bool
	// AllowInsecureHTTP permits an http:// base URL, which sends the credentials
	// in clear text (ADR-0003).
	AllowInsecureHTTP bool
	// Username for API authentication.
	Username string
	// Password for API authentication.
	Password string
	// APIToken allows for manual override of the token, bypassing username/password auth.
	APIToken string
	// CacheTime is how long panels share a list. 0: not at all (ADR-0019).
	CacheTime time.Duration
	// sdkSettings are the checked settings for the plugin SDK.
	sdkSettings json.RawMessage
}

// settingKinds are the settings in jsonData that this plugin or the SDK reads,
// and what they must be. The SDK panics if a text has another type, so a value of
// the wrong type never reaches it.
var settingKinds = map[string]string{
	"baseUrl":            "a text",
	"insecureSkipVerify": "true or false",
	"allowInsecureHttp":  "true or false",
	"cacheSeconds":       "a number",

	// Read by the SDK and used by this plugin.
	"tlsAuthWithCACert":         "true or false",
	"serverName":                "a text",
	"tlsAuth":                   "true or false",
	"enableSecureSocksProxy":    "true or false",
	"secureSocksProxyUsername":  "a text",
	"timeout":                   "a number",
	"dialTimeout":               "a number",
	"keepAlive":                 "a number",
	"httpKeepAlive":             "a number",
	"httpTLSHandshakeTimeout":   "a number",
	"httpExpectContinueTimeout": "a number",
	"httpMaxConnsPerHost":       "a number",
	"httpMaxIdleConns":          "a number",
	"httpMaxIdleConnsPerHost":   "a number",
	"httpIdleConnTimeout":       "a number",

	// Read by the SDK, without effect in this plugin.
	"access":             "a text",
	"url":                "a text",
	"tlsSkipVerify":      "true or false",
	"basicAuth":          "true or false",
	"basicAuthUser":      "a text",
	"sigV4Auth":          "true or false",
	"sigV4Region":        "a text",
	"sigV4AssumeRoleArn": "a text",
	"sigV4AuthType":      "a text",
	"sigV4ExternalId":    "a text",
	"sigV4Profile":       "a text",
}

// strictSettings decide where the credentials go, how the connection is secured and how old
// data can be. A value of the wrong type is an error, because the user believes that it is in
// effect. The other settings have no effect here or a safe default. Version 1.0.5
// did not read them, so a wrong type is ignored, with a warning in the log.
var strictSettings = map[string]bool{
	"baseUrl":            true,
	"insecureSkipVerify": true,
	"allowInsecureHttp":  true,
	"tlsAuthWithCACert":  true,
	"serverName":         true,
	"cacheSeconds":       true,
}

// isFalse reports whether a value that is not a boolean clearly means false:
// "false" in quotes, an empty text or 0. There is no such rule for "true":
// 1.0.5 read insecureSkipVerify: "true" as false, so it must not turn the check of
// the certificate off now.
func isFalse(value any) bool {
	switch v := value.(type) {
	case string:
		v = strings.TrimSpace(v)
		b, err := strconv.ParseBool(v)
		return v == "" || (err == nil && !b)
	case float64:
		return v == 0
	}
	return false
}

// readSettings returns the known settings. Names are compared exactly:
// encoding/json would also accept INSECURESKIPVERIFY, which the editor does not
// show. null counts as not set. The error for a wrong type of a strict setting
// names the setting, not its value; the correct settings are returned with it.
func readSettings(jsonData json.RawMessage) (map[string]any, error) {
	known := map[string]any{}
	if len(jsonData) == 0 {
		return known, nil
	}
	var all map[string]any
	if err := json.Unmarshal(jsonData, &all); err != nil {
		return nil, errSettingsInvalid
	}
	var wrong error
	for _, name := range slices.Sorted(maps.Keys(all)) {
		want, isKnown := settingKinds[name]
		if strings.HasPrefix(name, "httpHeaderName") {
			want, isKnown = "a text", true
		}
		value := all[name]
		if !isKnown || value == nil {
			continue
		}
		var is string
		switch value.(type) {
		case string:
			is = "a text"
		case bool:
			is = "true or false"
		case float64:
			is = "a number"
		}
		if is == want {
			known[name] = value
			continue
		}
		if want == "true or false" && isFalse(value) {
			known[name] = false
			continue
		}
		if !strictSettings[name] {
			log.DefaultLogger.Warn("A data source setting has the wrong type and is ignored", "setting", "jsonData."+name, "expected", want)
			continue
		}
		if wrong == nil {
			about := ""
			if name == "insecureSkipVerify" {
				about = " (skips the check of the TLS certificate)"
			}
			wrong = fmt.Errorf("the data source setting jsonData.%s%s must be %s", name, about, want)
		}
	}
	return known, wrong
}

// Messages for settings errors. They are fixed texts on purpose: the base URL
// may contain a password and must not be repeated to users or in logs.
var (
	errBaseURLMissing  = errors.New("the base URL is not set")
	errBaseURLInvalid  = errors.New("the base URL is not valid; use the form https://catalyst.example.com")
	errBaseURLUserinfo = errors.New("the base URL must not contain a user name or password; use the credential fields of the data source instead")
	errBaseURLHTTP     = errors.New("the base URL uses http://, which sends the credentials unencrypted; use https:// or turn on \"Allow unencrypted HTTP\" (jsonData.allowInsecureHttp) in the data source settings")
	errCACertMissing   = errors.New("a custom CA certificate is enabled (jsonData.tlsAuthWithCACert), but none is stored; add the CA certificate or turn the option off")
	errAPITokenInvalid = errors.New("the API token contains characters that are not allowed in an HTTP header")
	errSettingsInvalid = errors.New("the data source settings are not valid JSON")
	errCacheSeconds    = fmt.Errorf("the data source setting jsonData.cacheSeconds must be a whole number from 0 to %d", maxCacheTime/time.Second)
)

// ParseInstanceSettings unmarshals and validates the datasource instance settings
// from the Grafana plugin context.
func ParseInstanceSettings(jsonData json.RawMessage, secureData map[string]string) (*InstanceSettings, error) {
	known, wrongType := readSettings(jsonData)
	if known == nil {
		return nil, wrongType
	}
	baseURL, _ := known["baseUrl"].(string)
	skipVerify, _ := known["insecureSkipVerify"].(bool)
	allowHTTP, _ := known["allowInsecureHttp"].(bool)
	withCACert, _ := known["tlsAuthWithCACert"].(bool)
	s := &InstanceSettings{
		BaseURL:            strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		InsecureSkipVerify: skipVerify,
		AllowInsecureHTTP:  allowHTTP,
		Username:           secureData["username"],
		Password:           secureData["password"],
		APIToken:           strings.TrimSpace(secureData["apiToken"]),
	}
	err := validateBaseURL(s.BaseURL, s.AllowInsecureHTTP)
	if wrongType != nil {
		if errors.Is(err, errBaseURLHTTP) {
			return nil, fmt.Errorf("%w; %w", wrongType, err)
		}
		return nil, wrongType
	}
	if err != nil {
		return nil, err
	}
	// Without this check the SDK would quietly use the system roots.
	if withCACert && strings.TrimSpace(secureData["tlsCACert"]) == "" {
		return nil, errCACertMissing
	}
	for _, c := range []byte(s.APIToken) {
		if c < 0x20 || c == 0x7f {
			return nil, errAPITokenInvalid
		}
	}
	s.CacheTime = defaultCacheTime
	if v, ok := known["cacheSeconds"].(float64); ok {
		if v != math.Trunc(v) || v < 0 || v > maxCacheTime.Seconds() {
			return nil, errCacheSeconds
		}
		s.CacheTime = time.Duration(v) * time.Second
	}
	if s.sdkSettings, err = json.Marshal(known); err != nil {
		return nil, errSettingsInvalid
	}
	return s, nil
}

func validateBaseURL(base string, allowHTTP bool) error {
	if base == "" {
		return errBaseURLMissing
	}
	u, err := url.Parse(base)
	if err != nil {
		return errBaseURLInvalid
	}
	// "https://admin:12/3@host" is a password with a slash, not host "admin" with
	// port 12. An "@" in the path is accepted only without a port.
	if u.User != nil || ((u.Port() != "" || strings.HasSuffix(u.Host, ":")) && strings.Contains(base, "@")) {
		return errBaseURLUserinfo
	}
	if (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" {
		return errBaseURLInvalid
	}
	if u.Scheme == "http" && !allowHTTP {
		return errBaseURLHTTP
	}
	// Some hosts parse, but their String() form does not parse again (for
	// example an IPv6 zone with a non-ASCII letter). Find that here instead of
	// with every request.
	endpoint, err := TokenURL(base)
	if err != nil {
		return errBaseURLInvalid
	}
	if _, err := http.NewRequest(http.MethodGet, endpoint, nil); err != nil {
		return errBaseURLInvalid
	}
	return nil
}

// dnacPrefix returns the path below which a reverse proxy serves Catalyst Center:
// everything before the "dna" segment, or the whole path without one (ADR-0014).
//
//	"/proxy/dnac/dna/intent/api/v1" -> "/proxy/dnac"
//	"/proxy/dnac/"                  -> "/proxy/dnac"
//	"/dna/intent/api/v1"            -> ""
func dnacPrefix(p string) string {
	segs := strings.Split(p, "/")
	if i := slices.Index(segs, "dna"); i >= 0 {
		segs = segs[:i]
	}
	prefix := strings.Trim(strings.Join(segs, "/"), "/")
	if prefix == "" {
		return ""
	}
	return "/" + prefix
}

// API paths of Catalyst Center.
const (
	loginPath      = "/dna/system/api/v1/auth/token"
	issuesPath     = "/dna/data/api/v1/assuranceIssues"
	sitesPath      = "/dna/intent/api/v1/sites"
	siteHealthPath = "/dna/intent/api/v1/site-health"

	healthSummariesPath = "/dna/data/api/v1/siteHealthSummaries"
)

// endpointURL returns <base host><reverse proxy prefix><path> without query,
// fragment and user info.
func endpointURL(base, path string) (string, error) {
	u, err := url.Parse(base)
	if err != nil {
		return "", errBaseURLInvalid // the parse error repeats the URL
	}
	return (&url.URL{Scheme: u.Scheme, Host: u.Host, Path: dnacPrefix(u.Path) + path}).String(), nil
}

// TokenURL constructs the full URL for the authentication token endpoint,
// preserving any reverse proxy prefix from the base URL.
func TokenURL(base string) (string, error) { return endpointURL(base, loginPath) }

// IssuesURL constructs the full URL for the issues/alerts endpoint,
// preserving any reverse proxy prefix.
func IssuesURL(base string) (string, error) { return endpointURL(base, issuesPath) }

// SiteURL constructs the full URL for the site list endpoint, preserving any
// reverse proxy prefix. The older /dna/intent/api/v2/site is deprecated since
// Catalyst Center 2.3.7.6 and answers 502 on 3.1.6 systems.
func SiteURL(base string) (string, error) { return endpointURL(base, sitesPath) }

// HealthSummariesURL constructs the full URL for the site health summaries,
// preserving any reverse proxy prefix.
func HealthSummariesURL(base string) (string, error) { return endpointURL(base, healthSummariesPath) }

// SiteHealthURL constructs the full URL for the older site health endpoint,
// preserving any reverse proxy prefix.
func SiteHealthURL(base string) (string, error) { return endpointURL(base, siteHealthPath) }
