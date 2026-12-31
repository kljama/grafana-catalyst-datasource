//go:build mage

package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/grafana/grafana-plugin-sdk-go/build"
	"github.com/magefile/mage/sh"
)

// The backend is built with the targets of the Grafana plugin SDK (ADR-0021). They are
// wrapped, not imported with mage:import: their BuildAll builds six platforms, and this
// plugin supports linux/amd64 only.

var Default = BuildAll

const (
	pluginID    = "grafana-catalyst-datasource"
	mainPackage = "./cmd/grafana-catalyst-datasource"

	// Variable of the SDK with the build info as JSON.
	buildInfoVar = "github.com/grafana/grafana-plugin-sdk-go/build/buildinfo.buildInfoJSON"
)

func init() {
	_ = build.SetBeforeBuildCallback(func(cfg build.Config) (build.Config, error) {
		if cfg.Env == nil { // only the manifest is written
			return cfg, nil
		}
		cfg.RootPackagePath = mainPackage
		// No paths of the build machine in the binary.
		cfg.Env["GOFLAGS"] = strings.TrimSpace(os.Getenv("GOFLAGS") + " -trimpath")
		info, err := buildInfo()
		if err != nil {
			return cfg, err
		}
		cfg.CustomVars = map[string]string{buildInfoVar: info}
		return cfg, nil
	})
}

// buildInfo replaces the build info of the SDK, which has the current time: the same commit
// has to give the same binary. The time is SOURCE_DATE_EPOCH or that of the commit.
func buildInfo() (string, error) {
	text, err := os.ReadFile("package.json")
	if err != nil {
		return "", err
	}
	var pkg struct{ Version string }
	if err := json.Unmarshal(text, &pkg); err != nil {
		return "", fmt.Errorf("package.json: %w", err)
	}
	info := map[string]any{"pluginID": pluginID, "version": pkg.Version}
	epoch := os.Getenv("SOURCE_DATE_EPOCH")
	if epoch == "" {
		epoch, _ = sh.Output("git", "log", "-1", "--format=%ct") // no git: no time
	}
	if seconds, err := strconv.ParseInt(strings.TrimSpace(epoch), 10, 64); err == nil {
		info["time"] = seconds * 1000
	}
	out, err := json.Marshal(info)
	return string(out), err
}

// BuildAll builds the released backend, linux/amd64 only, and the build manifest.
func BuildAll() error { return build.Build{}.Linux() }

// Build does the same as BuildAll.
func Build() error { return BuildAll() }

// Debug builds the backend for linux/amd64 with debug information, for delve.
func Debug() error { return build.Build{}.DebugLinuxAMD64() }

// Clean removes only backend files from dist/ (it keeps the frontend, such as plugin.json).
func Clean() error {
	files, err := filepath.Glob(filepath.Join("dist", pluginID+"_*"))
	if err != nil {
		return err
	}
	for _, file := range append(files, filepath.Join("dist", "go_plugin_build_manifest")) {
		if err := os.Remove(file); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

// Coverage runs the backend tests and writes a report to coverage/.
func Coverage() error { return build.Coverage() }
