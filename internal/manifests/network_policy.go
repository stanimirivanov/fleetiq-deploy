package manifests

import (
	"errors"
	"net/netip"
	"reflect"
	"strings"
)

func object(value any) Document { item, _ := value.(Document); return item }
func list(value any) []any      { items, _ := value.([]any); return items }
func text(value any) string     { s, _ := value.(string); return s }

// NetworkPolicy checks the base runtime and data namespace policies. The
// analytics, projection and scoped-operation policies have their own additional
// exact route constraints and must be checked at their respective boundaries.
func NetworkPolicy(resource Document, providerLocal bool) error {
	meta := object(resource["metadata"])
	name := text(meta["name"])
	spec := object(resource["spec"])
	if !reflect.DeepEqual(spec["policyTypes"], []any{"Ingress", "Egress"}) {
		return errors.New("network policy must select both directions")
	}
	if strings.HasSuffix(name, "-default-deny") {
		if !reflect.DeepEqual(spec["podSelector"], Document{}) || spec["ingress"] != nil || spec["egress"] != nil {
			return errors.New("default deny must not allow traffic")
		}
		return nil
	}
	if len(object(object(spec["podSelector"])["matchLabels"])) == 0 {
		return errors.New("network policy requires a scoped Pod selector")
	}
	for _, direction := range []string{"ingress", "egress"} {
		rules := list(spec[direction])
		if providerLocal && name == "fleetiq-edge" && direction == "ingress" {
			if !reflect.DeepEqual(spec[direction], []any{}) {
				return errors.New("Cilium edge ingress must not retain a gateway Pod allow")
			}
			continue
		}
		if len(rules) == 0 {
			return errors.New("explicit network directions required")
		}
		for _, value := range rules {
			rule := object(value)
			ports := list(rule["ports"])
			if len(ports) == 0 {
				return errors.New("all-port allows refused")
			}
			for _, value := range ports {
				port := object(value)
				number, ok := port["port"].(int)
				if !ok || number < 1 || number > 65535 || port["endPort"] != nil || port["protocol"] != "TCP" && port["protocol"] != "UDP" {
					return errors.New("invalid or ranged network port")
				}
			}
			peerKey := "to"
			if direction == "ingress" {
				peerKey = "from"
			}
			peers := list(rule[peerKey])
			if len(peers) == 0 {
				return errors.New("all-peer allows refused")
			}
			for _, value := range peers {
				if err := networkPeer(object(value), direction); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func networkPeer(peer Document, direction string) error {
	if block := object(peer["ipBlock"]); block != nil {
		prefix, err := netip.ParsePrefix(text(block["cidr"]))
		if err != nil || !prefix.Addr().Is4() || prefix.Bits() < 16 || direction != "egress" || block["except"] != nil || peer["namespaceSelector"] != nil || peer["podSelector"] != nil {
			return errors.New("invalid or broad network CIDR")
		}
		return nil
	}
	pod := object(peer["podSelector"])
	if len(object(pod["matchLabels"])) == 0 || pod["matchExpressions"] != nil {
		return errors.New("Pod-scoped peer required")
	}
	if ns := object(peer["namespaceSelector"]); ns != nil {
		labels := object(ns["matchLabels"])
		if _, ok := labels["kubernetes.io/metadata.name"]; !ok || len(labels) != 1 {
			return errors.New("unregistered namespace peer selector")
		}
	}
	return nil
}
