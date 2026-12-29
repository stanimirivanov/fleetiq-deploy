package manifests

import (
	"errors"
	"fmt"
	"slices"
)

// PreviewInventory checks the closed GVK/name/namespace set independently of
// the Helm and Kustomize output. Product workload, retention, route, quota and
// credential policies must also pass before a full manifest receipt is issued.
func PreviewInventory(resources []Document, state PreviewState) error {
	if !slices.Contains(PreviewStates(), state) {
		return errors.New("unregistered preview state")
	}
	type identity struct{ api, kind, namespace, name string }
	expected := make(map[identity]bool)
	add := func(api, kind, namespace, name string) { expected[identity{api, kind, namespace, name}] = true }
	for _, namespace := range []string{"fleetiq-local", "fleetiq-data"} {
		add("v1", "Namespace", "", namespace)
	}
	add("v1", "ResourceQuota", "fleetiq-local", "fleet-budget")
	add("v1", "ResourceQuota", "fleetiq-data", "fleet-data-budget")
	components := []string{"backend", "edge"}
	if state.Analytics {
		components = append(components, "analytics-worker", "notification-worker", "alertmanager")
	}
	for _, component := range components {
		name := "fleetiq-" + component
		add("v1", "ServiceAccount", "fleetiq-local", name)
		add("apps/v1", "Deployment", "fleetiq-local", name)
		if component == "backend" || component == "edge" || component == "alertmanager" {
			add("v1", "Service", "fleetiq-local", name)
		}
		add("networking.k8s.io/v1", "NetworkPolicy", "fleetiq-local", name)
	}
	add("networking.k8s.io/v1", "NetworkPolicy", "fleetiq-local", "fleetiq-default-deny")
	for _, name := range []string{"default-deny", "instances"} {
		add("networking.k8s.io/v1", "NetworkPolicy", "fleetiq-data", "fleetiq-db-"+name)
	}
	if state.Analytics {
		add("networking.k8s.io/v1", "NetworkPolicy", "fleetiq-data", "fleetiq-db-analytics")
	}
	for _, kind := range []string{"Gateway", "HTTPRoute"} {
		add("gateway.networking.k8s.io/v1", kind, "fleetiq-local", "fleetiq")
	}
	add("postgresql.cnpg.io/v1", "Cluster", "fleetiq-data", "fleetiq-db")
	if state.ProviderLocal {
		add("cilium.io/v2", "CiliumNetworkPolicy", "fleetiq-local", "fleetiq-gateway-ingress")
	}
	if len(resources) != len(expected) {
		return fmt.Errorf("incorrect preview inventory size: expected %d", len(expected))
	}
	for _, resource := range resources {
		api, _ := resource["apiVersion"].(string)
		kind, _ := resource["kind"].(string)
		metadata, _ := resource["metadata"].(Document)
		namespace, _ := metadata["namespace"].(string)
		name, _ := metadata["name"].(string)
		key := identity{api, kind, namespace, name}
		if !expected[key] {
			return errors.New("unregistered or duplicate preview resource")
		}
		delete(expected, key)
	}
	return nil
}
