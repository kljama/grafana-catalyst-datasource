package backend

import (
	"context"
	"fmt"
	"slices"
	"strings"

	log "github.com/grafana/grafana-plugin-sdk-go/backend/log"
)

// issueSiteFilter returns the siteHierarchyId values for the selected sites: each
// site with all sites below it (ADR-0011). None means all issues. The notice says
// that selected sites do not exist.
//
// The site list only adds to the filter, so a missing or slow list is no error.
func (i *dsInstance) issueSiteFilter(ctx context.Context, siteIDs []string) (patterns []string, notice string) {
	if len(siteIDs) == 0 || slices.Contains(siteIDs, allSitesValue) {
		return nil, ""
	}
	ctx, cancel := context.WithTimeout(ctx, siteLookupTimeout)
	defer cancel()
	listErr := i.sites.EnsureCache(ctx)
	if listErr != nil {
		log.DefaultLogger.Debug("Site list is unavailable, filtering by the site IDs alone", "err", listErr)
	}
	return i.sitePatterns(siteIDs, listErr)
}

// sitePatterns is issueSiteFilter without a request. listErr says why there is no site
// list.
func (i *dsInstance) sitePatterns(siteIDs []string, listErr error) (patterns []string, notice string) {
	if slices.Contains(siteIDs, allSitesValue) {
		return nil, ""
	}
	unknown := 0
	for _, id := range siteIDs {
		site, err := i.sites.GetSiteByID(context.Background(), id)
		pattern := id
		switch {
		case err == nil && strings.EqualFold(site.Type, "global"):
			return nil, ""
		case err == nil:
			pattern = "*" + site.ID + "*"
		case uuidPattern.MatchString(id):
			unknown++
			pattern = "*" + id + "*"
		default:
			// Not an ID, for example a variable that does not exist. With "*" around
			// it, a short text would match many sites.
			unknown++
		}
		if !slices.Contains(patterns, pattern) {
			patterns = append(patterns, pattern)
		}
	}
	if unknown > 0 && listErr == nil && !i.sites.Incomplete() {
		notice = fmt.Sprintf("%d of %d selected sites are not in the site list of Catalyst Center. They may have been deleted.", unknown, len(siteIDs))
	}
	return patterns, notice
}
