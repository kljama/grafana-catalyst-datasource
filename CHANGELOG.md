# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.0.0/),
and this project adheres to [Semantic Versioning](https://semver.org/).

## [1.7.2] - 2027-01-02

Requires Catalyst Center 3.1.6 or later. The backend is built for linux/amd64 only, and the plugin is unsigned.

This release updates dependencies. The code of the plugin is unchanged. It was tested with a simulated server, not with a real Catalyst Center.

### Before you update
Saved panels, variables and alert rules need no change. If tracing is enabled in Grafana, check searches and dashboards for the attribute `rpc.response.status_code` on the gRPC spans of the plugin: it is now `rpc.status_code`.

### Changed
- **Go modules of the backend** are updated, among them `google.golang.org/grpc` 1.86.0. govulncheck found no vulnerability before or after.
- **Build tools of the frontend** are updated. `module.js` differs from 1.7.1 only in how it is minified.

## [1.7.1] - 2027-01-01

Requires Catalyst Center 3.1.6 or later. The backend is built for linux/amd64 only, and the plugin is unsigned.

This release corrects differences between the plugin and the documents of Cisco. It was tested with a simulated server, not with a real Catalyst Center.

### Before you update
Saved panels, variables and alert rules keep their requests, rows, columns and values. Only error texts change: check notification policies and scripts that compare them.

### Known limits
- **The request limits of Catalyst Center are documented.** The notes of 1.6.0 and 1.7.0 say that they are unknown, and assume 50 requests per minute for everything. Release 3.1.6 accepts 50 per minute for issues and 100 each for the older site health, the site health summaries and the site list. Each API counts for itself, for all users and alert rules of one Grafana server together. The README has a table of what a query needs.
- **At these limits, panels and alert rules can fail.** All failure numbers here are averages per run of 15 simulated minutes; single runs can be worse. In a simulation in which every accepted answer took 0.3 seconds, a dashboard with 7 panels and three alert rules worked without an error on systems with up to 800 sites for **one viewer** whose dashboard refreshes **once a minute**. With five viewers who open it within a minute at 800 sites, 9 to 15 of 45 evaluations of the rules and 14 to 63 of 525 panel queries failed (worst single run: 16 and 71). One viewer with two different panels of the site health summaries at 800 sites: 9 to 15 of 45 evaluations failed (worst run: 15). One viewer with 12 different issue panels: up to 14 of 45 (worst run: 15).
- **A faster refresh or slower answers can fail on large systems too.** Same simulation, one viewer, 800 sites. Refresh every 30 seconds: 4 to 12 of 210 panel queries and up to 4 of 45 evaluations of the rules failed (worst single run: 16 and 11). Every 10 seconds: 89 to 90 of 630 panel queries and up to 15 of 45 evaluations (worst run: 90 and 15). Answers of 0.8 or 1 second: 15 of 45 evaluations, which are all of the rule on the site health summaries; it did not finish within the 30 seconds that a rule has. With 500 sites, no run of these four cases had a failure.
- **The handling of a 429 is unchanged.** In simulations, waiting longer removed failures near the limit. Far above it, it moved them between panels and alert rules. What helps on a real system is not known (ADR-0022).
- **Global Issues: No** may show all issues. The documents of Cisco contradict each other.
- **Issues of single virtual networks of a fabric** are not shown, and an issue keeps the site name of the time when it was created.

### Changed
- **A 403 says what to check:** the role of the account may lack the permission for this API. A proxy or firewall in between can also answer 403.
- **A refused login** says that the plugin supports only Basic authentication, not the AES key encryption that can be enabled in Catalyst Center.
- **Site health summaries of a past time range:** Cisco says that the request fails if there is no complete data for the end of the range yet, and that the error message names a usable end. The plugin shows this end in its error only if the answer has status 400 and its text has exactly one time in epoch milliseconds inside the requested range. Cisco does not document this form, and no such answer of a real system was seen.
- **The login** sends the header `Content-Type`, which the documents require.

### Fixed
- **The site list** failed if Catalyst Center answered the request behind the last site with 204 (no content), which the documents allow.

## [1.7.0] - 2026-12-31

Requires Catalyst Center 3.1.6 or later. The backend is built for linux/amd64 only, and the plugin is unsigned.

This release lets panels share results, so that dashboards need fewer requests to Catalyst Center. It was tested with a simulated server. The request limit of a real Catalyst Center was not measured.

### Before you update
Saved panels, variables and alert rules keep their rows, columns and values. What changes:

- **Panels can show data that another panel or viewer read up to 30 seconds before,** because equal queries share a result. If Catalyst Center answers slowly, the data can be older when it arrives. A notice on the panel names the age. Set "Share results for" to 0 to turn this off.
- **Alert rules do not use these results.** One thing stays as in 1.6.0: if a rule and a panel ask for the same site health summaries at the same moment, for example `issueCount`, they are read once for both.
- **A site health query without a site type is an error if Catalyst Center refuses one of its two lists with 429.** Before, it showed the other half of the sites with a notice, and an alert rule worked with half of the data. Such a rule now goes to its error state.

### Known limits
- **At the request limit of Catalyst Center, panels and alert rules can fail,** as before. Alert rules have no priority. In a simulation with 50 requests per minute, 500 sites and one dashboard, only about 2 of 15 evaluations of three alert rules worked, both in 1.6.0 and now. Keep the requests of dashboards and rules together below the limit: select sites or one site type, or refresh less often.
- **If the requests of dashboards and rules are just at the limit, chance decides which query fails.** In one simulated case, alert rules had slightly fewer successes than in 1.6.0 (11.6 instead of 12.2 of 15), and panels slightly more.
- **If a request of one viewer hangs or fails, another viewer with the same panel can get the data up to 5 seconds later** than in 1.6.0. Then the plugin reads it again for this viewer.

### Added
- **Setting "Share results for"** (`cacheSeconds`), 0 to 300 seconds, default 30.
- **The build manifest of the backend** is part of the zip.

### Changed
- **Equal queries of panels and viewers are sent once.** In a simulation with 5 viewers, 500 sites and no request limit, a dashboard needed 512 instead of 1628 requests in 5 minutes. With a limit of 50 requests per minute, 86 instead of 27 of 175 panel queries worked.

### Fixed
- **The help link** in the data source settings leads to the description of the settings.

### Removed
- The unused field `enrich` of new queries. Saved queries with it work as before.

## [1.6.0] - 2026-12-31

Requires Catalyst Center 3.1.6 or later. The backend is built for linux/amd64 only, and the plugin is unsigned.

This release adds the site health summaries API and corrects the editors and dashboard variables. It was tested with a simulated server that follows the API specification, not with real site health data.

### Before you update
Saved site health panels and alert rules keep their rows, columns and values, with the same number of requests. The exceptions are hand-written queries, because the editor of 1.5.0 could not save these:

- **Metrics that 1.5.0 did not know,** for example `issueCount`, were empty columns. They now have values. An alert rule on such a column can start to fire.
- **Such a metric together with one of the older API,** for example `networkHealthAverage`, is an error. Use two queries.
- **The column `siteHierarchy`** was empty and now has the full path. It needs the site list: if that fails, the whole query is an error. Before, the other columns still had values.

Changes for other panels:

- **The site type** was a free text. Area and building stay as they are, and the text `BUILDING, AREA`, which Catalyst Center refused, now means both. Another text is an error of the plugin; before, Catalyst Center refused it. Issue queries ignore the site type, as before.
- **Panels with variables show other rows,** because these variables now filter:
  - Site variables with several values or "All": the panel was empty and now shows the selection. This includes site health with `*` as custom "All" value, which now shows all sites.
  - Variables in Priority, Status, Site Type and Issue Type of hand-written queries were not replaced. A priority or status variable did not filter, so the panel showed all; it now shows the selection.
  - Variables in Metrics and Parent Site ID of hand-written queries were not replaced either. The column of a metric variable was empty and had the name of the variable, for example `$metric`. It now has values and the name of the metric: change overrides and transformations that use the old name. A panel with a variable as parent site ID was empty.
  - `$device` and `$mac` from the variable queries `devices` and `macs`: the variable was empty, so the panel showed **all** issues. It now shows only those of the selected devices, which are **fewer**.
- **Device ID, Device IP, MAC Address and Issue Type** are split at commas, and blanks around a value are removed. Such texts found nothing before. A text of blanks only is no filter any more.
- **The variable `sites` returns all sites**, not only those with recent issues. Its text is now the full path; the value is still the ID. A regular expression on the text may need a change. A panel or row that is repeated over this variable is repeated for every site: use a search text or select sites, because each repetition sends its own requests.
- **A query whose filters need more than 6,900 bytes** is an error before it is sent. A gateway of Catalyst Center refused such requests at about 7 KB.
- Panels saved with this version can fail in 1.5.0, because several site types are saved as a list.

### Known limits
- **Site health still has the rows "All Sites" and "All Buildings"**, which count every site a second time. Select a site type and leave out these rows before you add up values. Queries with a metric of the site health summaries API do not have them.
- **Site health with a selected site** shows only the sites directly below it. A site that was picked in 1.5.0 also shows other sites with the same name; pick it again to change that. Queries with a metric of the site health summaries API show all sites below the selected one and nothing else.
- **The site health summaries API costs more requests:** one per 20 sites, the older API one per 50. A query can read at most 800 sites; with more, it is an error at once. Select sites or a site type. Panels with the same filters and time range that load together share the requests. On a large system these panels can use up the request limit of Catalyst Center, and then other panels fail too.
- **If the site health summaries API answers that it does not exist** (404, 405 or 501) or refuses the token, all queries that need it fail for 30 seconds, even if only one query caused it. Other queries are not affected.
- **After a site is renamed,** a query with a parent site and a metric of the site health summaries API can miss this site, without a notice, until the site list is read again. This takes 5 minutes, or longer if the site list fails.
- **If the older site health API has no number of wired or wireless clients,** the column shows the number of healthy ones instead, as in 1.5.0.

### Added
- **Site health:** issue counts (total, P1 to P4), client data usage, health percentages per device type and floors, from the site health summaries API. If this API fails or its answer is not complete, the query is an error, so an alert rule notices it. Also the full site path, with both APIs.
- **The query inspector** shows which API answered a site health query.
- **Dashboard variables** can be selected in all pickers of the query editor.
- **Several values**, separated by commas, in Device ID, Device IP, MAC Address and Issue Type. A text with the value `*` is not split and is sent as before.
- **AI-Driven and Global Issues** can also select the issues that are not AI-driven or not global.
- **Notices** for metrics that the API does not have and for unknown priorities and statuses.

### Changed
- **The site picker** shows full paths and reads the site list once per editor.
- **A new site health query** starts with six metrics of the older API. Saved queries without metrics still show all columns of that API.
- **The setting "API Endpoint"** is now called "Default query type". It never affected saved queries.

### Fixed
- **Site variables with several values or "All"** gave an empty table.
- **The variables `devices` and `macs`** were always empty. They use the time range of the dashboard, at least 24 hours.
- **Parent Site** accepts a path such as `Global/Austria/Vienna`. In 1.5.0 it found nothing.
- **The user name** in the data source settings looked empty although it was stored.

## [1.5.0] - 2026-12-31

Requires Catalyst Center 3.1.6 or later. The backend is built for linux/amd64 only, and the plugin is unsigned.

This release corrects the data of issue queries. Site filters and columns follow the API specification of Catalyst Center 3.1.6. They were tested with a simulated server, not with real issues.

### Before you update
- **Panels with a site filter can show more issues:** A selected site now includes all sites below it.
- **Title shows the readable summary.** The internal key, for example `switch_cpu_high`, moved to the new column Issue Type. Change panels, transformations and links that look for the key in Title.
- **The column Rule is gone.** It was always empty.
- **Check alert rules, SQL expressions and transformations that use these two columns. An alert can stop firing without an error:**
  - A condition such as `Title = 'switch_cpu_high'` finds no rows any more. Use Issue Type instead: in a SQL expression `` `Issue Type` = 'switch_cpu_high' ``, in a transformation such as "Filter data by values" the field Issue Type. Texts that you compare with Title must now match the summary.
  - A SQL expression that names Rule fails with "column "Rule" could not be found". Remove Rule from it.
  - After the update, open each of these alert rules and run its preview while a matching issue exists.
- **A site name that several sites have is an error** in issue queries. Use the full path, for example `Global/Austria/Vienna/HQ`, or select the site in the query editor. If the site list of Catalyst Center cannot be read completely, every plain name is an error, because another site can have it too. Full paths still work.
- **The path of the base URL is used.** `https://catalyst.example.com/some/path` worked before, because the path was dropped. Remove a path that is not the prefix of a reverse proxy.

### Added
- **Issues table:** The columns Issue Type, Entity Type and Last Occurred, at the end of the table.
- **Site names in queries** can be full paths.
- **A notice** if selected sites are not in the site list of Catalyst Center, for example because they were deleted.

### Changed
- **Site filter of issue queries:** Global shows all issues, also those without a site. An issue query with a site filter reads the site list once in 5 minutes.
- **Site health** shows a notice if a site name in the query matches several sites in the result. The rows are the same as before. If two sites have the same full path, that path is an error: use the site ID.
- **A site ID with the wildcard `*`** in a query is an error. A single `*` still means all sites.
- **An expired site list** is used while Catalyst Center is slow to send a new one. A query waits at most half a second for the new list.
- **Error messages** for the HTTP status 404 or 405 ask you to check the base URL.
- **Logs** show the API path without the proxy prefix. The prefix is also removed from excerpts of error answers in the debug log.

### Fixed
- **Areas and buildings showed no issues** if the issues belonged to their floors.
- **Device ID and MAC were always empty.** An access point that Catalyst Center identifies by its MAC address appears in both columns.
- **Two sites with the same name:** The plugin silently used one of them.
- **Reverse proxy:** `https://gateway/prefix` works without `/dna` at the end.
- **A saved limit that is not a number** no longer reaches the backend. The default of 100 applies.

## [1.4.0] - 2026-12-30

Requires Catalyst Center 3.1.6 or later. The backend is built for linux/amd64 only, and the plugin is unsigned.

This is a security release. Update from every earlier version. The decisions behind it are in [docs/adr](https://github.com/kljama/grafana-catalyst-datasource/tree/main/docs/adr).

### Before you update
- **http:// base URLs stop working** until you turn on "Allow unencrypted HTTP" (`jsonData.allowInsecureHttp: true`). This also applies to provisioned data sources.
- **A base URL with a user name or password** (`https://user:password@host`) is refused. Use the credential fields.
- **A base URL that redirects to another host** no longer works. Enter the final address.
- **Queries without a limit** return 100 issues instead of 1000. The maximum per query is 1000.
- **Queries with more than 50 sites** return an error.
- **A query with an unknown site name** returns the error "site 'X' not found". Before, the filter was dropped and the panel showed the issues of all sites. A dashboard variable with an empty value still removes the filter and shows all sites.
- **Provisioned security settings must have the right type.** `"true"` in quotes is an error for `insecureSkipVerify`, `allowInsecureHttp` and `tlsAuthWithCACert`. `"false"` in quotes counts as `false`. A wrong type of a setting without effect on the security, such as `timeout: "30"`, is ignored as before, with a warning in the log.
- **Names of settings are case-sensitive** (`baseUrl`, not `baseURL`).
- Panels saved with this version do not work in 1.0.5.

### Security
- **Data sources are isolated from each other:** Token and site list were cached per UID. With several organizations on one Grafana, another organization's admin could obtain the Catalyst Center token by reusing the UID.
- **Changed settings take effect within seconds:** An edit left the old token, password and TLS setting in use until the plugin restarted, including a "Skip TLS verification" that had been turned off.
- **Redirects** are followed only on the same host. The token was sent to every redirect target before.
- **Limits** for rows, sites, pages, answer size, concurrent requests and logins. One query could use up the request budget of all users.
- **Memory:** Lists are decoded element by element, up to the requested number. A small compressed answer could need several GB and stop the plugin for all organizations. The memory of one query is limited, including its result (below 200 MiB in the tests).
- **Grafana's diagnostics download** contains no requests of this plugin, because they carry the service token.
- **Error messages and logs** no longer contain text from Catalyst Center or from a proxy, which could include the token.
- **The resource route `issues`** accepts GET and four known parameters only.
- Built with Go 1.27.5 and current modules. The releases up to 1.0.5 used Go 1.24.6, which has known vulnerabilities.
- Releases carry a SHA-256 file and a build provenance attestation.

### Added
- **Verified TLS with a private CA:** CA certificate and TLS server name in the data source settings (`tlsAuthWithCACert`, `tlsCACert`, `serverName`), so that "Skip TLS verification" is no longer needed. The factory certificate of an appliance needs both.
- **Warnings in the settings** for unencrypted HTTP and for skipped TLS verification.
- **Query editor:** Device IP filter.
- **Variables:** Text queries such as `priorities()` or `sites(search:"x")`, and dashboard variables in the search text.
- Proxy support through `HTTP_PROXY`, `HTTPS_PROXY` and `NO_PROXY`.

### Changed
- **Issues are sorted by their last occurrence, newest first.** A limit now cuts the oldest issues. All selected sites share one series of requests instead of one per site.
- **Fewer requests to Catalyst Center:** The site list is requested only when it is needed. A failed login or site list is not repeated for 30 seconds.
- **Rate limit (429):** One retry if Catalyst Center asks for a wait of at most 10 seconds, otherwise a clear error.
- **Save & test** logs in with the stored credentials, at most once in 10 seconds. A wrong password no longer passes because of a cached token.
- **A 401 of one API,** for example because the account lacks a role, does not affect queries to the other APIs.

### Fixed
- **An answer that is not API data,** for example the web page that Catalyst Center sends for a wrong path, is an error. It looked like "no issues", and Save & test passed.
- **Time ranges over 180 days** show the reason instead of a raw error.
- **The variable editor is back.** Variables saved by 1.0.5 can be edited again.
- **Queries run after a change in the editor.** Opening a panel no longer marks it as changed.
- **Query Type** is no longer empty for saved and new panels. Site Type is shown after reopening.
- **A device filter saved by 1.0.x** is visible and can be removed.
- **The help link** in the settings points to the current repository.
- **Site health:** A failed request is shown as an error or a notice instead of an empty table.
- **Issue queries with a limit above 25:** The backend requested 50 issues per page, but the Catalyst Center API accepts at most 25. Depending on the server, such queries (including the default limit of 100) failed with HTTP 400 or never returned more than 25 issues per site. Pages are now 25 issues.
- **Dashboards saved with v1.0.4/v1.0.5:** Saved issue panels failed with "invalid query model" or silently lost filters after the upgrade. Old query shapes are accepted again:
  - a single `siteId` string, and a missing `siteId`/`siteName`;
  - the legacy `issueStatus` and `severity` fields;
  - `aiDriven` saved as `'true'`/`'false'`. An explicit `'false'` again means "only issues that are not AI-driven".
  - the legacy `deviceId`: a device UUID filters by `networkDeviceId`, and an IP address by `networkDeviceIpAddress`. Other values are ignored, with a notice on the panel.
- **Explore from an issue panel:** Opening an older issue panel in Explore no longer crashes the query editor.
- **Save & test on Catalyst Center 3.1.6:** Failed with "site endpoint returned 502 Bad Gateway", because the site list used the deprecated `GET /dna/intent/api/v2/site`. The site list now uses `GET /dna/intent/api/v1/sites`.
- **Health check:** Now tests the assurance issues API, which every issue panel needs, and reports a missing API as "requires Catalyst Center 3.1.6 or later". A failing site list is shown as a warning instead of failing the check.
- **Error messages from the plugin backend:** Resource errors (site list, issues passthrough) are now sent as JSON. Grafana shows the real reason instead of "Unexpected token ... is not valid JSON". The site picker shows why sites could not be loaded instead of "No options found".
- **Site list on systems that fail large pages:** Some Catalyst Center 3.1.6 systems answer a site-list page of 500 with "502 Bad Gateway: An invalid response was received from the upstream server". The plugin now retries the same page with 100, then 25 sites.
- **Site names in the issues table:** Taken from the issue's own `siteName`/`siteHierarchy`, so they show even when the site list is unavailable (previously the site UUID was shown). Parent Site is the next level up in the hierarchy.
- **Site picker errors:** No more Grafana error popup when switching query types; the picker shows the reason itself.
- **Template variable helper:** Requests issues with offset 1 and pages of 25, as the API requires. The backend passthrough also corrects out-of-range paging values.
- **Site Health Real-time Query:** Omit `timestamp` parameter for near real-time queries so Catalyst Center returns current health data instead of an empty snapshot list.
- **Site Health Filtering:** Added case-insensitive matching for `siteId` and support for filtering by `siteName`, `parentSiteId`, and `parentSiteName` (including child buildings under a selected area/campus).
- **Site Health DataFrame Generation:** Fixed `siteName` and `siteId` column population types, metric discovery, and deterministic column ordering.
- **Site Health Client Metrics:** Added transparent alias and fallback mapping between Catalyst Center client count metric names (`numberOfClients`, `numberOfWiredClients`, `numberOfWirelessClients`, `wiredGoodClients`, `wirelessGoodClients`) and query model metric names (`clientCount`, `totalNumberOfConnectedWiredClients`, `totalNumberOfActiveWirelessClients`), with automatic client summation. Added native Cisco API metric options to the query editor.

## [1.3.0] - 2025-10-09

Not released separately; part of 1.4.0.

### Changed
- **Site Health Query:** Refactored the `siteHealth` query to remove the time series generation. It now makes a single API call to fetch the current values and displays them in a table, simplifying the visualization and reducing backend load.

### Added
- **Expanded Site Health Metrics:** Added a comprehensive list of new metrics to the `siteHealth` query editor, including device counts (`accessTotalCount`, `apDeviceTotalCount`, etc.) and more detailed health scores.

## [1.2.0] - 2025-09-30

Not released separately; part of 1.4.0.

### Fixed
- **Site Health Metrics:** Fixed an issue where `clientCount` and `healthScore` were returning zero due to incorrect metric name mapping in the backend.
- **UI Duplication:** Resolved a UI bug where filter fields in the `siteHealth` query editor were duplicated.
- **Build Process:** Corrected the build script to ensure the plugin logo is always included in the release package.
- **Time Range Filtering:** Fixed a bug where the `siteHealth` endpoint was not correctly using the Grafana time range selector.

### Added
- **Time Series Visualization:** Implemented true time series support for `siteHealth` queries. The backend now iterates over the selected time range to build a full time series.
- **Expanded Site Health Filtering:** Added support for filtering by `siteId` and `parentSiteId` in the `siteHealth` query.
- **Expanded Site Health Metrics:** The "Metrics" selector for `siteHealth` now includes all relevant metrics from the API documentation.

### Changed
- **Refactored Query Editor:** The `QueryEditor` component was refactored to use a single state object, improving maintainability.
- **Improved Docker Workflow:** The build and deployment process now correctly uses `docker compose down` to ensure a clean environment.

## [1.1.0] - 2025-09-29

Not released separately; part of 1.4.0.

### Added
- **Endpoint filter feature:** Users can now select the API endpoint in the data source config, enabling support for multiple endpoints and dynamic query editor filters.
- **Site Health endpoint support:** Added support for `/dna/intent/api/v1/site-health` to fetch overall health metrics for all sites, with filters for site type, limit, offset, timestamp, parent site name, and site name.
- **Time series selection:** Query editor allows users to select which site health metrics to visualize as time series (e.g., accessGoodCount, clientHealthWired, networkHealthAP, etc.).

### Changed
- Backend and frontend logic updated to support dynamic filters and endpoint selection without breaking existing functionality.

### Notes
- Existing issue/alerts endpoint and features remain unchanged.
- This is a minor version bump due to new feature addition.

## [1.0.4] - 2025-09-27

### Changed
- Added and improved code comments for all frontend files:
  - `src/components/ConfigEditor.tsx`
  - `src/components/QueryEditor.tsx`
  - `src/components/VariableQueryEditor.tsx`
  - `src/module.ts`
  - `src/types.ts` (already well-documented, no changes needed)
- Added and improved code comments for backend files:
  - `pkg/backend/datasource.go`
  - `pkg/backend/token.go`
  - `pkg/backend/model.go`
  - `pkg/backend/params.go`

### Notes
- No logic changes; only documentation and comments for clarity and onboarding.
- Ensures codebase is self-documenting for new contributors.

## [1.0.3] - 2025-09-11

### Added
- **Multi-priority filtering**: The Query Editor now supports selecting multiple priorities (e.g., P1 and P2) to filter issues.

### Changed
- **Priority filtering mechanism**: Due to an API limitation, multi-priority filtering is now handled within the plugin. The datasource fetches all issues for the selected time range and then applies the priority filters on the backend before returning results to Grafana.

## [1.0.2] - 2025-09-03

### Fixed
- **Reverse-proxy URL handling**: URL builder now preserves any prefix segments before `/dna` (e.g. `/proxy/dnac`) so requests hit the correct path for both **token** and **assuranceIssues** endpoints.
- **Status filter application**: Frontend reliably forwards the selected status (ACTIVE/RESOLVED/IGNORED) and the backend normalizes it to the API’s expected format, preventing “ACTIVE” queries from returning resolved/ignored rows.
- **Query loop in Explore/Editor**: Reworked the Query Editor to debounce input and only re-run when the effective filter signature actually changes (no more constant re-query/reset behavior).

### Changed
- **Default `limit`** is now **25** to match the assuranceIssues endpoint’s per-request maximum (1–25). The backend still pages internally, so user-selected limits >25 are honored by multiple 25-sized requests.
- **AIDriven handling**: normalized across UI → query → backend so `aiDriven` is consistently shaped and accepted by the API.

### Added
- **User-facing “no data” notice** when the result set is empty for the chosen time range/filters (improves UX feedback instead of a blank table).

## [1.0.1] - 2025-09-01

### Changed
- Switched backend issue queries from **/dna/intent/api/v1/issues** to **/dna/data/api/v1/assuranceIssues**.
- Implemented **one-based** pagination for `offset` to match the assuranceIssues API.
- Tightened query parameter validation:
  - `aiDriven` accepted values: `YES` / `NO` (case-insensitive).
  - `priority` accepts only CSV of `P1..P4`.
  - `issueStatus` accepts only CSV of `ACTIVE`, `IGNORED`, `RESOLVED`.
- Health check (Save & Test) now probes with `?limit=1` only

### Notes
- Token handling is unchanged and continues to use `/dna/system/api/v1/auth/token` with Basic auth or an override token.

## [1.0.0] - 2025-08-31
Initial Release
