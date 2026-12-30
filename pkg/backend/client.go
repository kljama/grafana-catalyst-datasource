package backend

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"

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

// siteHealthPageSize is the largest `limit` of the site-health API.
const siteHealthPageSize = 50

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
	key       func(T) string // identifies an item; "" if it has no identity
}

// fetchPages reads a paged list (offset from 1). incomplete reports that the
// list was cut by maxItems or maxPages, or because the server repeats a page.
// Items that move to the next page while reading are returned once.
func fetchPages[T any](ctx context.Context, c *Client, q pageQuery[T]) (items []T, incomplete bool, err error) {
	seen := map[string]struct{}{}
	offset, size, total := 1, 0, 0
	for page := 0; page < q.maxPages; page++ {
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
		if total += len(resp.body); total > maxListBytes {
			return nil, false, tooLargeError(q.api)
		}
		list, err := decodeList[T](q.api, resp)
		if err != nil {
			return nil, false, err
		}
		if len(list) > limit {
			list = list[:limit]
		}

		before := len(items)
		for _, it := range list {
			if k := q.key(it); k != "" {
				if _, dup := seen[k]; dup {
					continue
				}
				seen[k] = struct{}{}
			}
			items = append(items, it)
		}
		switch {
		case len(list) < limit: // a short page is the last one
			return items, false, nil
		case len(items) == before:
			log.DefaultLogger.Warn("Catalyst Center repeats a page, stopping", "api", q.api, "offset", offset)
			return items, true, nil
		case q.maxItems > 0 && len(items) >= q.maxItems:
			return items, true, nil
		}
		offset += len(list)
	}
	log.DefaultLogger.Warn("Page limit reached", "api", q.api, "pages", q.maxPages)
	return items, true, nil
}

// decodeList reads a list answer: {"response": [...]} or a plain array. Any other
// 2xx answer is an error: Catalyst Center answers unknown paths with 200 and the
// HTML of its web UI, and so do login pages of proxies.
//
// The first byte decides between the two forms, so a page is decoded only once.
func decodeList[T any](api string, r *response) ([]T, error) {
	notAPI := &apiError{api: api, msg: "answered with something else than API data, for example a web page; check the base URL and any proxy in between"}
	trimmed := bytes.TrimSpace(r.body)
	if len(trimmed) == 0 {
		return nil, notAPI
	}
	switch trimmed[0] {
	case '[':
		var list []T
		if json.Unmarshal(trimmed, &list) != nil {
			return nil, notAPI
		}
		return list, nil
	case '{':
		var env struct {
			Response []T `json:"response"`
		}
		if json.Unmarshal(trimmed, &env) != nil {
			return nil, notAPI
		}
		if len(env.Response) == 0 { // an empty list, or no list at all?
			var probe struct {
				Response json.RawMessage `json:"response"`
			}
			if json.Unmarshal(trimmed, &probe) != nil || len(probe.Response) == 0 {
				return nil, notAPI
			}
		}
		return env.Response, nil
	}
	return nil, notAPI
}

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
		key: func(it map[string]any) string { return getMapStr(it, "issueId") },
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

// FetchAllSiteHealth retrieves all site health data from the API, handling pagination.
func (c *Client) FetchAllSiteHealth(ctx context.Context, qm QueryModel) (sites []map[string]any, incomplete bool, err error) {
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
		// The aggregate row "All Sites" has no ID.
		key: func(it map[string]any) string {
			return firstNonEmpty(getMapStr(it, "siteId"), getMapStr(it, "siteName"))
		},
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
		key:       func(s Site) string { return s.ID },
	})
}
