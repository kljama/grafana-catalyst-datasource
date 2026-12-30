# 0006: Redirects stay on the same origin

Status: accepted (2026-12-30)

**Context.** Go follows redirects and sends the custom `X-Auth-Token` header to every target. For the same host name it also sends Basic auth from https to http.

**Decision.** A redirect is followed only to the same scheme, host and port, or from http to https on the same host name. Everything else is an error that says whether host, port or scheme differ. The target itself is only in the log, because it is text of the other side and can carry the token (0008).

**Consequences.** A base URL that relies on a redirect to another host must be replaced by the final address.
