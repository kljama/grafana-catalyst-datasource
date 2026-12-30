# 0005: Verified TLS with a private CA

Status: accepted (2026-12-30)

**Context.** Catalyst Center ships with a certificate from its own CA. Its names do not include the public host name. The only way to connect was to turn verification off.

**Decision.** The plugin uses the standard Grafana fields through the SDK's `HTTPClientOptions`:

| Field | Meaning |
|---|---|
| `jsonData.tlsAuthWithCACert` | use the stored CA certificate instead of the system roots |
| `secureJsonData.tlsCACert` | CA certificate, PEM |
| `jsonData.serverName` | name that the certificate must contain; used together with the CA certificate |

`insecureSkipVerify` keeps its meaning and its default `false`. The plugin overwrites only this one TLS option, so `tlsSkipVerify` has no effect. The option without a stored certificate is an error, not a fallback to the system roots.

**Consequences.** On a real appliance with its factory certificate, only the combination of CA certificate and server name (`dragonfly-kong-frontend`) verifies. Other SDK options that would send more credentials (Basic auth, custom headers) stay off.
