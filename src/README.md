# Catalyst Datasource for Grafana

![Logo](https://raw.githubusercontent.com/kljama/grafana-catalyst-datasource/main/src/img/logo.svg)

Query **Cisco Catalyst Center** (formerly DNA Center) assurance data directly from Grafana. This plugin connects to the Catalyst REST API to fetch network health, alerts, and site information, enabling you to build comprehensive monitoring dashboards.

![Screenshot](https://raw.githubusercontent.com/kljama/grafana-catalyst-datasource/main/src/img/screenshot-1.png)

---

## Features

- **Dual Endpoint Support**: Query both `Alerts` (assurance issues) and `Site Health` endpoints.
- **Dynamic Query Editor**: The UI adapts to the selected endpoint, showing relevant filters.
  - **For Alerts**: Filter by Site, Device, MAC, Priority, and Status.
  - **For Site Health**:
    - A table with one row per site and one column per metric.
    - Filter by Site Type, Site and Parent Site.
    - Metrics for clients, network devices and open issues.
- **Template Variable Support**: Dynamically populate dashboard variables with `priorities`, `issue statuses`, `sites`, `devices`, and `MAC addresses`.
- **Secure Credential Handling**: Uses Grafana's `secureJsonData` to encrypt credentials.
- **Automatic Token Management**: The Go backend handles API token acquisition and refresh automatically.
- **Enhanced Error Handling**: Structured error messages with actionable remediation steps.
- **Input Validation**: Real-time validation of configuration and query parameters.
- **Shared results**: Panels and viewers with the same query share a result for a short time, which saves requests to Catalyst Center.
- **Structured Logging**: Configurable log levels for better debugging and monitoring.
- **Inline Help**: Contextual tooltips for all configuration fields.

---

## Requirements

- Grafana **v12.1.0+**
- Cisco Catalyst Center **3.1.6+** with API access and network reachability from the Grafana instance.
- A Grafana server on **linux/amd64**. The backend is not built for other systems.

---

## Installation

The plugin is not signed, so Grafana loads it only if you allow it.

1. Download the zip and its `.sha256` file from the [releases](https://github.com/kljama/grafana-catalyst-datasource/releases) and compare them: `sha256sum -c grafana-catalyst-datasource-<version>.zip.sha256`.
2. Extract the zip into the plugin directory of Grafana, usually `/var/lib/grafana/plugins`.
3. Allow the plugin in `grafana.ini`, or with the environment variable `GF_PLUGINS_ALLOW_LOADING_UNSIGNED_PLUGINS=grafana-catalyst-datasource`:

   ```ini
   [plugins]
   allow_loading_unsigned_plugins = grafana-catalyst-datasource
   ```

4. Restart Grafana.

---

## Configuration

Set up the datasource by providing the following:

- **Base URL**: The root URL of your Catalyst Center instance (e.g., `https://catalyst.example.com`). The plugin handles API paths automatically. If a reverse proxy serves Catalyst Center below a path, add the path: `https://gateway.example.com/catalyst`. Do not put a user name or password in the URL.
- **Allow unencrypted HTTP**: Needed for an `http://` base URL. Credentials are then sent in clear text.
- **Credentials**:
  - **Username/Password**: For token-based authentication. The plugin logs in with Basic authentication. It does not support the AES key encryption of the login that can be enabled in Catalyst Center.
  - **API Token (Optional)**: Use a pre-issued token to bypass username/password login.
- **Verify with CA certificate**, **CA certificate**, **TLS server name**: For a certificate from a private CA. The factory certificate of Catalyst Center needs both the CA certificate and the server name, usually `dragonfly-kong-frontend`, because it comes from a private CA and does not contain the address of the appliance. With only one of the two, the check fails.
- **Skip TLS Verification**: Turns the certificate check off. Anyone on the network path can then read the credentials. Use it for tests only.
- **Share results for**: How long panels with the same query share a result, 0 to 300 seconds. Default 30, 0 turns it off. See [Request limit](#request-limit).

Provisioning example:

```yaml
apiVersion: 1
datasources:
  - name: Catalyst Center
    type: grafana-catalyst-datasource
    access: proxy
    jsonData:
      baseUrl: https://catalyst.example.com
      tlsAuthWithCACert: true
      serverName: dragonfly-kong-frontend
      cacheSeconds: 30 # optional
    secureJsonData:
      username: $CATALYST_USER
      password: $CATALYST_PASSWORD
      tlsCACert: $CATALYST_CA
```

The names are case-sensitive. Write `true` and `false` without quotes: `"true"` in quotes is an error for the settings above and for `insecureSkipVerify` and `allowInsecureHttp`.

Use a Catalyst Center account with read-only rights. In a custom role, the permission Platform > APIs is "Deny" by default: check it if a query fails with 403. Everyone who can query the data source sees what this account sees.

Click **Save & test** to confirm connectivity.

Grafana caches data source settings for up to 5 seconds. If you edit a data source that is in use, wait 5 seconds and click **Save & test** again: the first test can still check the old address. If you changed the password in Catalyst Center only, wait 10 seconds after the last test, because tests share one login. When you change the address and the password together, the new password can reach the old address during this time. To avoid that, create a new data source for the new address.

---

## Request limit

Catalyst Center limits the requests per minute and refuses more with 429. Cisco documents these limits for release 3.1.6:

| API | Requests per minute | What a query needs |
|---|---|---|
| Issues | 50 | 1 request per 25 issues: 4 with the default limit of 100, 40 with a limit of 1000. The variables `devices` and `macs` need up to 5 each |
| Older site health | 100 | 1 per 50 sites and site type |
| Site health summaries | 100 | 1 per 20 sites, at most 41 |
| Site list | 100 | 1 per 500 sites, once in 5 minutes |

Each API has its own limit: many issue panels do not disturb site health. A limit counts for the address of the Grafana server, so all users, panels and alert rules share it, also with other programs on this server. Newer releases can have other limits. Catalyst Center shows them under Platform > Developer Toolkit > APIs. Release 3.1.3 on ESXi does not enforce them.

On large systems this can be too little. At 800 sites, one query of the site health summaries takes 41 of the 100 requests, one after another, and viewers share a result for 30 seconds only. In a simulation with 0.3 seconds per answer, a dashboard and its alert rules worked for one viewer with a refresh every minute. Alert rules failed with five viewers of that dashboard, or with two different panels of these metrics. With a refresh every 30 or 10 seconds, panels failed, and alert rules could fail. With 0.8 seconds per answer, an alert rule on these metrics did not finish within the 30 seconds that a rule has.

- **After a 429,** a query waits once if Catalyst Center asks for at most 10 seconds, otherwise it is an error.
- **Panels share results.** A panel gets the result of another panel or viewer with the same query if it was read at most 30 seconds before ("Share results for"). If Catalyst Center answers slowly, the data can be older when it arrives. A notice on the panel names the age. Failed and incomplete results are not kept.
- **Alert rules do not use these results.** Only site health summaries that a panel is reading at the same moment are read once for both.
- **At the limit, panels and alert rules can fail.** Alert rules have no priority. If a rule must not fail, keep the requests of all dashboards and rules to the same API together below its limit, and choose in the rule what happens on an error.

To need fewer requests: for issues, use a lower limit and fewer different panels; for site health, select one site type, and avoid metrics of the site health summaries API on large systems. Selected sites save requests only with that API. Refreshing less often helps with all of them.

---

## Query Editor

### Alerts Endpoint

- **Site**: Filter by one or more sites. A site includes all sites below it: an area shows the issues of its buildings and floors. Global shows all issues; while the site list of Catalyst Center is unavailable, issues without a site are missing. Hand-written queries can use `siteId` (UUID) or `siteName`, a name or a full path such as `Global/Austria/Vienna/HQ`.
- **Device ID**, **Device IP**, **MAC Address**: One or more values, separated by commas.
- **Issue Type**: Internal name of the issue, for example `switch_cpu_high`. Several values are possible.
- **Priority**, **Status**: One or more values.
- **AI-Driven**, **Global Issues**: Any, Yes or No. The effect of No for Global Issues is unclear, because the documents of Cisco contradict each other: it shows either only the issues that are not global, or all issues.
- **Limit**: Maximum number of issues to return, newest first. Default 100, at most 1000. Each 25 issues are one request, see [Request limit](#request-limit). The panel shows a notice when the default or the maximum cuts the result.

**Issues of fabric virtual networks:** In an SD-Access fabric, Catalyst Center reports an issue once for the device and once for each virtual network. The table has only the one for the device. Catalyst Center returns the others only to a request for the issues of virtual networks, which the plugin does not send.

The table has these columns:

| Column | Content |
|---|---|
| Time | First occurrence |
| Issue ID, Priority, Status, Category, Details | As in Catalyst Center |
| Title | Readable summary |
| Device ID | ID of the network device or sensor: a UUID, or the MAC address for some access points |
| MAC | MAC address of the client, or of an access point |
| Site Name, Parent Site | Site of the issue and the next level above it. Cisco documents for Site Name that it keeps the name of the time when the issue was created: after a site is renamed, older issues show the old name. The site filter still finds them. For Parent Site, Cisco says nothing about renaming |
| Issue Type | Internal name, for example `switch_cpu_high` |
| Entity Type | `network device`, `client`, `application` or `sensor` |
| Last Occurred | Most recent occurrence; issues are sorted by it |

### Site Health Endpoint

The table has one row per site with the latest values at the end of the time range. The issue counts cover the time range, at most 180 days.

- **Site Type**: Area or building, or floor (only in the site health summaries API). Without a type: areas and buildings. An area includes the devices of its buildings, so select one type before you add up values.
- **Site**: One or more sites. Which sites below them are shown depends on the API, see the table.
- **Parent Site**: Only the sites directly below this one. A name or a path.
- **Metrics**: Each metric is a column. Without a selection, the table has all columns of the older site health API.

The metrics decide which API of Catalyst Center answers the query. The query inspector shows it.

| | Older site health API | Site health summaries API |
|---|---|---|
| Used for | all queries that do not need the other one, also saved ones | a metric that only this API has, or floors |
| Its own metrics | health scores such as Network Health Average | issue counts, client data usage, percentages per device type |
| Selected site | itself and the sites directly below it, no floors | itself and all sites below it; floors if they are selected; Global means all sites |
| Rows "All Sites" and "All Buildings" | yes, they count every site a second time | no |
| Requests | 1 per 50 sites | 1 per 20 sites |
| Largest result | 10,000 sites per type | 800 sites, more is an error |
| If it fails | error, or a notice if only one site type is missing | error |

A query cannot have metrics that only one of the APIs has from both. Use two queries and join them by `siteId`. For an alert rule on issue counts of a large system, select sites or one site type.

Without selected metrics, the table also has the column `usage`. It is in bits, but Client Data Usage of the site health summaries API (`clientDataUsage`) is in bytes: divide `usage` by 8 before you compare them.

---

## Template Variables

Use the following functions in the Variable Query Editor to create dynamic filters:

- `priorities()`: Returns `P1`, `P2`, `P3`, `P4`.
- `issueStatuses()`: Returns `ACTIVE`, `RESOLVED`, `IGNORED`.
- `sites(search:"<text>")`: All sites. The text is the full path, the value is the site ID.
- `devices(search:"<text>")`: IDs of network devices from the 125 newest issues.
- `macs(search:"<text>")`: MAC addresses of clients and access points from the 125 newest issues.

`devices` and `macs` use the time range of the dashboard, at least 24 hours. Set the variable to refresh on time range change.

All pickers of the query editor offer the dashboard variables. Variables with several values and "All" work in every filter except Parent Site. "All" of `devices` and `macs` means the listed values. With `*` as custom "All" value, "All" removes the filter for sites, priority, status and site type; for `devices` and `macs` it then means every issue that has a device or a MAC address.

A `*` that you enter in a field yourself is not the same as "All". In Device ID, Device IP, MAC Address and Issue Type it is a wildcard of Catalyst Center: `*` finds issues that have any value. It cannot be one of several values. As a site it means all issues, but no site in site health: leave the field empty to see all sites.

At most 50 sites can be selected; sites below other selected sites do not count. A panel that is repeated over `sites` runs once for every site: limit the variable with a search text.

A variable with an empty value, for example an empty text box or a query variable without options, removes its filter: the panel then shows the data of **all** sites (or devices, or MAC addresses), without a notice. A filter with a variable that does not exist is not removed: depending on the field, the panel shows an error or an empty table.

---

## Troubleshooting

For problems, open an [issue](https://github.com/kljama/grafana-catalyst-datasource/issues). Report vulnerabilities [privately](https://github.com/kljama/grafana-catalyst-datasource/security/advisories/new).

### Quick Debugging

Enable debug logging in browser console:
```javascript
localStorage.setItem('catalyst_log_level', 'DEBUG');
```

Then reload Grafana and check browser console for detailed logs.

Error messages show the API name, the HTTP status and the numeric error code of Catalyst Center. To see an excerpt of the answer, set the Grafana log level to `debug`. The target of a refused redirect is in the Grafana server log. Grafana's "Download diagnostics" contains no requests of this plugin, because they carry the service token. The time range of an issues query can be at most 180 days.

Common messages:

- **site 'X' not found**: The query filters by a site name that Catalyst Center does not have, or by a dashboard variable that does not exist. A variable with an empty value is no error, see [Template Variables](#template-variables).
- **site 'X' is ambiguous**: Several sites have this name. Use the full path or select the site in the query editor.
- **site 'X' may be ambiguous**: The site list could not be read completely, so another site can have this name. The solution is the same.
- **a site ID of the query contains the wildcard \***: Use complete site IDs, or no site for all sites.
- **did not return the complete list of sites**, **returned no X for any site**: The answer of the site health summaries API was not complete. The query is an error, so that an alert rule does not work with missing values. Try again later.
- **returned 404 Not Found: check the base URL**: The server does not have this API at the configured address. A path in the base URL must be the prefix of a reverse proxy.
- **rate limit reached**: Too many requests to this API within a minute. See [Request limit](#request-limit).
- **This data is up to N seconds old**: A notice, no error. Another panel or viewer has read the same data. See [Request limit](#request-limit).
- **selected sites are not in the site list**: The sites were deleted, or the query has a text that is not a site ID.
- **no API of Catalyst Center has both**: See [Site Health Endpoint](#site-health-endpoint).
- **the query needs N sites from the site health summaries API**: Select sites or one site type, or use only metrics of the older API.
- **the filters of the query are too long for one request**: Select fewer sites, devices or addresses.
- **has no metric X. The column is empty**: See [Site Health Endpoint](#site-health-endpoint).
- **unknown site type**: Use area, building or floor.
- **answered with more data than the plugin accepts**, **the result is too large**: The limits protect the memory of the Grafana server. Use filters, a site type or fewer metrics.
- **returned 403 Forbidden: the account may lack the permission for this API**: Check the role of the account in Catalyst Center. A proxy or firewall between Grafana and Catalyst Center can also answer 403.
- **token API returned 401 Unauthorized**: The user name or password is wrong, or Catalyst Center requires AES key encryption for the login, which this plugin does not support.
- **the data for the end of the time range may not be ready yet**: The site health summaries API has no complete data for this end yet. Use the time in the message as the end of the time range, or a range that ends now. The plugin reads this time from a form of the answer that Cisco does not document: without the hint, the cause can be the same.
- **the token was rejected although the login works**: The account probably lacks a role for this API. Other queries keep working. The plugin asks this API again after 30 seconds.
- **the data source setting jsonData.… must be …**: A provisioned setting has the wrong type, for example `"true"` in quotes.

---

## Development

For developers contributing to this plugin, see [DEVELOPER_GUIDE.md](https://github.com/kljama/grafana-catalyst-datasource/blob/main/DEVELOPER_GUIDE.md).

### Quick Start

```bash
# Install dependencies
npm ci

# Run tests
npm test

# Start development server
npm run dev

# Build plugin
npm run build
```

---

## Documentation

- **User Guide**: This file (README.md)
- **Developer Guide**: [DEVELOPER_GUIDE.md](https://github.com/kljama/grafana-catalyst-datasource/blob/main/DEVELOPER_GUIDE.md)
- **Changelog**: [CHANGELOG.md](https://github.com/kljama/grafana-catalyst-datasource/blob/main/CHANGELOG.md)

---

## License

Apache-2.0 © kljama
