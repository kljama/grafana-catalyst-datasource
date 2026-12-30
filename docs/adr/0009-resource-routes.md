# 0009: Allow-list for the resource routes

Status: accepted (2026-12-30)

**Context.** The `issues` route passed every method and parameter on, with the rights of the service account. An upstream 401 looked like a Grafana 401.

**Decision.** Two routes exist: `sites` and `issues`. Both accept GET only (405 otherwise). `issues` uses `startTime`, `endTime`, `limit` (1 to 25) and `offset` (from 1).

- An unknown parameter is dropped. The request is answered with 200.
- A number outside the range is moved into it (`limit=99999` becomes 25). The request is answered with 200.
- A value that is not a number is a 400.
- A failed Catalyst Center request is always a 502.

Dropping and moving are deliberate: nothing outside the allow-list reaches Catalyst Center either way, and older dashboards and scripts keep working. The answer is `{"response": [...]}` with at most `limit` issues; other fields of the Catalyst Center answer are not passed on.

**Consequences.** Scripts that call the route with other filters get unfiltered results.
