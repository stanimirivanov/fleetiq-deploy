package manifests_test

import (
	"strings"
	"testing"

	"github.com/stanimirivanov/fleetiq-deploy/internal/manifests"
)

const basePreviewIdentities = `v1 Namespace - fleetiq-local
v1 Namespace - fleetiq-data
v1 ResourceQuota fleetiq-local fleet-budget
v1 ResourceQuota fleetiq-data fleet-data-budget
v1 ServiceAccount fleetiq-local fleetiq-backend
apps/v1 Deployment fleetiq-local fleetiq-backend
v1 Service fleetiq-local fleetiq-backend
v1 ServiceAccount fleetiq-local fleetiq-edge
apps/v1 Deployment fleetiq-local fleetiq-edge
v1 Service fleetiq-local fleetiq-edge
networking.k8s.io/v1 NetworkPolicy fleetiq-local fleetiq-backend
networking.k8s.io/v1 NetworkPolicy fleetiq-local fleetiq-edge
networking.k8s.io/v1 NetworkPolicy fleetiq-local fleetiq-default-deny
networking.k8s.io/v1 NetworkPolicy fleetiq-data fleetiq-db-default-deny
networking.k8s.io/v1 NetworkPolicy fleetiq-data fleetiq-db-instances
gateway.networking.k8s.io/v1 Gateway fleetiq-local fleetiq
gateway.networking.k8s.io/v1 HTTPRoute fleetiq-local fleetiq
postgresql.cnpg.io/v1 Cluster fleetiq-data fleetiq-db`
const analyticsIdentities = `v1 ServiceAccount fleetiq-local fleetiq-analytics-worker
apps/v1 Deployment fleetiq-local fleetiq-analytics-worker
networking.k8s.io/v1 NetworkPolicy fleetiq-local fleetiq-analytics-worker
v1 ServiceAccount fleetiq-local fleetiq-notification-worker
apps/v1 Deployment fleetiq-local fleetiq-notification-worker
networking.k8s.io/v1 NetworkPolicy fleetiq-local fleetiq-notification-worker
v1 ServiceAccount fleetiq-local fleetiq-alertmanager
apps/v1 Deployment fleetiq-local fleetiq-alertmanager
networking.k8s.io/v1 NetworkPolicy fleetiq-local fleetiq-alertmanager
v1 Service fleetiq-local fleetiq-alertmanager
networking.k8s.io/v1 NetworkPolicy fleetiq-data fleetiq-db-analytics`

func previewIdentities(rows string) []manifests.Document {
	var docs []manifests.Document
	for _, line := range strings.Split(rows, "\n") {
		parts := strings.Fields(line)
		metadata := manifests.Document{"name": parts[3]}
		if parts[2] != "-" {
			metadata["namespace"] = parts[2]
		}
		docs = append(docs, manifests.Document{"apiVersion": parts[0], "kind": parts[1], "metadata": metadata})
	}
	return docs
}
func TestPreviewInventoryRequiresEveryRegisteredIdentity(t *testing.T) {
	for _, state := range manifests.PreviewStates() {
		rows := basePreviewIdentities
		if state.Analytics {
			rows += "\n" + analyticsIdentities
		}
		if state.ProviderLocal {
			rows += "\ncilium.io/v2 CiliumNetworkPolicy fleetiq-local fleetiq-gateway-ingress"
		}
		resources := previewIdentities(rows)
		if err := manifests.PreviewInventory(resources, state); err != nil {
			t.Fatal(err)
		}
		resources[0] = resources[1]
		if err := manifests.PreviewInventory(resources, state); err == nil {
			t.Fatal("duplicate identity accepted")
		}
	}
	docs := previewIdentities(basePreviewIdentities)
	docs[0]["apiVersion"] = "other/v1"
	if err := manifests.PreviewInventory(docs, manifests.PreviewState{}); err == nil {
		t.Fatal("unregistered GVK accepted")
	}
}
