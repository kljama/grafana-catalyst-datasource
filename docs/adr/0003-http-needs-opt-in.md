# 0003: http:// needs an explicit setting

Status: accepted (2026-12-30)

**Context.** With an `http://` base URL, the user name, password and token cross the network in clear text. Nothing warned about it.

**Decision.** The backend refuses an `http://` base URL unless `jsonData.allowInsecureHttp` is `true`. The default is `false`. The error text names the setting. This is enforced now, without a release that only warns.

Names in `jsonData` are case-sensitive. Otherwise a second key such as `ALLOWINSECUREHTTP`, which the editor does not show, could turn http on or the TLS check off.

A wrong JSON type of `baseUrl`, `insecureSkipVerify`, `allowInsecureHttp`, `tlsAuthWithCACert` or `serverName` is an error, because the user believes that the setting is in effect. `"false"` in quotes, an empty text and `0` count as `false`; `"true"` in quotes stays an error. A wrong type of any other setting is ignored with a warning in the log: 1.0.5 ignored these settings, and they cannot weaken the security.

**Consequences.** Breaking: existing http datasources, including provisioned ones, stop working until the setting is on or the URL uses https.
