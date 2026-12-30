# 0008: Errors and logs carry no upstream text

Status: accepted (2026-12-30)

**Context.** Error bodies of Catalyst Center or a proxy were shown to users and logged. Such a page can repeat request headers and with them the token.

**Decision.**

- Users see the API name, the HTTP status, the numeric `errorCode` and texts written by this plugin. They never see upstream text, including the reason phrase, or a full URL.
- An answer with status 200 that is not API data is an error. Catalyst Center answers unknown paths with 200 and HTML.
- A 400 for a time range over 180 days gets its own explanation.
- Logs carry the path, not the URL. An excerpt of an error body is logged at DEBUG level only, with at most 200 characters and without the credentials of the request. Answers of the token API are never logged.

**Consequences.** To see the upstream text, an admin has to turn on DEBUG logging.
