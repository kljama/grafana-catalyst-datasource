# 0022: The request limits that Cisco documents, and what the plugin does at them

Status: accepted (2027-01-01). Replaces the assumptions about the limit in 0018 and 0020; their decisions stay. Extends 0008 (time of an error)

**Context.** 0018 and 0020 say that nobody knows the request limit of Catalyst Center. Cisco documents it, but not on the visible page: it is the field `x-rapi-rateLimiting` in the data of the [API reference](https://developer.cisco.com/docs/catalyst-center/) for 3.1.6.

| API | Requests per minute |
|---|---|
| assuranceIssues | 50 (100 in the specification IssuesList 3.4.1) |
| siteHealthSummaries | 100 |
| site-health | 100 |
| sites | 100 |
| auth/token | none named |

- Each API has its own limit ("at the API level, not at a Platform level", Cisco Live DEVNET-1087), and it counts "per client IP address" (Catalyst Center Platform User Guide 3.2). So all users, panels and alert rules of one Grafana server share it.
- Not documented: how a minute is counted, and which header a 429 has. Cisco's Python SDK waits for `Retry-After`, or 15 seconds without it; its Go SDK waits 1 minute.
- Release 3.1.3 on ESXi does not enforce the limits (release notes). No 429 there proves nothing.

`TestLoadNumbers` simulates these limits for 15 minutes, with three alert rules (100 issues, site health summaries, older site health) that are evaluated every minute and a dashboard that refreshes every minute. Every accepted answer takes 0.3 s. Each load ran with a minute that starts with the clock and with the last 60 seconds, with and without `Retry-After`, and with rules and panels in one instance and in two (Grafana 13.4.1). Each of these eight variants ran 30 times with the rules starting at 30 different seconds of the minute, and 6 times with the rules at the seconds 0, 10 and 20. The ranges are the lowest and highest mean over all of this. The seconds matter: with the 12 issue panels, rules at the seconds 0, 10 and 20 failed 0 to 6 times, rules spread over the minute 6 to 14 times.

| Dashboard | Failed evaluations of 45 | Failed panel queries |
|---|---|---|
| none | 0 | |
| 7 panels, 1 viewer, 50, 500 or 800 sites, refresh every minute, 0.3 s per answer | 0 | 0 of 105 |
| 7 panels, 5 viewers who open it within a minute, 200 or 500 sites | 0 to 1 | 4 to 8 of 525 |
| 7 panels, 5 viewers who open it within a minute, 800 sites | 9 to 15 | 14 to 63 of 525 |
| 2 different panels of the site health summaries, 1 viewer, 800 sites | 9 to 15 | 0 to 11 of 30 |
| 8 different issue panels with limit 100, 1 viewer | 0 | 0 of 120 |
| 12 different issue panels with limit 100, 1 viewer | 0 to 14 | 10 to 49 of 180 |
| 7 panels and one issue panel with limit 1000, 1 viewer | 0 to 12 | 15 to 23 of 120 |

All rows hold for a refresh every minute and 0.3 s per answer. The 7 panels with one viewer, at 800 sites, outside these two conditions:

| Refresh, time per answer | Failed evaluations of 45 | Failed panel queries | Worst single run: evaluations, panel queries |
|---|---|---|---|
| every minute, 0.7 s | 0 to 1 | 0 of 105 | 2, 0 |
| every minute, 0.8 or 1 s | 15 | 0 of 105 | 15, 0 |
| every 30 s, 0.3 s | 0 to 4 | 4 to 12 of 210 | 11, 16 |
| every 10 s, 0.3 s | 0 to 15 | 89 to 90 of 630 | 15, 90 |

As in the first table, the ranges are the lowest and highest mean over the variants. Single runs can be worse.

- **Slow answers:** one query of the site health summaries reads up to 41 pages one after another. An alert rule has 30 s. At 0.8 s per answer, every evaluation of the rule on the summaries ends with "did not answer in time", without any 429. A panel still gets its data, because its read has 60 s.
- **Faster refresh:** the summaries take more requests than the limit allows (429). Every 10 s, a panel that needs about 12 s is also cancelled by the next refresh of the simulation.
- With 500 sites, no query failed in any run with a refresh every 30 or 10 s, or with 0.8 or 1 s per answer.

The numbers of this table and of the list come from a copy of the test with the refresh interval, the answer time and the number of sites changed. That copy is not part of the repository. The load of the test has 799 sites; with exactly 800 (41 pages), the row of one viewer in the first table also had no failure.

**Decision.**

- **The handling of a 429 stays in 1.7.1:** one retry if `Retry-After` is at most 10 seconds, otherwise an error at once. Other answers were tried in the same simulation. Change of the failed queries with the 12 issue panels against this handling, over the eight variants, 30 runs each (minus: fewer failures):

  | Answer to a 429 | Rules, of 45 | Panels, of 180 |
  |---|---|---|
  | one retry after 3 s without `Retry-After` | -0.6 to +6.5 | -23.6 to +1.0 |
  | one retry after 15 s without `Retry-After` | -1.2 to +3.6 | -18.1 to +1.8 |
  | wait for any `Retry-After`, no retry without one | -4.2 to +0.2 | -0.1 to +13.0 |
  | wait for any `Retry-After`, or 15 s without one, once | -4.2 to +3.6 | -18.2 to +13.2 |
  | the same, up to 4 times | -4.2 to +3.6 | -26.9 to +13.1 |
  | wait for any `Retry-After`, or 60 s without one, once | -4.2 to 0 | -0.1 to +12.6 |
  | wait for any `Retry-After`, or 5 s without one, up to 20 times | -5.1 to +3.1 | -26.8 to +13.0 |
  | wait (15 s without `Retry-After`, twice) in alert rules only | -4.7 to -0.2 | +0.7 to +11.3 |
  | wait (15 s without `Retry-After`, 4 times) in panels only | -0.4 to +6.5 | -31.3 to +3.9 |

  The reasons to keep the handling:
  - Near the limit, waiting removes failures. In a second simulation, which is not part of the repository, with answer times between 0.2 and 0.6 s, 8 issue panels lost 6.7 of 120 panel queries if the limit counts the last 60 seconds and a 429 has no `Retry-After`, and none with one retry after 3 or 15 s. With the fixed answer times of `TestLoadNumbers`, these panels lose nothing either way.
  - Far above the limit, waiting moves failures between panels and rules. With 12 issue panels, each of the longer policies was worse in some variant.
  - Except with the 3 s retry, the slowest errors took 30 to 60 seconds instead of at most 23. A rule has 30 seconds.
  - Which wait helps depends on what a real system does, and that is not known: how it counts a minute and whether it sends `Retry-After`.

  Candidate for a later release, after a real 429 was seen: one retry after 3 s if there is no `Retry-After`. It is not free: in one variant it moved failures from panels to rules (means of 30 runs: rules 5.8 to 10.8 of 45, panels 46.2 to 26.4 of 180).

- **No budget** (0020). The limits count per client address, but the plugin does not know who else uses that address, and the two instances of Grafana 13.4.1 do not know each other.
- **800 sites per query of siteHealthSummaries stay,** now for another reason than in 0018. 800 sites need 41 requests. A panel and an alert rule do not share them, so both together need 82 of 100 per minute. That is enough for one viewer with one query of the summaries, a refresh every minute and 0.3 s per answer. It is not enough for five viewers, a second query, a faster refresh or answers of 0.8 s (tables above): viewers share a result for 30 seconds only. The 40 pages and 60 seconds of 0018 stay; the 60 seconds help a panel, not an alert rule with its 30. With 1000 sites and a higher limit for the query, a mean of up to 3 of 45 evaluations of the rules failed in the same simulation, with one viewer (worst single run: 6). `TestDocumentedLimits` checks the 800 sites with one viewer, a refresh every minute and 0.3 s per answer.
- **`isGlobal=false` is still sent** for "Global Issues: No". The API reference says that all issues are returned then, the specification says only those that are not global. A change could silence alert rules. Editor and README say that the effect is unclear.
- **`fabricVnDriven` is not sent.** The specification says that `true` returns only issues of fabric virtual networks. It would remove all others, not add the missing ones.
- **Error texts:**
  - A 403 names the role, because the documents have 403 for a missing permission, and a proxy in between, because a proxy or firewall can answer 403 too.
  - A refused login says that only Basic authentication is supported. Catalyst Center can be set to AES key encryption.
  - The API reference says of siteHealthSummaries: "If data is not ready for the provided endTime, the request will fail, and the error message will indicate the recommended endTime to use to retrieve a complete data set." It names no status and no form of the message. That it is a 400 with the time in epoch milliseconds is the plugin's assumption; a real answer was not seen. For a 400 the plugin takes a number of 13 digits that lies inside the requested range, if there is exactly one and it is no part of a credential of the request, and shows this time, never the text. Otherwise there is no hint.
- **Error codes stay numeric,** as in 1.7.0 (0008). Codes with letters, such as `NCND10307` of `/dna/intent`, are not shown. A data request knows only the token, so a code that repeats the password or the user name cannot be recognized there.
- **Residual risk.** Two values are still taken from an answer: a numeric error code of up to 6 digits, as in 1.7.0, and the recommended `endTime`, a number of 13 digits inside the requested range. A server or proxy that puts a password or user name of such a form into these places gets it shown. The `endTime` is compared with the credentials of its request only, which for a data request is the token.
- **204 ends the site list** if sites were read before. As the first answer it stays an error, because there is always the site Global.
- **The login sends `Content-Type: application/json`,** which the documents require although the request has no body.

**Consequences.** The issues API is the scarce one: a panel with the default limit needs 4 of 50 requests, one with a limit of 1000 needs 40. On large systems the site health summaries are scarce too. A real Catalyst Center was still not measured.
