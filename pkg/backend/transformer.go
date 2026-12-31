// Package backend contains the core logic for the Catalyst datasource.
// This file provides data transformation functions to convert API responses
// into Grafana data frames.
package backend

import (
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/grafana/grafana-plugin-sdk-go/data"
)

// metricAliases maps common metric query names to their possible alternative field names
// across different versions and endpoints of Cisco Catalyst Center.
var metricAliases = map[string][]string{
	"clientCount": {
		"numberOfClients",
		"totalNumberOfClients",
		"clientTotalCount",
		"totalClients",
	},
	"numberOfClients": {
		"clientCount",
		"totalNumberOfClients",
		"clientTotalCount",
		"totalClients",
	},
	"totalNumberOfConnectedWiredClients": {
		"numberOfWiredClients",
		"totalNumberOfWiredClients",
		"wiredClientCount",
		"connectedWiredClients",
		"wiredClients",
		"wiredGoodClients",
	},
	"numberOfWiredClients": {
		"totalNumberOfConnectedWiredClients",
		"totalNumberOfWiredClients",
		"wiredClientCount",
		"connectedWiredClients",
		"wiredClients",
		"wiredGoodClients",
	},
	"totalNumberOfActiveWirelessClients": {
		"numberOfWirelessClients",
		"totalNumberOfWirelessClients",
		"wirelessClientCount",
		"activeWirelessClients",
		"wirelessClients",
		"wirelessGoodClients",
	},
	"numberOfWirelessClients": {
		"totalNumberOfActiveWirelessClients",
		"totalNumberOfWirelessClients",
		"wirelessClientCount",
		"activeWirelessClients",
		"wirelessClients",
		"wirelessGoodClients",
	},
	"numberOfNetworkDevice": {
		"networkDeviceCount",
		"totalNumberOfNetworkDevices",
		"networkDeviceTotalCount",
	},
}

// toFloat converts numeric and string representations of numbers to float64.
func toFloat(value any) (float64, bool) {
	switch v := value.(type) {
	case float64:
		return v, true
	case float32:
		return float64(v), true
	case int:
		return float64(v), true
	case int32:
		return float64(v), true
	case int64:
		return float64(v), true
	case json.Number:
		if f, err := v.Float64(); err == nil {
			return f, true
		}
	case string:
		if f, err := strconv.ParseFloat(v, 64); err == nil {
			return f, true
		}
	}
	return 0, false
}

// getMetricValue resolves a metric key from a site health item, supporting direct keys,
// known Catalyst Center field aliases, case-insensitivity, and client total summation.
func getMetricValue(item map[string]any, metricKey string) (any, bool) {
	// 1. Direct match
	if val, ok := item[metricKey]; ok && val != nil {
		return val, true
	}

	// 2. Check predefined aliases
	if aliases, ok := metricAliases[metricKey]; ok {
		for _, alias := range aliases {
			if val, exists := item[alias]; exists && val != nil {
				return val, true
			}
		}
	}

	// 3. Case-insensitive match on metricKey or its aliases
	allTargets := append([]string{metricKey}, metricAliases[metricKey]...)
	for itemKey, val := range item {
		if val == nil {
			continue
		}
		for _, target := range allTargets {
			if strings.EqualFold(itemKey, target) {
				return val, true
			}
		}
	}

	// 4. If total client count is requested and not found, attempt summing wired + wireless
	if metricKey == "clientCount" || metricKey == "numberOfClients" || metricKey == "totalClients" {
		wiredVal, hasWired := getMetricValue(item, "numberOfWiredClients")
		wirelessVal, hasWireless := getMetricValue(item, "numberOfWirelessClients")
		if hasWired || hasWireless {
			var total float64
			hasAny := false
			if hasWired {
				if f, ok := toFloat(wiredVal); ok {
					total += f
					hasAny = true
				}
			}
			if hasWireless {
				if f, ok := toFloat(wirelessVal); ok {
					total += f
					hasAny = true
				}
			}
			if hasAny {
				return total, true
			}
		}
	}

	return nil, false
}

// SiteHealthResponseToDataFrame transforms site health data from the API
// into a Grafana data.Frame. It creates fields based on the user's metric
// selection or available metrics in the data.
func SiteHealthResponseToDataFrame(
	allSiteHealthData []map[string]any,
	refID string,
	selectedMetrics []string,
) (*data.Frame, error) {
	return siteHealthFrame(allSiteHealthData, refID, selectedMetrics, func(metric string) string { return metric }, getMetricValue)
}

