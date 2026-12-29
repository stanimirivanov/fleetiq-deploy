package manifests

import (
	"errors"
	"reflect"
)

func GatewayPolicy(resource Document, providerLocal bool) error {
	spec := object(resource["spec"])
	listeners := list(spec["listeners"])
	if text(spec["gatewayClassName"]) == "" || len(listeners) != 1 {
		return errors.New("unreviewed Gateway class or listener set")
	}
	port := 443
	if providerLocal {
		port = 8443
		if spec["gatewayClassName"] != "cilium" {
			return errors.New("unreviewed provider Gateway class")
		}
	}
	listener := object(listeners[0])
	tls := object(listener["tls"])
	refs := list(tls["certificateRefs"])
	if listener["name"] != "https" || listener["hostname"] != "fleet.local.test" || listener["protocol"] != "HTTPS" || listener["port"] != port || tls["mode"] != "Terminate" || len(refs) != 1 {
		return errors.New("unreviewed HTTPS listener")
	}
	cert := object(refs[0])
	if text(cert["name"]) == "" || cert["kind"] != "Secret" || cert["group"] != "" || cert["namespace"] != nil || !reflect.DeepEqual(listener["allowedRoutes"], Document{"namespaces": Document{"from": "Same"}}) {
		return errors.New("unreviewed Gateway certificate or route namespace")
	}
	return nil
}

func httpRoutePolicy(resource Document) error {
	expected := Document{
		"parentRefs": []any{Document{"group": "gateway.networking.k8s.io", "kind": "Gateway", "name": "fleetiq", "sectionName": "https"}},
		"hostnames":  []any{"fleet.local.test"},
		"rules": []any{Document{
			"matches":     []any{Document{"path": Document{"type": "PathPrefix", "value": "/"}}},
			"backendRefs": []any{Document{"group": "", "kind": "Service", "name": "fleetiq-edge", "port": 8080, "weight": 1}},
		}},
	}
	if !reflect.DeepEqual(resource["spec"], expected) {
		return errors.New("unreviewed application HTTP route")
	}
	return nil
}

func ciliumIngressPolicy(resource Document, state PreviewState) error {
	expected := Document{"endpointSelector": Document{"matchLabels": Document{"app.kubernetes.io/name": "fleetiq-edge"}}, "ingress": []any{Document{"fromEntities": []any{"ingress"}, "toPorts": []any{Document{"ports": []any{Document{"port": "8080", "protocol": "TCP"}}}}}}}
	if !state.ProviderLocal || len(resource) != 4 || !reflect.DeepEqual(resource["spec"], expected) {
		return errors.New("unreviewed Cilium edge ingress")
	}
	return nil
}
