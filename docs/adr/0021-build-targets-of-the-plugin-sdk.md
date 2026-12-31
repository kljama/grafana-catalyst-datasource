# 0021: Build targets of the plugin SDK

Status: accepted (2026-12-31), completes 0010

**Context.** Grafana's plugin validator reported the own Magefile and a missing Go build manifest when it got the source (0010).

**Decision.**

- `Magefile.go` calls the build targets of `grafana-plugin-sdk-go/build`. They are wrapped, not imported with `mage:import`, because their `BuildAll` builds six platforms and this plugin supports linux/amd64 only.
- `dist/go_plugin_build_manifest` ships in the zip. It lists the Go files with their SHA-256.
- **The same commit gives the same binary.** The SDK writes the current time into it; here it is `SOURCE_DATE_EPOCH`, or the time of the commit. `-trimpath` keeps paths of the build machine out.
- CI builds the backend, and a release stops if the binary or the manifest is missing.
- The Playwright template tests and their packages are gone: they tested fields of the plugin template that this plugin never had.

**Consequences.** `go.mod` has eight more indirect modules. They are used by the build only: `go version -m` does not list them for the binary, and `govulncheck` finds nothing. With source and zip, the validator now reports "unsigned" only. For this, the constant `tokenPath` was renamed, because it was taken for a secret.
