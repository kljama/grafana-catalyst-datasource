package backend

import (
	"maps"
	"slices"
	"strings"
)

// Metric names of the two site health APIs (ADR-0015). Saved queries use the names of the
// older API, site-health. A saved name always stays the name of its column.

// summaryFieldOf maps a field of site-health to the one of siteHealthSummaries that the
// documentation describes as the same quantity. Fields that are only similar, such as the
// scores networkHealth*, are not in the table: they are read from the older API.
var summaryFieldOf = map[string]string{
	"numberOfClients":                    "clientCount",
	"numberOfWiredClients":               "wiredClientCount",
	"totalNumberOfConnectedWiredClients": "wiredClientCount",
	"numberOfWirelessClients":            "wirelessClientCount",
	"totalNumberOfActiveWirelessClients": "wirelessClientCount",
	"wiredGoodClients":                   "wiredClientGoodHealthCount",
	"wirelessGoodClients":                "wirelessClientGoodHealthCount",
	"healthyClientsPercentage":           "clientGoodHealthPercentage",
	"healthyNetworkDevicePercentage":     "networkDeviceGoodHealthPercentage",
	"numberOfNetworkDevice":              "networkDeviceCount",
	"overallGoodDevices":                 "networkDeviceGoodHealthCount",
	"accessTotalCount":                   "accessDeviceCount",
	"accessGoodCount":                    "accessDeviceGoodHealthCount",
	"coreTotalCount":                     "coreDeviceCount",
	"coreGoodCount":                      "coreDeviceGoodHealthCount",
	"distributionTotalCount":             "distributionDeviceCount",
	"distributionGoodCount":              "distributionDeviceGoodHealthCount",
	"routerTotalCount":                   "routerDeviceCount",
	"routerGoodCount":                    "routerDeviceGoodHealthCount",
	"wirelessDeviceTotalCount":           "wirelessDeviceCount",
	"wirelessDeviceGoodCount":            "wirelessDeviceGoodHealthCount",
	"apDeviceTotalCount":                 "apDeviceCount",
	"apDeviceGoodCount":                  "apDeviceGoodHealthCount",
	"wlcDeviceTotalCount":                "wlcDeviceCount",
	"wlcDeviceGoodCount":                 "wlcDeviceGoodHealthCount",
	"switchDeviceTotalCount":             "switchDeviceCount",
	"switchDeviceGoodCount":              "switchDeviceGoodHealthCount",
}

var (
	// siteColumns describe the site. Both APIs give them, some after a small conversion.
	siteColumns = []string{"siteName", "siteId", "parentSiteId", "parentSiteName", "siteType", "latitude", "longitude", "siteHierarchy"}

	// summaryOnly are the fields that only siteHealthSummaries has.
	summaryOnly = []string{
		"siteHierarchyId", "clientGoodHealthCount", "clientDataUsage", "p1IssueCount", "p2IssueCount", "p3IssueCount", "p4IssueCount", "issueCount",
		"wiredClientGoodHealthPercentage", "wirelessClientGoodHealthPercentage",
		"accessDeviceGoodHealthPercentage", "coreDeviceGoodHealthPercentage", "distributionDeviceGoodHealthPercentage",
		"routerDeviceGoodHealthPercentage", "wirelessDeviceGoodHealthPercentage", "apDeviceGoodHealthPercentage",
		"wlcDeviceGoodHealthPercentage", "switchDeviceGoodHealthPercentage",
	}

	// siteHealthOnly are the fields that only the older API has.
	siteHealthOnly = []string{
		"clientHealthWired", "clientHealthWireless", "networkHealthAverage", "networkHealthAccess", "networkHealthCore",
		"networkHealthDistribution", "networkHealthRouter", "networkHealthAP", "networkHealthWLC", "networkHealthSwitch",
		"networkHealthWireless", "networkHealthOthers", "applicationHealth", "applicationGoodCount", "applicationTotalCount",
		"applicationBytesTotalCount", "applicationHealthStats", "dnacInfo", "usage",
	}

	// allSummaryColumns are the columns of a query without selected metrics: first the
	// names of the older API, then the new ones.
	allSummaryColumns = func() []string {
		first := slices.Sorted(maps.Keys(summaryFieldOf))
		first = append(first, "latitude", "longitude", "parentSiteId", "parentSiteName", "siteType")
		slices.Sort(first)
		return slices.Concat(first, slices.Sorted(slices.Values(append([]string{"siteHierarchy"}, summaryOnly...))))
	}()

	// The tables below are searched in lower case, because metric names match in any case.
	toSummaryField = map[string]string{} // any name -> field of siteHealthSummaries
	toHealthField  = map[string]string{} // any name -> field of site-health
)

