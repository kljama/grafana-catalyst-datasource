# 0019: Lists that panels share

Status: accepted (2026-12-31), extends 0002 and 0018

**Context.** Every panel, viewer and refresh read its own list from Catalyst Center. Five viewers of one dashboard needed five times the requests.

**Decision.** Panels of one data source share the complete lists that they have read (`pkg/backend/read_cache.go`).

| Who asks | What it gets |
|---|---|
| Panel | a list whose read began at most `cacheSeconds` ago: 30 by default, 0 to 300. 0: nothing is shared |
| Panel, while another panel reads the same list | the result of that read. If it takes longer than 5 seconds after its start, the panel also reads itself, and the first result counts |
| Query with the header `FromAlert` | its own read, as in 1.6.0 |
| Save & test, variables | their own requests, as in 1.6.0 |

- **Age** counts from the first request of the read, not from its end. If the read began a second or more before the panel asked, a notice names the age.
- **Alert rules** are recognized by the header `FromAlert` of Grafana. Any user can send it. That only makes the plugin read again, as another limit in the query does. The rule of 0018 stays: equal site health summaries that are read at the same moment are read once, also for alert rules.
- **Not kept:** failures, and lists with a notice that something is missing.
- **Other users:** a read goes on if the panel that started it goes away and another one waits for it; it stops when nobody waits. If the read fails or hangs, the other panel reads itself.
- **What makes a list different:** the API, all filters, the number of rows and the time range. A list is always read as a whole, so pages of different age are never combined. Site health of the older API gets no time in the request if the range ends now, so its list does not depend on the range.
- **Time range:** a range that ends now moves on with each refresh. An older list is used if both ends have moved on by no more than the time that has passed, and by at most a tenth of the range. Any other range needs its own list.
- **Isolation:** the lists belong to the instance of the data source (0002). Other organizations, data sources, credentials and changed settings have another instance. Grafana 13.4.1 has separate instances for panels and alert rules.
- **Memory:** at most 32 MiB (estimated) and 200 lists per instance. The oldest go first, and a timer removes what is too old.
- **Shared rows are never changed.** The column `siteHierarchy` is added to a copy.

**Alternatives.** The query caching of Grafana is part of Enterprise and Cloud only. A cache of single HTTP answers would mix pages of different age in one list. Old lists for alert rules would let two evaluations use the same data.

**Result.** `TestLoadNumbers` simulates 5 minutes: 300 issues, 500 sites, a dashboard with 7 panels that refreshes every minute, and 3 alert rules. The same test ran with the code of 1.6.0. The numbers are means of 30 runs, in which the rules start at different seconds of the minute. "Two instances" is Grafana 13.4.1.

| Limit and users | Panels 1.6.0 | 1.7.0 | Alerts 1.6.0 | 1.7.0 | Requests 1.6.0 | 1.7.0 |
|---|---|---|---|---|---|---|
| no limit, 1 viewer | 35 of 35 | 35 | | | 328 | 268 |
| no limit, 5 viewers, rules, two instances | 175 of 175 | 175 | 15 of 15 | 15 | 1841 | 725 |
| 50/min, 5 viewers | 26.9 of 175 | 86.1 | | | 440-451 | 343-358 |
| 50/min, rules only | | | 15 of 15 | 15 | 213 | 213 |
| 50/min, 1 viewer, rules | 24.9 of 35 | 28.6 | 1.7 of 15 | 2.3 | 276-319 | 266-311 |
| 50/min, 1 viewer, rules, two instances | 25.6 of 35 | 28.4 | 1.5 of 15 | 2.2 | 262-308 | 260-303 |
| 50/min, 5 viewers, rules, two instances | 26.3 of 175 | 85.1 | 0.6 of 15 | 0.8 | 448-472 | 348-374 |
| 50/min, 200 sites, 5 viewers, rules, two instances | 39.0 of 175 | 117.0 | 0.9 of 15 | 6.7 | 427-450 | 297-349 |
| 100/min, 5 viewers, rules, two instances | 51.4 of 175 | 122.8 | 1.4 of 15 | 8.3 | 663-684 | 545-586 |
| 50/min per API, 1 viewer, rules, two instances | 33.2 of 35 | 33.2 | 12.0 of 15 | 12.0 | 488-514 | 428-454 |

In the last load, the dashboard and the rules need about as many requests as the limit allows, and one site health query per minute fails. Chance decides whether it belongs to a panel or a rule. In 240 runs, the alert rules had 11.6 instead of 12.2 successes and the panels 33.6 instead of 32.9.

**Consequences.** A panel can show data that is up to 30 seconds old. Alert rules gain only what panels do not use: next to a dashboard at the limit, most of them still fail (0020). A real Catalyst Center was not measured.
