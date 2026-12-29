package manifests

import (
	"errors"
	"reflect"
)

func object(value any) Document { item, _ := value.(Document); return item }
func list(value any) []any      { items, _ := value.([]any); return items }
func text(value any) string     { s, _ := value.(string); return s }

func peer(namespace string, labels Document) Document {
	p := Document{"podSelector": Document{"matchLabels": labels}}
	if namespace != "" {
		p["namespaceSelector"] = Document{"matchLabels": Document{"kubernetes.io/metadata.name": namespace}}
	}
	return p
}

func tcp(port int) Document                       { return Document{"protocol": "TCP", "port": port} }
func outbound(to Document, ports ...any) Document { return Document{"to": []any{to}, "ports": ports} }
func inbound(from Document, ports ...any) Document {
	return Document{"from": []any{from}, "ports": ports}
}
func address(cidr string) Document { return Document{"ipBlock": Document{"cidr": cidr}} }

// NetworkPolicy checks the entire route set for each preview identity. The
// inventory independently requires both ends of every selected workload route.
func NetworkPolicy(resource Document, providerLocal bool) error {
	name := text(object(resource["metadata"])["name"])
	cluster := Document{"cnpg.io/cluster": "fleetiq-db"}
	database := outbound(peer("fleetiq-data", cluster), tcp(5432))
	dns := outbound(peer("kube-system", Document{"k8s-app": "kube-dns"}), Document{"protocol": "UDP", "port": 53}, tcp(53))
	labels := appLabels(name)
	ingress, egress := []any{}, []any{}
	switch name {
	case "fleetiq-default-deny", "fleetiq-db-default-deny":
		labels = nil
	case "fleetiq-edge":
		if !providerLocal {
			ingress = append(ingress, inbound(peer("gateway-system", appLabels("fleet-gateway")), tcp(8080)))
		}
		egress = []any{outbound(peer("", appLabels("fleetiq-backend")), tcp(8080)), dns}
	case "fleetiq-backend":
		port := 443
		if providerLocal {
			port = 19443
		}
		ingress = []any{inbound(peer("", appLabels("fleetiq-edge")), tcp(8080))}
		egress = []any{database, dns, outbound(address("203.0.113.10/32"), tcp(port))}
	case "fleetiq-db-instances":
		labels = cluster
		ingress = []any{
			inbound(peer("fleetiq-local", appLabels("fleetiq-backend")), tcp(5432)),
			inbound(peer("", cluster), tcp(5432), tcp(8000)),
			inbound(peer("cnpg-system", appLabels("cloudnative-pg")), tcp(8000)),
		}
		egress = []any{outbound(peer("", cluster), tcp(5432), tcp(8000)), dns, outbound(address("192.0.2.1/32"), tcp(443))}
	case "fleetiq-db-analytics":
		labels = cluster
		ingress = []any{Document{"from": []any{peer("fleetiq-local", appLabels("fleetiq-analytics-worker")), peer("fleetiq-local", appLabels("fleetiq-notification-worker"))}, "ports": []any{tcp(5432)}}}
	case "fleetiq-analytics-worker", "fleetiq-notification-worker":
		egress = []any{dns, database}
		if name == "fleetiq-notification-worker" {
			egress = append(egress, outbound(peer("", appLabels("fleetiq-alertmanager")), tcp(9093)))
		}
	case "fleetiq-alertmanager":
		ingress = []any{inbound(peer("", appLabels("fleetiq-notification-worker")), tcp(9093))}
		egress = []any{dns, outbound(address("192.0.2.10/32"), tcp(443))}
	default:
		return errors.New("unregistered preview network policy")
	}
	expected := Document{"podSelector": Document{}, "policyTypes": []any{"Ingress", "Egress"}}
	if labels != nil {
		expected["podSelector"] = Document{"matchLabels": labels}
		expected["ingress"] = ingress
		expected["egress"] = egress
	}
	if !reflect.DeepEqual(resource["spec"], expected) {
		return errors.New("unexpected preview network routes for " + name)
	}
	return nil
}
