package backend

// Answer shapes used by the test servers. The plugin itself reads them with
// decodeList.

// IssuesEnvelope is an answer of the assurance issues API.
type IssuesEnvelope struct {
	Response []map[string]any `json:"response"`
}

// SiteEnvelope is an answer of the site list API.
type SiteEnvelope struct {
	Response []Site `json:"response"`
}
