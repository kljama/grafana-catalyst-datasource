# 0014: The path of the base URL is the proxy prefix

Status: accepted (2026-12-30)

**Context.** A reverse proxy can serve Catalyst Center below a path. The plugin used that path only if the base URL went on with `/dna`. From `https://gw/proxy/dnac` it dropped the path without a message, although the settings page asked for "any proxy prefixes".

**Decision.** The prefix is everything before the first segment `dna`, or the whole path if there is none. Query and fragment are ignored as before.

The log shows only the API path, without the prefix. `https://admin/pw@host` is a valid URL with host `admin` and path `/pw@host`: a mistyped password would get into the log now that the path is used.

**Consequences.** `https://gw/proxy/dnac` and `https://gw/proxy/dnac/dna` mean the same. A base URL with a path that does not belong there, such as `https://catalyst.example.com/login`, worked before and fails now. The error names the base URL as the likely cause.
