# 0004: No user info in the base URL

Status: accepted (2026-12-30)

**Context.** `https://user:password@host` was accepted. `jsonData` is readable for every Viewer, and the URL was logged.

**Decision.** Backend and editor reject a base URL with user info. The error is a fixed text and does not repeat the URL. An `@` anywhere after a port counts as user info: in `https://admin:12/3@host` a parser sees host `admin` and port 12, but it is a password with a slash.

**Consequences.** Breaking for a proxy that needs Basic auth through the URL. There is no replacement.
