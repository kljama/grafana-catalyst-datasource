package backend

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"hash"
	"io"
	"maps"
	"net/http"
	"net/url"
	"strings"

	log "github.com/grafana/grafana-plugin-sdk-go/backend/log"
)

// Client handles all direct API interactions with the Catalyst Center.
// It encapsulates pagination, token refresh, retry logic, and HTTP communication.
type Client struct {
	settings *InstanceSettings
	up       *upstream
	tokens   *tokenSource
}

// NewClient creates the API client of one datasource instance.
func NewClient(httpClient *http.Client, settings *InstanceSettings) *Client {
	up := newUpstream(httpClient)
	return &Client{settings: settings, up: up, tokens: newTokenSource(settings, up)}
}

// issuesPageSize is the largest `limit` the assuranceIssues API accepts. Every
// published spec version, including Catalyst Center 3.1.6, allows 1..25, and
// real systems reject larger values.
const issuesPageSize = 25

// Largest `limit` of the two site health APIs.
const (
	siteHealthPageSize      = 50
	healthSummariesPageSize = 20
)

// pageQuery describes a paged list request.
type pageQuery[T any] struct {
	api      string
	endpoint string
	// pageSizes are tried in order: after a gateway error the same page is
	// requested again with the next smaller size.
	pageSizes []int
	maxItems  int // 0: no limit
	maxPages  int
	params    func(limit, offset int) url.Values
	decode    itemDecoder[T]
	key       func(T) string // identifies an item; "" if it has no identity
	// maxMemory limits the estimated memory of the items, including what the query
	// holds already (used). A successful read adds its items to used.
	maxMemory int
	used      *int
	// strict: null instead of a list is an error, and a list with fewer items than
	// page.count says is incomplete.
	strict bool
}

// fetchPages reads a paged list (offset from 1). incomplete reports that the
// list was cut by maxItems or maxPages, or because the server repeats a page.
// Items that move to the next page while reading are returned once.
func fetchPages[T any](ctx context.Context, c *Client, q pageQuery[T]) (items []T, incomplete bool, err error) {
	seenItems := map[string]struct{}{}
	seenPages := map[[sha256.Size]byte]struct{}{}
	offset, size, total := 1, 0, *q.used
	defer func() {
		if err == nil {
			*q.used = total
		}
	}()
	for n := 0; n < q.maxPages; n++ {
		limit := q.pageSizes[size]
		if q.maxItems > 0 {
			limit = min(limit, q.maxItems-len(items))
		}
		resp, err := c.get(ctx, q.api, q.endpoint, q.params(limit, offset))
		if err != nil {
			var ae *apiError
			if errors.As(err, &ae) && isGatewayStatus(ae.status) && size < len(q.pageSizes)-1 {
				size++
				log.DefaultLogger.Debug("Retrying with a smaller page", "api", q.api, "limit", q.pageSizes[size])
				continue
			}
			return nil, false, err
		}
		// Documented for the site list: no content. The first page always has the site Global.
		if q.api == apiSites && resp.status == http.StatusNoContent && len(items) > 0 {
			return items, false, nil
		}
		p, err := decodeList(q.api, resp, limit, q.decode)
		if err != nil {
			return nil, false, err
		}
		if q.strict && p.null {
			return nil, false, &apiError{api: q.api, msg: "did not return a list of sites"}
		}
		if total += p.memory; total > q.maxMemory {
			return nil, false, tooLargeError(q.api)
		}

		// A page repeats if none of its identifiable items is new, or if it is
		// equal to an earlier page.
		_, repeated := seenPages[p.hash]
		seenPages[p.hash] = struct{}{}
		known, added := 0, 0
		fresh := p.items[:0:0]
		for _, it := range p.items {
			if k := q.key(it); k != "" {
				if _, dup := seenItems[k]; dup {
					known++
					continue
				}
				seenItems[k] = struct{}{}
				added++
			}
			fresh = append(fresh, it)
		}
		repeated = repeated || (known > 0 && added == 0)
		full := len(p.items) == limit
		if full && repeated {
			log.DefaultLogger.Warn("Catalyst Center repeats a page, stopping", "api", q.api, "offset", offset)
			return items, true, nil
		}
		items = append(items, fresh...)
		if !full { // a short page is the last one
			return items, q.strict && float64(offset-1+len(p.items)) < p.count, nil
		}
		if q.maxItems > 0 && len(items) >= q.maxItems {
			return items, true, nil
		}
		offset += len(p.items)
	}
	log.DefaultLogger.Warn("Page limit reached", "api", q.api, "pages", q.maxPages)
	return items, true, nil
}

