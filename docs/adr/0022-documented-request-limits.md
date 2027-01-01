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

`TestLoadNumbers` simulates these limits for 15 minutes, with three alert rules (100 issues, site health summaries, older site health) that are evaluated every minute and a dashboard that refreshes every minute. Each load ran with a minute that starts with the clock and with the last 60 seconds, with and without `Retry-After`, and with rules and panels in one instance and in two (Grafana 13.4.1). The ranges cover these variants:

| Dashboard | Failed evaluations of 45 | Failed panel queries |
|---|---|---|
| none | 0 | |
| 7 panels, 1 viewer, 50, 500 or 800 sites | 0 | 0 of 105 |
| 7 panels, 5 viewers who open it within a minute, 200 or 500 sites | 0.2 to 0.5 | 4 to 8 of 525 |
| 12 different issue panels with limit 100, 1 viewer | 6 to 14 | 9 to 46 of 180 |
| 7 panels and one issue panel with limit 1000, 1 viewer | 4 to 10 | 15 to 24 of 120 |

**Decision.**

- **The handling of a 429 stays:** one retry if `Retry-After` is at most 10 seconds, otherwise an error at once. Waiting longer was measured with the 12 issue panels, 30 runs each. It moves the failures, it does not remove them, because the requests stay above the limit:

  | Answer to a 429 | Rules, of 45 | Panels, of 180 |
  |---|---|---|
  | wait for any `Retry-After`, or 15 s without one | from 3.6 fewer to 4.2 more | from 13.0 fewer to 18.6 more |
  | the same, up to 4 times | from 3.6 fewer to 4.2 more | from 12.4 fewer to 26.9 more |
  | wait only in alert rules | 0.3 to 4.7 more | 0.4 to 11.5 fewer |
  | wait only in panels | from 6.4 fewer to 0.1 more | from 2.7 fewer to 31.2 more |
  | wait for any `Retry-After`, or 60 s without one | up to 4.2 more | up to 12.4 fewer |

  In every line, rules or panels that 1.7.0 answered fail in some variant. An error that came after 3 seconds can take 60 seconds. A rule has 30 seconds, so most waits for the next minute do not fit.
- **No budget** (0020). The limits count per client address, but the plugin does not know who else uses that address, and the two instances of Grafana 13.4.1 do not know each other.
- **800 sites per query of siteHealthSummaries stay,** now for another reason than in 0018. 800 sites need 41 requests. A panel and an alert rule do not share them, so both together need 82 of 100 per minute. With 1000 sites and a higher limit for the query, 1 to 5 of 15 evaluations failed in the same simulation. The memory is no reason: 1200 rows needed 31 MiB. `TestDocumentedLimits` checks the 800 sites.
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

**Consequences.** The issues API is the scarce one: a panel with the default limit needs 4 of 50 requests, one with a limit of 1000 needs 40. A real Catalyst Center was still not measured.
