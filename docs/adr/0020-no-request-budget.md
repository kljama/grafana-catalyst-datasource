# 0020: No request budget

Status: accepted (2026-12-31); 0022 has the limits that Cisco documents, the decision stays

**Context.** Catalyst Center refuses requests with 429 when there are too many. A budget in the plugin was built and reviewed before 1.7.0: it learned the limit from the first 429, let queries wait, and reserved requests for alert rules. It was not released:

- Nobody has measured the limit of a real Catalyst Center: neither the number, nor the time it counts for, nor whether it counts per API. A wrong guess delayed or failed queries that 1.6.0 answered.
- Grafana 13.4.1 runs alert rules and panels in separate instances of the data source. Each instance counted for itself, so together they exceeded the limit, and the rules had no priority over the panels.
- Queries that waited for the budget made dashboards load for up to 49 seconds, and an alert rule that joined such a query failed.

**Decision.**

- The plugin has no request budget: no configured or learned limit, no reserve, no priority and no queue for the limit. It does not try to find out which instance runs alert rules.
- A 429 is handled for each request as in 1.6.0 (0007): one retry if `Retry-After` is at most 10 seconds, otherwise an error.
- Fewer requests come from sharing lists between panels (0019).
- **One 429 is not hidden any more.** A site health query without a site type reads two lists. If one of them is refused with 429, the query is an error. Before, it returned half of the sites with a notice, and alert rules do not show notices.

**Consequences.** At the request limit, panels and alert rules can fail, as in 1.6.0. Which ones fail depends on the order of the requests. A budget can come back when the limit of a real system is known.