// page is the decoded part of one list answer.
type page[T any] struct {
	items  []T
	memory int               // estimated size of items in memory
	hash   [sha256.Size]byte // of the elements as received
	null   bool              // null instead of a list
	count  float64           // page.count, the items of all pages; 0 if unknown
}

// itemDecoder decodes one JSON object of a list and estimates the memory that the
// result needs. raw is reused for the next element.
type itemDecoder[T any] func(raw []byte) (item T, memory int, err error)

// decodeList reads the first limit elements of a list answer: {"response": [...]}
// or a plain array of objects. Any other 2xx answer is an error: Catalyst Center
// answers unknown paths with 200 and the HTML of its web UI, and so do login pages
// of proxies.
//
// The elements are decoded one by one and the rest is not read. Decoding the whole
// answer would need up to 150 times its size (ADR-0007).
func decodeList[T any](api string, r *response, limit int, decode itemDecoder[T]) (page[T], error) {
	notAPI := &apiError{api: api, msg: "answered with something else than API data, for example a web page; check the base URL and any proxy in between"}
	d := listDecoder[T]{dec: json.NewDecoder(bytes.NewReader(r.body)), limit: limit, decode: decode, hash: sha256.New()}
	err := d.document()
	switch {
	case errors.Is(err, errItemTooLarge):
		return page[T]{}, tooLargeError(api)
	case err != nil && !errors.Is(err, errLimitReached):
		return page[T]{}, notAPI
	}
	d.hash.Sum(d.page.hash[:0])
	return d.page, nil
}

var (
	errLimitReached = errors.New("enough elements")
	errItemTooLarge = errors.New("element too large")
	errNotAList     = errors.New("not a list of objects")
)

type listDecoder[T any] struct {
	dec    *json.Decoder
	limit  int
	decode itemDecoder[T]
	hash   hash.Hash
	page   page[T]
}

func (d *listDecoder[T]) document() error {
	start, err := d.dec.Token()
	if err != nil {
		return err
	}
	switch start {
	case json.Delim('['):
		err = d.elements()
	case json.Delim('{'):
		err = d.envelope()
	default:
		err = errNotAList
	}
	if err != nil {
		return err
	}
	if _, err := d.dec.Token(); !errors.Is(err, io.EOF) { // text after the answer
		return errNotAList
	}
	return nil
}

func (d *listDecoder[T]) envelope() error {
	found := false
	for d.dec.More() {
		name, err := d.dec.Token()
		if err != nil {
			return err
		}
		if name == "page" {
			var info pageInfo
			if err := d.dec.Decode(&info); err != nil {
				return err
			}
			d.page.count = info.count
			continue
		}
		if s, _ := name.(string); found || !strings.EqualFold(s, "response") {
			if err := d.dec.Decode(&ignored{}); err != nil {
				return err
			}
			continue
		}
		found = true
		value, err := d.dec.Token()
		if err != nil {
			return err
		}
		switch value {
		case nil: // an empty list, except for strict queries
			d.page.null = true
		case json.Delim('['):
			if err := d.elements(); err != nil {
				return err
			}
		default:
			return errNotAList
		}
	}
	if !found {
		return errNotAList
	}
	_, err := d.dec.Token() // }
	return err
}

