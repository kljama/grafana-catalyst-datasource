# 0015: Site health uses two APIs

Status: superseded by 0018 (2026-12-31) in the choice of the API, the fallback and the page limit. The table of equal fields and the time parameters still apply

**Context.** Site health was read from `/dna/intent/api/v1/site-health`. It has no filter for sites, no floors and no issue counts. `/dna/data/api/v1/siteHealthSummaries` has them, but it lacks fields that saved panels use, for example the scores `networkHealth*`, `clientHealthWired` and `applicationHealth`. M2 showed that a changed column name or value can stop an alert rule without an error.

**Decision.** The metrics of a query decide which API answers it:

| Query | API |
|---|---|
| All its metrics exist in siteHealthSummaries | siteHealthSummaries |
| It names a metric that only the older API has, or that neither has | site-health |
| No metrics (all columns), or the site name "All Sites" / "All Buildings" | site-health, as before |
| It asks for floors | siteHealthSummaries, because the older API has none |

- A column keeps the name that the query uses. `numberOfClients` is read from `clientCount`, and so on. The table is `summaryFieldOf` in `health_metrics.go`. It has only fields that the documentation describes as the same quantity.
- A metric that the chosen API does not have is an empty column with a notice. No similar value takes its place.
- **Fallback:** if siteHealthSummaries answers with an error or with something that is not API data, the older API answers the query, with a notice. This does not happen after a 429 or without an answer, because a second request would only add load, and not for a query for floors only. Except for a 400 and a 401, the failure is remembered for 30 seconds.
- `endTime` is sent only for a time in the past. For a very recent end the API can answer with an error; without it, it returns the latest data. `startTime` matters for the issue counts only and is at most 180 days before the end.

**Consequences.** Both paths stay in the code. The older one can be removed when its metrics are given up. siteHealthSummaries returns at most 20 sites per request, the older API 50, so a query for all sites needs more requests. The limit is 500 pages (10,000 sites).

**Not verified.** No Catalyst Center with data was available. The field names come from the specification and from an error message of the sandbox (2.3.7.10) that lists them. Whether both APIs give equal numbers for the same site has to be checked on a real 3.1.6 system.
