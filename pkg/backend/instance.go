package backend

import (
	"bytes"
	"context"
	"maps"
	"net/http"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/backend/datasource"
	"github.com/grafana/grafana-plugin-sdk-go/backend/instancemgmt"
)

// dsInstance is one configured datasource with all its state: settings, HTTP
// connections, token and site list. Nothing is shared between instances
// (ADR-0002).
type dsInstance struct {
	Settings  *InstanceSettings
	client    *Client
	sites     *SiteTranslator
	transport *http.Transport

	summaries summaryState
	reads     readCache
}

// newInstance is called by the SDK's instance manager for a new or changed
// datasource. Its errors are shown to users.
func newInstance(ctx context.Context, ds backend.DataSourceInstanceSettings) (instancemgmt.Instance, error) {
	s, err := ParseInstanceSettings(ds.JSONData, ds.DecryptedSecureJSONData)
	if err != nil {
		return nil, err
	}
	hc, transport, err := newHTTPClient(ctx, ds, s)
	if err != nil {
		return nil, err
	}
	client := NewClient(hc, s)
	return &dsInstance{Settings: s, client: client, sites: NewSiteTranslator(client), transport: transport,
		reads: readCache{maxAge: s.CacheTime}}, nil
}

// Dispose is called by the instance manager after the instance was replaced.
func (i *dsInstance) Dispose() {
	i.reads.close()
	i.transport.CloseIdleConnections()
}

// settingsProvider is the SDK's instance provider (cache key: datasource ID, UID
// and namespace) with a stricter update check. The SDK only compares the update
// time, which Grafana stores in seconds: a second edit within the same second,
// for example to turn TLS verification on again, would have no effect.
type settingsProvider struct{ instancemgmt.InstanceProvider }

func (p settingsProvider) NeedsUpdate(ctx context.Context, pc backend.PluginContext, cached instancemgmt.CachedInstance) bool {
	a, b := pc.DataSourceInstanceSettings, cached.PluginContext.DataSourceInstanceSettings
	return !bytes.Equal(a.JSONData, b.JSONData) ||
		!maps.Equal(a.DecryptedSecureJSONData, b.DecryptedSecureJSONData) ||
		p.InstanceProvider.NeedsUpdate(ctx, pc, cached)
}

func newInstanceManager() instancemgmt.InstanceManager {
	return instancemgmt.NewInstanceManagerWrapper(settingsProvider{datasource.NewInstanceProvider(newInstance)})
}
