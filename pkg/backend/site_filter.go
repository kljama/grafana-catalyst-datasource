package backend

import "strings"

// hasNonEmptyStrings checks if a slice contains at least one non-blank string.
func hasNonEmptyStrings(slice []string) bool {
	for _, s := range slice {
		if strings.TrimSpace(s) != "" {
			return true
		}
	}
	return false
}

// filterSiteHealthData filters the site health results based on siteId, siteName,
// parentSiteId, and parentSiteName filters from the query model.
func filterSiteHealthData(allSiteHealthData []map[string]any, qm QueryModel) []map[string]any {
	hasSiteFilter := hasNonEmptyStrings(qm.SiteID) || hasNonEmptyStrings(qm.SiteName)
	hasParentFilter := strings.TrimSpace(qm.ParentSiteID) != "" || strings.TrimSpace(qm.ParentSiteName) != ""

	if !hasSiteFilter && !hasParentFilter {
		return allSiteHealthData
	}

	// A set: "All" of a variable can select 10,000 sites.
	ids := idSet(uniqueStrings(qm.SiteID))
	selected := func(row map[string]any) bool {
		for _, key := range []string{"siteId", "parentSiteId"} {
			if ids[strings.ToLower(strings.TrimSpace(getMapStr(row, key)))] {
				return true
			}
		}
		return siteMatchesQuery(row, nil, qm.SiteName)
	}
	var filteredData []map[string]any
	for _, siteData := range allSiteHealthData {
		if hasSiteFilter && !selected(siteData) {
			continue
		}
		if hasParentFilter {
			parentIDVal, _ := siteData["parentSiteId"].(string)
			parentNameVal, _ := siteData["parentSiteName"].(string)
			matchedParent := false
			if qm.ParentSiteID != "" && strings.EqualFold(strings.TrimSpace(parentIDVal), strings.TrimSpace(qm.ParentSiteID)) {
				matchedParent = true
			}
			if qm.ParentSiteName != "" && matchSiteNameOrHierarchy(parentNameVal, qm.ParentSiteName) {
				matchedParent = true
			}
			if !matchedParent {
				continue
			}
		}
		filteredData = append(filteredData, siteData)
	}
	return filteredData
}

// siteMatchesQuery checks if a site health record matches the requested site IDs or site names.
// It supports case-insensitive comparison, hierarchy paths, and parent site relationships.
func siteMatchesQuery(siteData map[string]any, siteIDs []string, siteNames []string) bool {
	idVal, _ := siteData["siteId"].(string)
	nameVal, _ := siteData["siteName"].(string)
	parentIDVal, _ := siteData["parentSiteId"].(string)
	parentNameVal, _ := siteData["parentSiteName"].(string)

	trimmedID := strings.TrimSpace(idVal)
	trimmedParentID := strings.TrimSpace(parentIDVal)

	for _, targetID := range siteIDs {
		targetID = strings.TrimSpace(targetID)
		if targetID == "" {
			continue
		}
		if strings.EqualFold(trimmedID, targetID) || strings.EqualFold(trimmedParentID, targetID) {
			return true
		}
	}

	for _, targetName := range siteNames {
		targetName = strings.TrimSpace(targetName)
		if targetName == "" {
			continue
		}
		if matchSiteNameOrHierarchy(nameVal, targetName) || matchSiteNameOrHierarchy(parentNameVal, targetName) {
			return true
		}
	}
	return false
}

// rowHasSiteName reports whether the site of a row has this name itself. Rows also
// match a query because of their parent. Some versions send the full path as the name.
func rowHasSiteName(row map[string]any, name string) bool {
	full := strings.TrimSpace(getMapStr(row, "siteName"))
	if strings.EqualFold(full, name) {
		return true
	}
	last := full[strings.LastIndex(full, "/")+1:]
	return strings.HasPrefix(strings.ToLower(full), "global/") && strings.EqualFold(last, name)
}

// matchSiteNameOrHierarchy checks if a site name matches target directly or as any segment in a hierarchy path.
// e.g., "Global/Österreich/Wien" matches "Wien", "Österreich", or "Global".
// It also handles leading/trailing whitespace (e.g. " All Sites") and subpaths (e.g. "Österreich/Wien").
func matchSiteNameOrHierarchy(fullName, target string) bool {
	fullName = strings.TrimSpace(fullName)
	target = strings.TrimSpace(target)
	if fullName == "" || target == "" {
		return false
	}
	if strings.EqualFold(fullName, target) {
		return true
	}

	cleanFullParts := strings.Split(fullName, "/")
	cleanTargetParts := strings.Split(target, "/")

	for i := range cleanFullParts {
		cleanFullParts[i] = strings.TrimSpace(cleanFullParts[i])
	}
	for i := range cleanTargetParts {
		cleanTargetParts[i] = strings.TrimSpace(cleanTargetParts[i])
	}

	// 1. Match against any single segment
	for _, seg := range cleanFullParts {
		if strings.EqualFold(seg, target) {
			return true
		}
	}

	// 2. Normalized path subpath match (e.g. "Österreich/Wien" in "Global/Österreich/Wien")
	normFull := "/" + strings.ToLower(strings.Join(cleanFullParts, "/")) + "/"
	normTarget := "/" + strings.ToLower(strings.Join(cleanTargetParts, "/")) + "/"
	return strings.Contains(normFull, normTarget)
}

// firstNonEmpty returns the first non-empty string from a list of arguments.
func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

// firstNonZero returns the first non-zero int64 from a list of arguments.
func firstNonZero(vals ...int64) int64 {
	for _, v := range vals {
		if v != 0 {
			return v
		}
	}
	return 0
}