// siteHealthFrame builds the frame. keyOf returns the field of the rows for a column, and
// valueOf the value of that field in a row.
func siteHealthFrame(
	allSiteHealthData []map[string]any,
	refID string,
	selectedMetrics []string,
	keyOf func(metric string) string,
	valueOf func(row map[string]any, key string) (any, bool),
) (*data.Frame, error) {
	// Handle empty data case
	if len(allSiteHealthData) == 0 {
		frame := data.NewFrame(refID)
		frame.SetMeta(&data.FrameMeta{
			Notices: []data.Notice{{Severity: data.NoticeSeverityInfo, Text: "No site health data found for the selected filters."}},
		})
		return frame, nil
	}

	frame := data.NewFrame(refID)
	// Always include site name and ID as nullable strings
	frame.Fields = append(frame.Fields, data.NewField("siteName", nil, make([]*string, 0, len(allSiteHealthData))))
	frame.Fields = append(frame.Fields, data.NewField("siteId", nil, make([]*string, 0, len(allSiteHealthData))))

	// Determine which metrics to display and their order
	var metricsToAdd []string
	seenMetrics := map[string]struct{}{
		"siteName": {},
		"siteId":   {},
	}

	if len(selectedMetrics) > 0 {
		for _, m := range selectedMetrics {
			m = strings.TrimSpace(m)
			if m == "" {
				continue
			}
			if _, exists := seenMetrics[m]; !exists {
				seenMetrics[m] = struct{}{}
				metricsToAdd = append(metricsToAdd, m)
			}
		}
	} else {
		// Collect all unique keys from all items (not just firstItem)
		for _, item := range allSiteHealthData {
			for k := range item {
				if _, exists := seenMetrics[k]; !exists {
					seenMetrics[k] = struct{}{}
					metricsToAdd = append(metricsToAdd, k)
				}
			}
		}
		sort.Strings(metricsToAdd)
		// The names come from the server, so their number is not under our control.
		if len(metricsToAdd) > maxMetrics {
			addNotices(frame, []string{fmt.Sprintf("Showing the first %d of %d metrics. Select metrics in the query.", maxMetrics, len(metricsToAdd))})
			metricsToAdd = metricsToAdd[:maxMetrics]
		}
	}

	// Do not build a frame that is too large to be sent.
	if len(allSiteHealthData)*len(metricsToAdd)*cellBytes > maxFrameBytes {
		return nil, errResultTooLarge
	}

	// Helper to determine field type by inspecting all data items
	inferMetricType := func(key string) data.FieldType {
		for _, item := range allSiteHealthData {
			val, exists := valueOf(item, key)
			if !exists || val == nil {
				continue
			}
			switch val.(type) {
			case float64, float32, int, int32, int64, json.Number:
				return data.FieldTypeNullableFloat64
			case bool:
				return data.FieldTypeNullableBool
			case string:
				return data.FieldTypeNullableString
			}
		}
		// Default to numeric for empty/unseen metrics as site health metrics are typically numbers
		return data.FieldTypeNullableFloat64
	}

	keys := []string{"siteName", "siteId"} // of the columns
	for _, metric := range metricsToAdd {
		key := keyOf(metric)
		keys = append(keys, key)
		fieldType := inferMetricType(key)
		switch fieldType {
		case data.FieldTypeNullableBool:
			frame.Fields = append(frame.Fields, data.NewField(metric, nil, make([]*bool, 0, len(allSiteHealthData))))
		case data.FieldTypeNullableString:
			frame.Fields = append(frame.Fields, data.NewField(metric, nil, make([]*string, 0, len(allSiteHealthData))))
		default:
			frame.Fields = append(frame.Fields, data.NewField(metric, nil, make([]*float64, 0, len(allSiteHealthData))))
		}
	}

	// Populate the frame rows
	for _, item := range allSiteHealthData {
		for i, field := range frame.Fields {
			value, exists := valueOf(item, keys[i])
			if !exists || value == nil {
				field.Append(nil)
				continue
			}

			switch field.Type() {
			case data.FieldTypeNullableString:
				strVal, ok := value.(string) // no copy of the text
				if !ok {
					strVal = fmt.Sprintf("%v", value)
				}
				field.Append(&strVal)
			case data.FieldTypeNullableFloat64:
				if f, ok := toFloat(value); ok {
					field.Append(&f)
				} else {
					field.Append(nil)
				}
			case data.FieldTypeNullableBool:
				var b bool
				switch v := value.(type) {
				case bool:
					b = v
				case string:
					b = strings.EqualFold(v, "true")
				default:
					field.Append(nil)
					continue
				}
				field.Append(&b)
			default:
				strVal := fmt.Sprintf("%v", value)
				field.Append(&strVal)
			}
		}
	}

	return frame, nil
}