func (d *listDecoder[T]) elements() error {
	var raw json.RawMessage
	for d.dec.More() {
		if len(d.page.items) == d.limit {
			return errLimitReached
		}
		if err := d.dec.Decode(&raw); err != nil {
			return err
		}
		if len(raw) == 0 || raw[0] != '{' {
			return errNotAList
		}
		if len(raw) > maxItemBytes {
			return errItemTooLarge
		}
		item, memory, err := d.decode(raw)
		if err != nil {
			return err
		}
		d.page.items = append(d.page.items, item)
		d.page.memory += memory
		_, _ = d.hash.Write(raw)
	}
	_, err := d.dec.Token() // ]
	return err
}

// ignored skips a JSON value without storing it.
type ignored struct{}

func (*ignored) UnmarshalJSON([]byte) error { return nil }

// pageInfo is the object "page" of an answer. Anything unexpected in it is ignored.
type pageInfo struct{ count float64 }

func (p *pageInfo) UnmarshalJSON(b []byte) error {
	var v struct {
		Count float64 `json:"count"`
	}
	if json.Unmarshal(b, &v) == nil {
		p.count = v.Count
	}
	return nil
}

// scalar keeps a string, number or boolean. Lists and objects become nil: no
// column can show them, and they would need the most memory.
type scalar struct{ value any }

func (s *scalar) UnmarshalJSON(b []byte) error {
	if b[0] == '[' || b[0] == '{' {
		return nil
	}
	return json.Unmarshal(b, &s.value)
}

// fieldDecoder decodes the issues or site health rows of one list. All rows have
// the same field names, so each name is stored once.
func fieldDecoder() itemDecoder[map[string]any] {
	names := map[string]string{}
	return func(raw []byte) (map[string]any, int, error) {
		var fields map[string]scalar
		if err := json.Unmarshal(raw, &fields); err != nil {
			return nil, 0, err
		}
		m := make(map[string]any, len(fields))
		memory := mapMemory(len(fields))
		for name, s := range fields {
			stored, ok := names[name]
			if !ok {
				stored, names[name] = name, name
				memory += 64 + len(name)
			}
			m[stored] = s.value
			switch v := s.value.(type) {
			case string:
				memory += 24 + len(v)
			case float64:
				memory += 8
			}
		}
		return m, memory, nil
	}
}

// mapMemory estimates the memory of a map[string]any with n entries. A slot needs
// 33 bytes, their number is a power of two, and at most 7 of 8 are in use.
func mapMemory(n int) int {
	slots := 8
	for slots*7 < n*8 {
		slots *= 2
	}
	return 48 + slots*33
}

func decodeSite(raw []byte) (s Site, memory int, err error) {
	err = json.Unmarshal(raw, &s)
	memory = siteMemory
	for _, text := range []string{s.ID, s.Name, s.ParentID, s.NameHierarchy, s.Type, s.SiteHierarchyID} {
		memory += jsonSize(text)
	}
	return s, memory, err
}

// jsonSize estimates the size of a text in a JSON answer. Go writes control
// characters and <, > and & with 6 bytes.
func jsonSize(s string) int {
	n := len(s) + 3 // quotes and comma
	for _, c := range []byte(s) {
		switch {
		case c < 0x20 || c == '<' || c == '>' || c == '&':
			n += 5
		case c == '"' || c == '\\':
			n++
		}
	}
	return n
}

// copyRaw keeps the element as it is.
func copyRaw(raw []byte) (json.RawMessage, int, error) { return bytes.Clone(raw), len(raw), nil }

// isGatewayStatus reports whether status is a gateway error that a smaller
// request may avoid.
func isGatewayStatus(status int) bool {
	return status == http.StatusBadGateway || status == http.StatusServiceUnavailable || status == http.StatusGatewayTimeout
}

