# 0002: State per datasource through the SDK instance manager

Status: accepted (2026-12-30)

**Context.** Token and site list were cached per datasource UID. UIDs are unique per organization only, and one plugin process serves all organizations. The caches also ignored changed settings.

**Decision.** The plugin SDK's instance manager creates one instance per datasource. It holds the settings, the HTTP client, the token and the site list. There are no package-level caches.

The SDK replaces an instance when its update time changes. Grafana can store that time in whole seconds, so the plugin also compares the settings (`settingsProvider` in `pkg/backend/instance.go`). `datasource.Manage` does not accept such a provider, therefore `main.go` calls the same SDK functions itself.

**Consequences.** The plugin uses changed settings with the first request that carries them, at the cost of one new login. Grafana itself can pass the old settings on for up to 5 seconds after an edit, because it caches data sources for that time (`DefaultCacheTTL` in `pkg/services/datasources/service/cache.go`; measured with 12.1.1 and 13.4.1). Changed secrets are passed on at once, so a new password can reach the old address in this window. A token never reaches another address than the one that issued it.
