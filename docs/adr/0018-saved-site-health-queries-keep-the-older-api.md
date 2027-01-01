# 0018: Saved site health queries keep the older API

Status: accepted (2026-12-31), replaces the choice of the API and the fallback of 0015; extended by 0019 (panels share finished lists too); the request limit is documented since 0022

**Context.** 0015 sent every query to siteHealthSummaries whose metrics exist there, and used the older API if that failed. A review before the release found four problems:

- siteHealthSummaries returns 20 sites per request, the older API 50. Saved panels needed 2.5 times the requests. With 50 requests per minute, three panels on a system with 500 sites failed on every refresh, and other panels with them.
- After a failure, the older API gave a result with empty issue counts. An alert rule on them went from firing to normal, without an error. Alert rules do not show notices.
- A floor in the selection moved a saved query to the new API, where its metric was empty.
- One query that was too long for the gateway switched the panels of all users to the older API.

**Decision.**

| Query | API |
|---|---|
| Everything else, also without metrics | site-health. Requests, rows, columns and values are those of 1.5.0 |
| At least one metric that only siteHealthSummaries has, or the site type floor | siteHealthSummaries |
| Something of both that no single API has | error that names both parts; two queries can be joined by `siteId` |

- **Floors:** the older API has none, so none of their values can come from it. A site type `floor` therefore counts as a need for the new API. A floor in the site selection alone does not.
- **No fallback.** If siteHealthSummaries is needed and fails, the query is an error. This includes a timeout and an incomplete list. The same holds for the column `siteHierarchy` if the site list is unavailable.
- **An answer with status 200 that is not the full truth is a failure too,** because an alert rule would see too few rows or an empty column:
  - fewer rows than `page.count` says. The specification describes it as the number of all records after filtering. An answer without this number is accepted;
  - `"response": null` instead of a list;
  - a selected metric of this API whose field is in no row of the result. The value null is no failure (the specification has it for the coordinates of areas and floors): the column is empty, and no similar field takes its place. Names that no API has stay an empty column with a notice (0015).
- **Shared state** only for an answer that means "this API does not exist": 404, 405 and 501, for 30 seconds. Any other failure belongs to its query. One older rule stays: after a 401 that a new login does not cure, this API is not asked for 30 seconds (0007).
- **Limits of siteHealthSummaries:** 40 full pages (800 sites) and 60 seconds. If the site list shows that a query needs more sites, no page is requested. Equal requests that run at the same time are sent once per data source, whatever metrics the queries show. For this, the start of the time range is rounded down to 4 seconds.
- **Parameters** of any request are limited to 6,900 bytes. The gateway of the sandbox answered 431 at about 7 KB; 125 device IDs need 6.8 KB.
- The frame names the API that answered. The query inspector shows it.

**Consequences.** What 0016 decided about rows holds for siteHealthSummaries only. With the older API, the rows "All Sites" and "All Buildings" stay, a site shows only the sites directly below it, and a site picked in 1.5.0 also shows other sites with its name. These are known flaws, but correcting them changes values that alert rules depend on, without an error. The new site picker saves full paths, so a site picked there matches no other site.

`pkg/backend/testdata/site_health_1.5.0.json` holds 172 answers recorded with the code of 1.5.0. `TestSiteHealth_SavedQueriesOf150` compares them.

The number of 800 sites follows from an assumed limit of 50 requests per minute. The specification names no limit for this API, and nobody has measured one. Different queries at the same time can still exceed it together; a budget for the whole data source is not part of this decision.
