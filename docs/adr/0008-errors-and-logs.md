# 0008: Errors and logs carry no upstream text

Status: accepted (2026-12-30), extended by 0022 (error codes with letters, time of an error)

**Context.** Error bodies of Catalyst Center or a proxy were shown to users and logged. Such a page can repeat request headers and with them the token.

**Decision.**

- Users see the API name, the HTTP status, the numeric `errorCode` and texts written by this plugin. They never see upstream text, including the reason phrase, or a full URL.
- An answer with status 200 that is not API data is an error. Catalyst Center answers unknown paths with 200 and HTML.
- A 400 for a time range over 180 days gets its own explanation.
- Logs carry the API path, not the URL or its proxy prefix (0014). An excerpt of an error body is logged at DEBUG level only, with at most 200 characters and without the credentials of the request. JSON escaping is undone first, so that an escaped password is found as well. Answers of the token API are never logged.
- The target of a redirect is upstream text too. Users see only whether host, port or scheme differ; the log names scheme and host.
- Grafana's diagnostics capture (request header `X-Grafana-HAR-Capture`, "Download diagnostics") gets nothing from this plugin. The plugin SDK would return all upstream traffic with it, including the header `X-Auth-Token` and the answer of the token API. The HTTP client is therefore built without the SDK's `ContextualMiddleware`, the only way in for the capture. A redaction of known headers would not be enough, because a proxy can repeat the token anywhere.

**Consequences.** To see the upstream text, an admin has to turn on DEBUG logging. A diagnostics bundle contains no requests of this plugin. Headers that Grafana wants to forward to a data source, such as `FromAlert`, are not sent to Catalyst Center.
