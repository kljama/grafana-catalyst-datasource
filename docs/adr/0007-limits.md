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
| One answer | 32 MiB after decompression | error |
| All pages of one list | 64 MiB | error |
| Pages of the site list and of site health | 200 | list is cut; notice or warning |
| Repeated page | – | reading stops |
| Concurrent requests per datasource | 5 | wait |
| One request, one query | 30 s, 2 min | error |
| Failed login, failed site list | not repeated for 30 s | the same error |
| 429 | one retry if `Retry-After` is at most 10 s | error |

A 401 causes one new login. A 403 does not, and neither does a rejected token right after a login. The health check always logs in, except within 30 s after a failed login, because Viewers can run it.

**Consequences.** Queries without a limit return 100 instead of 1000 rows. Issues are sorted by time, newest first, so the limit cuts the oldest ones.
