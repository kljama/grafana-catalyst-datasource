# 0014: The path of the base URL is the proxy prefix

Status: accepted (2026-12-30)

**Context.** A reverse proxy can serve Catalyst Center below a path. The plugin used that path only if the base URL went on with `/dna`. From `https://gw/proxy/dnac` it dropped the path without a message, although the settings page asked for "any proxy prefixes".

**Decision.** The prefix is everything before the first segment `dna`, or the whole path if there is none. Query and fragment are ignored as before.

The log shows only the API path, without the prefix. `https://admin/pw@host` is a valid URL with host `admin` and path `/pw@host`: a mistyped password would get into the log now that the path is used. A server can repeat the path in its answer, so the prefix is also removed from the excerpts in the DEBUG log (0008), in the plain, URL, HTML and JSON spelling. This happens after the credentials are removed: a short prefix can be a part of a token, which would then not be found.

**Consequences.** `https://gw/proxy/dnac` and `https://gw/proxy/dnac/dna` mean the same. A base URL with a path that does not belong there, such as `https://catalyst.example.com/login`, worked before and fails now. If the server answers with 404, 405 or a web page, the error names the base URL as the likely cause. With any other status it shows only the status.

A server that repeats only a part of the prefix can still get that part into the DEBUG log.
