package backend

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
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
)

// ParseInstanceSettings unmarshals and validates the datasource instance settings
// from the Grafana plugin context.
func ParseInstanceSettings(jsonData json.RawMessage, secureData map[string]string) (*InstanceSettings, error) {
	var jd struct {
		BaseURL            string `json:"baseUrl"`
		InsecureSkipVerify bool   `json:"insecureSkipVerify"`
		AllowInsecureHTTP  bool   `json:"allowInsecureHttp"`
		TLSAuthWithCACert  bool   `json:"tlsAuthWithCACert"`
	}
	if len(jsonData) > 0 {
		// A field of the wrong type keeps its zero value, which is always the
		// secure one; the other fields are still read.
		var wrongType *json.UnmarshalTypeError
		if err := json.Unmarshal(jsonData, &jd); err != nil && !errors.As(err, &wrongType) {
			return nil, errSettingsInvalid
		}
	}

	s := &InstanceSettings{
		BaseURL:            strings.TrimRight(strings.TrimSpace(jd.BaseURL), "/"),
		InsecureSkipVerify: jd.InsecureSkipVerify,
		AllowInsecureHTTP:  jd.AllowInsecureHTTP,
		Username:           secureData["username"],
		Password:           secureData["password"],
		APIToken:           strings.TrimSpace(secureData["apiToken"]),
	}
	if err := validateBaseURL(s.BaseURL, s.AllowInsecureHTTP); err != nil {
		return nil, err
	}
	// Without this check the SDK would quietly use the system roots.
	if jd.TLSAuthWithCACert && strings.TrimSpace(secureData["tlsCACert"]) == "" {
		return nil, errCACertMissing
	}
	for _, c := range []byte(s.APIToken) {
		if c < 0x20 || c == 0x7f {
			return nil, errAPITokenInvalid
		}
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
	if u.User != nil {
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

// dnacPrefix extracts any reverse-proxy prefix that appears BEFORE the /dna path segment.
// This is crucial for ensuring API calls are correctly routed when Catalyst Center
// is behind a reverse proxy.
// Example:
//
//	"/proxy/dnac/dna/intent/api/v1" -> "/proxy/dnac"
//	"/dna/intent/api/v1"            -> ""
//	"/something" (no /dna)          -> ""
func dnacPrefix(p string) string {
	if p == "" {
		return ""
	}
	segs := strings.Split(p, "/")
	idx := -1
	for i, s := range segs {
		if s == "dna" {
			idx = i
			break
		}
	}
	if idx == -1 {
		return ""
	}
	prefix := strings.Join(segs[:idx], "/")
	if prefix != "" && !strings.HasPrefix(prefix, "/") {
		prefix = "/" + prefix
	}
	return strings.TrimRight(prefix, "/")
}

// API paths of Catalyst Center.
const (
	tokenPath      = "/dna/system/api/v1/auth/token"
	issuesPath     = "/dna/data/api/v1/assuranceIssues"
	sitesPath      = "/dna/intent/api/v1/sites"
	siteHealthPath = "/dna/intent/api/v1/site-health"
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
func TokenURL(base string) (string, error) { return endpointURL(base, tokenPath) }

// IssuesURL constructs the full URL for the issues/alerts endpoint,
// preserving any reverse proxy prefix.
func IssuesURL(base string) (string, error) { return endpointURL(base, issuesPath) }

// SiteURL constructs the full URL for the site list endpoint, preserving any
// reverse proxy prefix. The older /dna/intent/api/v2/site is deprecated since
// Catalyst Center 2.3.7.6 and answers 502 on 3.1.6 systems.
func SiteURL(base string) (string, error) { return endpointURL(base, sitesPath) }

// SiteHealthURL constructs the full URL for the site health endpoint,
// preserving any reverse proxy prefix.
func SiteHealthURL(base string) (string, error) { return endpointURL(base, siteHealthPath) }
