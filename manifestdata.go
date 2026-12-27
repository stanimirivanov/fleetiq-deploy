// Package manifestdata supplies reviewed declarative inputs to the installed
// FleetIQ manifest verifier. The offline preview matrix does not execute or
// embed the retired deployment helpers.
package manifestdata

import "embed"

//go:embed charts/fleetiq-runtime/Chart.yaml charts/fleetiq-runtime/values.yaml charts/fleetiq-runtime/values.schema.json charts/fleetiq-runtime/qualified-edge.json
//go:embed charts/fleetiq-runtime/templates/_helpers.tpl charts/fleetiq-runtime/templates/analytics-network.yaml charts/fleetiq-runtime/templates/analytics.yaml charts/fleetiq-runtime/templates/cilium-ingress.yaml charts/fleetiq-runtime/templates/gateway.yaml charts/fleetiq-runtime/templates/network.yaml charts/fleetiq-runtime/templates/rebuild-current-observer-network.yaml charts/fleetiq-runtime/templates/workloads.yaml
//go:embed charts/fleetiq-data/Chart.yaml charts/fleetiq-data/values.yaml charts/fleetiq-data/values.schema.json charts/fleetiq-data/templates
//go:embed environments/local-preview/*.yaml environments/qualified-local-preview/*.yaml environments/local-installation/bootstrap/*.yaml
var reviewed embed.FS

func Reviewed() embed.FS { return reviewed }