// FetchAllIssues returns up to limit assurance issues, the most recent first. All
// sites go into one request series. incomplete reports that there may be more.
func (c *Client) FetchAllIssues(ctx context.Context, qm QueryModel, limit int) (issues []map[string]any, incomplete bool, err error) {
	endpoint, err := IssuesURL(c.settings.BaseURL)
	if err != nil {
		return nil, false, err
	}
	from, to := qm.TimeRange.From.UnixMilli(), qm.TimeRange.To.UnixMilli()
	issues, incomplete, err = fetchPages(ctx, c, pageQuery[map[string]any]{
		api:       apiIssues,
		endpoint:  endpoint,
		pageSizes: []int{issuesPageSize},
		maxItems:  limit,
		// One spare page for issues that move while reading.
		maxPages: (limit+issuesPageSize-1)/issuesPageSize + 1,
		params: func(limit, offset int) url.Values {
			return buildAssuranceParamsFromQuery(qm, from, to, limit, offset)
		},
		decode:    fieldDecoder(),
		key:       func(it map[string]any) string { return getMapStr(it, "issueId") },
		maxMemory: maxRowBytes,
		used:      new(int),
	})
	return issues, incomplete, explainIssuesError(err, from, to)
}

// explainIssuesError adds a hint to the 400 that the issues API sends for a time
// range of more than 180 days.
func explainIssuesError(err error, fromMs, toMs int64) error {
	var ae *apiError
	if errors.As(err, &ae) && ae.status == http.StatusBadRequest &&
		(ae.code == "2007" || (fromMs > 0 && toMs-fromMs > maxIssueRange.Milliseconds())) {
		ae.msg = "the time range is longer than 180 days, the maximum of this API; choose a shorter time range"
	}
	return err
}

// FetchHealthSummaries returns the site health rows that match filter, ordered by the
// path of the site.
func (c *Client) FetchHealthSummaries(ctx context.Context, filter url.Values) (rows []map[string]any, incomplete bool, err error) {
	endpoint, err := HealthSummariesURL(c.settings.BaseURL)
	if err != nil {
		return nil, false, err
	}
	return fetchPages(ctx, c, pageQuery[map[string]any]{
		api:       apiHealthSummaries,
		endpoint:  endpoint,
		pageSizes: []int{healthSummariesPageSize},
		maxPages:  maxSummaryPages + 1, // the last one shows whether there are more sites
		params: func(limit, offset int) url.Values {
			p := pagingParams(limit, offset)
			maps.Copy(p, filter)
			return p
		},
		decode:    summaryDecoder(),
		key:       func(it map[string]any) string { return getMapStr(it, "siteId") },
		maxMemory: maxRowBytes,
		used:      new(int),
		strict:    true,
	})
}

// FetchAllSiteHealth retrieves all rows of the older site health API, handling pagination.
// used is the memory of the rows that the query holds already (see pageQuery).
func (c *Client) FetchAllSiteHealth(ctx context.Context, qm QueryModel, used *int) (sites []map[string]any, incomplete bool, err error) {
	endpoint, err := SiteHealthURL(c.settings.BaseURL)
	if err != nil {
		return nil, false, err
	}
	return fetchPages(ctx, c, pageQuery[map[string]any]{
		api:       apiSiteHealth,
		endpoint:  endpoint,
		pageSizes: []int{siteHealthPageSize},
		maxPages:  maxListPages,
		params: func(limit, offset int) url.Values {
			return buildSiteHealthParamsFromQuery(qm, qm.TimeRange.To.UnixMilli(), limit, offset)
		},
		decode: fieldDecoder(),
		// The aggregate row "All Sites" has no ID.
		key: func(it map[string]any) string {
			return firstNonEmpty(getMapStr(it, "siteId"), getMapStr(it, "siteName"))
		},
		maxMemory: maxRowBytes,
		used:      used,
	})
}

// fetchSites retrieves the whole site list. Page sizes: 500 is the documented
// maximum, but some Catalyst Center systems answer large pages with a gateway
// error.
func (c *Client) fetchSites(ctx context.Context) (sites []Site, incomplete bool, err error) {
	endpoint, err := SiteURL(c.settings.BaseURL)
	if err != nil {
		return nil, false, err
	}
	return fetchPages(ctx, c, pageQuery[Site]{
		api:       apiSites,
		endpoint:  endpoint,
		pageSizes: []int{500, 100, 25},
		maxPages:  maxListPages,
		params:    pagingParams,
		decode:    decodeSite,
		key:       func(s Site) string { return s.ID },
		maxMemory: maxSiteListBytes,
		used:      new(int),
	})
}
