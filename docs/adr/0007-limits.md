# 0007: Limits for queries and answers

Status: accepted (2026-12-30), extended by 0017 (values per query), 0018 (site health summaries, length of the parameters) and 0019 (shared lists)

**Context.** All users share one service account and its request budget, and all organizations share one plugin process. A single query could cause thousands of requests, and a single answer could fill the memory.

**Decision.** The values are constants in `pkg/backend/limits.go`.

| What | Limit | Beyond it |
|---|---|---|
| Issues per query | 1 to 1000, default 100 | reduced; notice if rows were cut |
| Sites, site names per query | 50 after removing duplicates | error |
| Metrics per site health query | 200 | error; notice for discovered columns |
| Length of a filter value | 512 bytes | error |
| One answer | 2 MiB after decompression | error |
| One element of a list | 256 KiB | error |
| All rows of one query, also if it reads two lists | 48 MiB in memory, estimated | error; notice if one of the two lists fits |
| Site list | 24 MiB in memory, estimated | error |
| Result of one query | 24 MiB as JSON, estimated | error |
| Pages of the site list and of site health | 200 | list is cut; notice or warning |
| Repeated page | – | reading stops; notice or warning |
| Concurrent requests per datasource | 5, a login does not count | wait |
| One request, one query | 30 s, 2 min | error |
| Wait of an issues query for the site list, if it filters by site ID | 5 s | the filter works without it (0011) |
| Wait for the refresh of an expired site list, counted from its start | 0.5 s | the old list is used; the refresh goes on in the background |
| Failed login, failed site list | not repeated for 30 s | the same error |
| Token refused by one API | that API is not asked for 30 s | the same error |
| Login because of a 401 | once in 30 s | error |
| Login of the health check | once in 10 s | the last good login counts |
| 429 | one retry if `Retry-After` is at most 10 s | error |
| Lists that panels share | 32 MiB in memory, estimated, and 200 lists per data source (0019) | the oldest are dropped |

**Memory.** A limit on the size of an answer does not limit memory: a gzip answer of 64 KB with `[0,0,...]` or `[{},{},...]` needed 5 GB when it was decoded as a whole. List elements are therefore decoded one by one, and reading stops at the requested number. An element that is not an object is an error. Lists and objects inside an element are not kept, because no column shows them.

**Why these sizes.** Changed on 2026-12-30 after the final review: a site health query without a site type reads two lists, and each could need 64 MiB. With the JSON encoding of the result, one query needed up to 348 MiB.

- *One answer:* a site health row of the lab system has 53 fields and 1.6 KB, so a page of 50 rows has about 80 KB. A site with an 11-level hierarchy has about 0.7 KB, so a page of 500 sites has about 350 KB. 2 MiB is more than five times that. The lab has no issues, so their size is not measured: 2 MiB allow 80 KB for each of 25 issues.
- *All rows:* the largest appliance supports 10,000 site elements ([data sheet](https://www.cisco.com/c/en/us/products/collateral/cloud-systems-management/dna-center/catalyst-center-3-1-6-ds.html)). 10,000 rows with 53 fields need about 30 MiB. Field names are stored once per list, not once per row.
- *Result:* the result of these 10,000 rows has about 6 MiB. The limit also stops a query that shows one long text in 200 columns, because metric names match in any case.

The tests require a peak heap below 200 MiB for one query, including the JSON encoding. The highest measured value is about 120 MiB. A test with 10,000 sites makes sure that the largest supported system fits. The limits count per query: queries that run at the same time add up.

**Repeated pages.** A page repeats if none of its items with an ID is new, or if it equals an earlier page. The second rule covers rows without an ID.

**Logins.** A 401 causes one new login. If the new token is refused too, only this API is blocked for 30 s. The token stays in use, because the account may just lack a role for one API. A 403 causes no login. A failure is remembered only if the request was sent: an unreachable server or a wait that took too long cannot lock an account. The health check always tests the stored credentials, but Viewers can run it, so its login is shared for 10 s. A settings change creates a new instance and logs in at once.

**Consequences.** Queries without a limit return 100 instead of 1000 rows. Issues are sorted by time, newest first, so the limit cuts the oldest ones. A password that was changed in Catalyst Center can pass Save & test for up to 10 s after a good test. If a token is revoked within 30 s after a login that one refused API caused, queries fail until these 30 s are over.
