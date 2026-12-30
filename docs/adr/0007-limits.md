# 0007: Limits for queries and answers

Status: accepted (2026-12-30)

**Context.** All users share one service account and its request budget, and all organizations share one plugin process. A single query could cause thousands of requests, and a single answer could fill the memory.

**Decision.** The values are constants in `pkg/backend/limits.go`.

| What | Limit | Beyond it |
|---|---|---|
| Issues per query | 1 to 1000, default 100 | reduced; notice if rows were cut |
| Sites, site names per query | 50 after removing duplicates | error |
| Metrics per site health query | 200 | error; notice for discovered columns |
| Length of a filter value | 512 bytes | error |
| One answer | 8 MiB after decompression | error |
| One element of a list | 1 MiB | error |
| All pages of one list | 64 MiB in memory, estimated | error |
| Pages of the site list and of site health | 200 | list is cut; notice or warning |
| Repeated page | – | reading stops; notice or warning |
| Concurrent requests per datasource | 5, a login does not count | wait |
| One request, one query | 30 s, 2 min | error |
| Failed login, failed site list | not repeated for 30 s | the same error |
| Token refused by one API | that API is not asked for 30 s | the same error |
| Login because of a 401 | once in 30 s | error |
| Login of the health check | once in 10 s | the last good login counts |
| 429 | one retry if `Retry-After` is at most 10 s | error |

**Memory.** A limit on the size of an answer does not limit memory: a gzip answer of 64 KB with `[0,0,...]` or `[{},{},...]` needed 5 GB when it was decoded as a whole. List elements are therefore decoded one by one, and reading stops at the requested number. An element that is not an object is an error. Lists and objects inside an element are not kept, because no column shows them. The largest real answers (500 sites, 25 issues) are well below 1 MiB, so 8 MiB leaves room, and it bounds what five parallel requests can hold. The tests require a peak heap below 200 MiB per request; the highest measured value is about 160 MiB, for rows with thousands of fields.

**Repeated pages.** A page repeats if none of its items with an ID is new, or if it equals an earlier page. The second rule covers rows without an ID.

**Logins.** A 401 causes one new login. If the new token is refused too, only this API is blocked for 30 s. The token stays in use, because the account may just lack a role for one API. A 403 causes no login. A failure is remembered only if the request was sent: an unreachable server or a wait that took too long cannot lock an account. The health check always tests the stored credentials, but Viewers can run it, so its login is shared for 10 s. A settings change creates a new instance and logs in at once.

**Consequences.** Queries without a limit return 100 instead of 1000 rows. Issues are sorted by time, newest first, so the limit cuts the oldest ones. A password that was changed in Catalyst Center can pass Save & test for up to 10 s after a good test. If a token is revoked within 30 s after a login that one refused API caused, queries fail until these 30 s are over.
