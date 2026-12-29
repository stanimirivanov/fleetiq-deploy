// Package manifestdata supplies reviewed declarative inputs to the installed
// FleetIQ manifest verifier. The offline preview matrix does not execute or
// embed the retired deployment helpers.
package manifestdata

import (
	"embed"
	"encoding/json/v2"
)

//go:embed charts/fleetiq-runtime/Chart.yaml charts/fleetiq-runtime/values.yaml charts/fleetiq-runtime/values.schema.json charts/fleetiq-runtime/qualified-edge.json
//go:embed charts/fleetiq-runtime/templates/_helpers.tpl charts/fleetiq-runtime/templates/analytics-network.yaml charts/fleetiq-runtime/templates/analytics.yaml charts/fleetiq-runtime/templates/cilium-ingress.yaml charts/fleetiq-runtime/templates/gateway.yaml charts/fleetiq-runtime/templates/network.yaml charts/fleetiq-runtime/templates/rebuild-current-observer-network.yaml charts/fleetiq-runtime/templates/workloads.yaml
//go:embed charts/fleetiq-data/Chart.yaml charts/fleetiq-data/values.yaml charts/fleetiq-data/values.schema.json charts/fleetiq-data/templates
//go:embed environments/local-preview/*.yaml environments/qualified-local-preview/*.yaml environments/local-installation/bootstrap/*.yaml
//go:embed charts/fleetiq-minimal-demo-operations environments/minimal-demo/*.yaml environments/minimal-demo/backend.json
//go:embed operations/workload-database/base operations/workload-database/example operations/workload-database/demo/kustomization.yaml
//go:embed harness/manifests/conftest.toml harness/manifests/rebuild-current.rego
//go:embed operations/rebuild-current/*.yaml operations/rebuild-current/*.sql operations/rebuild-current-observer/kustomization.yaml operations/rebuild-current-observer/acl.sql operations/rebuild-current-observer/revoke.sql operations/rebuild-current-owner/*/kustomization.yaml
var reviewed embed.FS

func Reviewed() embed.FS { return reviewed }

//go:embed local/artifacts.lock.json
var artifacts string

// AlertmanagerImage reads the existing product lock independently of chart defaults.
func AlertmanagerImage() string {
	var lock struct {
		Images struct {
			Alertmanager string `json:"alertmanager"`
		} `json:"images"`
	}
	if json.Unmarshal([]byte(artifacts), &lock) != nil {
		return ""
	}
	return lock.Images.Alertmanager
}

// Projection declarations are staged only for the isolated reader contract.
// The pinned historical carrier is inert chart data, never an executable.
//
//go:embed charts/fleetiq-runtime/templates/projection-reader.yaml charts/fleetiq-runtime/projection-reader-publication.json charts/fleetiq-runtime/files/projection-reader-recovery.py
var projection embed.FS

func Projection() embed.FS { return projection }
