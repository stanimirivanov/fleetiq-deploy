package manifests

import (
	"errors"
	"fmt"
	"reflect"
)

// BasePreviewPolicy preserves the portable and provider-local ordinary
// resource policy. Analytics resources also require their separate exact
// worker, receiver and database route checks.
func BasePreviewPolicy(resources []Document, state PreviewState, qualifiedEdge string) error {
	return previewPolicy(resources, state, qualifiedEdge, false)
}
func previewPolicy(resources []Document, state PreviewState, qualifiedEdge string, scoped bool) error {
	if err := PreviewInventory(resources, state); err != nil {
		return err
	}
	if err := BudgetPolicy(resources); err != nil {
		return err
	}
	var backend Document
	for _, resource := range resources {
		if resource["kind"] == "Deployment" && object(resource["metadata"])["name"] == "fleetiq-backend" {
			backend = resource
			break
		}
	}
	for _, resource := range resources {
		kind := resource["kind"]
		meta := object(resource["metadata"])
		name := text(meta["name"])
		spec := object(resource["spec"])
		annotations := object(meta["annotations"])
		if annotations["helm.sh/hook"] != nil {
			return errors.New("recurring migration hooks refused")
		}
		switch kind {
		case "Namespace":
			labels := object(meta["labels"])
			if labels["pod-security.kubernetes.io/enforce"] != "restricted" || labels["pod-security.kubernetes.io/enforce-version"] != "v1.35" || annotations["argocd.argoproj.io/sync-options"] != "Prune=false,Delete=false" {
				return errors.New("unreviewed retained namespace policy")
			}
		case "Deployment":
			if name == "fleetiq-backend" || name == "fleetiq-edge" {
				if err := BaseWorkloadPolicy(resource, state, qualifiedEdge); err != nil {
					return err
				}
			} else if err := workloadPolicy(resource, state, "", backend, scoped); err != nil {
				return err
			}
		case "Cluster":
			if scoped {
				continue
			}
			if err := BaseDataPolicy(resource, state); err != nil {
				return err
			}
		case "ServiceAccount":
			if resource["automountServiceAccountToken"] != false {
				return errors.New("unexpected service account token mount")
			}
		case "Service":
			portName, port := "http", 8080
			if name == "fleetiq-alertmanager" {
				portName, port = "router", 9093
			}
			expected := Document{"type": "ClusterIP", "selector": appLabels(name), "ports": []any{Document{"name": portName, "port": port, "targetPort": portName, "protocol": "TCP"}}}
			if !reflect.DeepEqual(spec, expected) {
				return errors.New("unreviewed application Service")
			}
		case "NetworkPolicy":
			if err := NetworkPolicy(resource, state.ProviderLocal); err != nil {
				return err
			}
		case "CiliumNetworkPolicy":
			if err := ciliumIngressPolicy(resource, state); err != nil {
				return err
			}
		case "Gateway":
			if err := GatewayPolicy(resource, state.ProviderLocal); err != nil {
				return err
			}
		case "HTTPRoute":
			if err := httpRoutePolicy(resource); err != nil {
				return err
			}
		case "ResourceQuota":
			hard := object(spec["hard"])
			if len(hard) < 5 || state.ProviderLocal && meta["namespace"] == "fleetiq-data" && (hard["requests.storage"] != "8Gi" || fmt.Sprint(hard["persistentvolumeclaims"]) != "4") {
				return errors.New("unreviewed resource quota")
			}
		}
	}
	return nil
}
