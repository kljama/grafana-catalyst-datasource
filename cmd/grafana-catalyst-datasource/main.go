package main

import (
	"os"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	log "github.com/grafana/grafana-plugin-sdk-go/backend/log"
	"github.com/grafana/grafana-plugin-sdk-go/backend/tracing"

	ds "github.com/kljama/grafana-catalyst-datasource/pkg/backend"
)

// pluginID must match src/plugin.json.
const pluginID = "grafana-catalyst-datasource"

func main() {
	if err := run(); err != nil {
		log.DefaultLogger.Error("plugin stopped", "err", err)
		os.Exit(1)
	}
}

// run does the same as datasource.Manage of the SDK, which does not accept an own
// instance provider (see settingsProvider in pkg/backend/instance.go).
func run() error {
	backend.SetupPluginEnvironment(pluginID)
	if err := backend.SetupTracer(pluginID, tracing.Opts{}); err != nil {
		return err
	}
	d := ds.NewDatasource()
	return backend.Manage(pluginID, backend.ServeOpts{
		CheckHealthHandler:  d,
		QueryDataHandler:    d,
		CallResourceHandler: d,
	})
}
