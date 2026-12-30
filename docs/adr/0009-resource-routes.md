# 0009: Allow-list for the resource routes

Status: accepted (2026-12-30)

**Context.** The `issues` route passed every method and parameter on, with the rights of the service account. An upstream 401 looked like a Grafana 401.

**Decision.** Two routes exist: `sites` and `issues`. Both accept GET only (405 otherwise). `issues` uses `startTime`, `endTime`, `limit` (1 to 25) and `offset` (from 1). Values outside the range are moved into it, other parameters are dropped, and a value that is not a number is a 400. A failed Catalyst Center request is always a 502.

**Consequences.** Scripts that call the route with other filters get unfiltered results.
