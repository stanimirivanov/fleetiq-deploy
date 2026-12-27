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
	if err := PreviewInventory(resources, state); err != nil {
		return err
	}
	if err := BudgetPolicy(resources); err != nil {
		return err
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
			}
		case "Cluster":
			if err := BaseDataPolicy(resource, state); err != nil {
				return err
			}
		case "ServiceAccount":
			if resource["automountServiceAccountToken"] != false {
				return errors.New("unexpected service account token mount")
			}
		case "Service":
			if name == "fleetiq-backend" || name == "fleetiq-edge" {
				if spec["type"] != "ClusterIP" || spec["externalIPs"] != nil || spec["loadBalancerIP"] != nil || spec["externalName"] != nil || !reflect.DeepEqual(spec["ports"], []any{Document{"name": "http", "port": 8080, "targetPort": "http", "protocol": "TCP"}}) || object(spec["selector"])["app.kubernetes.io/name"] != name {
					return errors.New("unreviewed application Service")
				}
			}
		case "NetworkPolicy":
			if baseNetworkPolicy(name) {
				if err := NetworkPolicy(resource, state.ProviderLocal); err != nil {
					return err
				}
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
	return baseRoutes(resources, state.ProviderLocal)
}

func networkSpec(resources []Document, name string) Document {
	for _, resource := range resources {
		if resource["kind"] == "NetworkPolicy" && object(resource["metadata"])["name"] == name {
			return object(resource["spec"])
		}
	}
	return nil
}
func baseRoutes(resources []Document, providerLocal bool) error {
	backend := networkSpec(resources, "fleetiq-backend")
	edge := networkSpec(resources, "fleetiq-edge")
	database := networkSpec(resources, "fleetiq-db-instances")
	labels := func(component string) Document {
		return Document{"podSelector": Document{"matchLabels": Document{"app.kubernetes.io/name": "fleetiq-" + component}}}
	}
	peerPorts := func(port int) []any { return []any{Document{"protocol": "TCP", "port": port}} }
	dbIngressPeer := labels("backend")
	dbIngressPeer["namespaceSelector"] = Document{"matchLabels": Document{"kubernetes.io/metadata.name": "fleetiq-local"}}
	dbIngress := list(database["ingress"])
	if len(dbIngress) == 0 || !reflect.DeepEqual(dbIngress[0], Document{"from": []any{dbIngressPeer}, "ports": peerPorts(5432)}) {
		return errors.New("database ingress must match selected application namespace")
	}
	if !reflect.DeepEqual(backend["ingress"], []any{Document{"from": []any{labels("edge")}, "ports": peerPorts(8080)}}) {
		return errors.New("backend ingress must be edge-only")
	}
	backendEgress := list(backend["egress"])
	edgeEgress := list(edge["egress"])
	port := 443
	if providerLocal {
		port = 19443
	}
	dbPeer := Document{"namespaceSelector": Document{"matchLabels": Document{"kubernetes.io/metadata.name": "fleetiq-data"}}, "podSelector": Document{"matchLabels": Document{"cnpg.io/cluster": "fleetiq-db"}}}
	if len(backendEgress) != 3 || !reflect.DeepEqual(backendEgress[0], Document{"to": []any{dbPeer}, "ports": peerPorts(5432)}) || !reflect.DeepEqual(object(backendEgress[2])["ports"], peerPorts(port)) {
		return errors.New("backend egress must match the selected database and issuer")
	}
	if len(edgeEgress) != 2 || !reflect.DeepEqual(edgeEgress[0], Document{"to": []any{labels("backend")}, "ports": peerPorts(8080)}) {
		return errors.New("edge egress must remain application scoped")
	}
	return nil
}

func baseNetworkPolicy(name string) bool {
	switch name {
	case "fleetiq-default-deny", "fleetiq-backend", "fleetiq-edge", "fleetiq-db-default-deny", "fleetiq-db-instances":
		return true
	default:
		return false
	}
}
