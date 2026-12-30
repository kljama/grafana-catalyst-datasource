# 0003: http:// needs an explicit setting

Status: accepted (2026-12-30)

**Context.** With an `http://` base URL, the user name, password and token cross the network in clear text. Nothing warned about it.

**Decision.** The backend refuses an `http://` base URL unless `jsonData.allowInsecureHttp` is `true`. The default is `false`. The error text names the setting. This is enforced now, without a release that only warns.

Names in `jsonData` are case-sensitive, and a wrong JSON type is an error. Otherwise a second key such as `ALLOWINSECUREHTTP`, which the editor does not show, could turn http on or the TLS check off, and a text such as `"true"` would silently count as `false`.

**Consequences.** Breaking: existing http datasources, including provisioned ones, stop working until the setting is on or the URL uses https.
