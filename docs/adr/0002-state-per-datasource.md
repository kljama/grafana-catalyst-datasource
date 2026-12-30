# 0002: State per datasource through the SDK instance manager

Status: accepted (2026-12-30)

**Context.** Token and site list were cached per datasource UID. UIDs are unique per organization only, and one plugin process serves all organizations. The caches also ignored changed settings.

**Decision.** The plugin SDK's instance manager creates one instance per datasource. It holds the settings, the HTTP client, the token and the site list. There are no package-level caches.

The SDK replaces an instance when its update time changes. Grafana can store that time in whole seconds, so the plugin also compares the settings (`settingsProvider` in `pkg/backend/instance.go`). `datasource.Manage` does not accept such a provider, therefore `main.go` calls the same SDK functions itself.

**Consequences.** Every settings change takes effect with the next request and costs one new login.
