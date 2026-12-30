# Security Policy

## Supported versions

Only the latest release gets security fixes.

## Report a vulnerability

Do not open a public issue. Use GitHub's private reporting:
[Report a vulnerability](https://github.com/kljama/grafana-catalyst-datasource/security/advisories/new).

Please include the plugin and Grafana versions, the steps to reproduce, and the impact.
Remove credentials, tokens, host names and customer data from logs and screenshots.

The fix and the advisory are published together. You are credited unless you ask not to be.

## Out of scope

Report vulnerabilities of Grafana itself to Grafana Labs, and those of Cisco Catalyst Center
to Cisco PSIRT.

## Verify a release

Releases after v1.0.5 carry a SHA-256 file and a build provenance attestation:

```sh
sha256sum --check grafana-catalyst-datasource-<version>.zip.sha256
gh attestation verify grafana-catalyst-datasource-<version>.zip --repo kljama/grafana-catalyst-datasource
```

The plugin is not signed by Grafana. Grafana loads it only when its ID is listed in
`allow_loading_unsigned_plugins`. List only this ID.