func init() {
	for _, name := range siteColumns {
		toSummaryField[strings.ToLower(name)], toHealthField[strings.ToLower(name)] = name, name
	}
	for _, name := range summaryOnly {
		toSummaryField[strings.ToLower(name)] = name
	}
	for _, name := range siteHealthOnly {
		toHealthField[strings.ToLower(name)] = name
	}
	for _, old := range slices.Sorted(maps.Keys(summaryFieldOf)) {
		name := summaryFieldOf[old]
		toSummaryField[strings.ToLower(old)], toSummaryField[strings.ToLower(name)] = name, name
		toHealthField[strings.ToLower(old)] = old
		// The first name wins, for example numberOfWiredClients. getMetricValue knows the
		// other one as an alias.
		if _, ok := toHealthField[strings.ToLower(name)]; !ok {
			toHealthField[strings.ToLower(name)] = old
		}
	}
}

func isSummaryMetric(name string) bool    { return toSummaryField[strings.ToLower(name)] != "" }
func isSiteHealthMetric(name string) bool { return toHealthField[strings.ToLower(name)] != "" }

// summaryValue returns a value of a row of siteHealthSummaries. For the fields of this API
// it does not look for similar ones, as getMetricValue does: null stays null.
func summaryValue(row map[string]any, key string) (any, bool) {
	if isSummaryMetric(key) {
		return row[key], row[key] != nil
	}
	return getMetricValue(row, key)
}

// checkSummaryFields returns an error if a selected metric of this API is in no row, not
// even as null. An empty column would silence an alert rule.
func checkSummaryFields(rows []map[string]any, metrics []string) error {
	for _, m := range metrics {
		field := toSummaryField[strings.ToLower(m)]
		if len(rows) == 0 || field == "" {
			continue
		}
		if !slices.ContainsFunc(rows, func(row map[string]any) bool { _, ok := row[field]; return ok }) {
			return &apiError{api: apiHealthSummaries, msg: "returned no " + m + " for any site"}
		}
	}
	return nil
}

// summaryDecoder decodes rows of siteHealthSummaries and adds the site columns of the older
// API.
func summaryDecoder() itemDecoder[map[string]any] {
	decode := fieldDecoder()
	return func(raw []byte) (map[string]any, int, error) {
		row, memory, err := decode(raw)
		if err != nil {
			return nil, 0, err
		}
		before := len(row)
		if id := getMapStr(row, "id"); id != "" {
			row["siteId"] = id
		}
		if path := strings.Split(getMapStr(row, "siteHierarchy"), "/"); path[0] != "" {
			row["siteName"] = path[len(path)-1]
			if len(path) > 1 {
				row["parentSiteName"] = path[len(path)-2]
			}
		}
		if ids := strings.Split(strings.Trim(getMapStr(row, "siteHierarchyId"), "/"), "/"); len(ids) > 1 {
			row["parentSiteId"] = ids[len(ids)-2]
		}
		delete(row, "id")
		// The new texts are parts of texts that are counted already.
		return row, memory + mapMemory(len(row)) - mapMemory(before) + 4*24, nil
	}
}
