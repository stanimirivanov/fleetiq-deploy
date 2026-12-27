package manifests_test

import (
	"strings"
	"testing"

	"github.com/stanimirivanov/fleetiq-deploy/internal/manifests"
)

const backendNetwork = `apiVersion: networking.k8s.io/v1
kind: NetworkPolicy
metadata: {name: fleetiq-backend, namespace: fleetiq-local}
spec:
  policyTypes: [Ingress, Egress]
  podSelector: {matchLabels: {app.kubernetes.io/name: fleetiq-backend}}
  ingress:
    - from: [{podSelector: {matchLabels: {app.kubernetes.io/name: fleetiq-edge}}}]
      ports: [{protocol: TCP, port: 8080}]
  egress:
    - to: [{ipBlock: {cidr: 192.0.2.10/32}}]
      ports: [{protocol: TCP, port: 443}]
`

func TestNetworkPolicyRetainsExplicitBoundedPeersAndPorts(t *testing.T) {
	docs, err := manifests.Documents([]byte(backendNetwork))
	if err != nil {
		t.Fatal(err)
	}
	if err := manifests.NetworkPolicy(docs[0], false); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, old, new string }{
		{"all peer", "{cidr: 192.0.2.10/32}", "{cidr: 0.0.0.0/0}"},
		{"all port", "[{protocol: TCP, port: 443}]", "[]"},
		{"port range", "port: 443", "port: 443, endPort: 445"},
		{"expression peer", "matchLabels: {app.kubernetes.io/name: fleetiq-edge}", "matchExpressions: [{key: app, operator: Exists}]"},
		{"ingress CIDR", "podSelector: {matchLabels: {app.kubernetes.io/name: fleetiq-edge}}", "ipBlock: {cidr: 192.0.2.10/32}"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mutated := strings.Replace(backendNetwork, tc.old, tc.new, 1)
			docs, err := manifests.Documents([]byte(mutated))
			if err != nil {
				t.Fatal(err)
			}
			if err := manifests.NetworkPolicy(docs[0], false); err == nil {
				t.Fatal("weakened network policy accepted")
			}
		})
	}
}
func TestProviderEdgeMustUseCiliumIngressInsteadOfPodRule(t *testing.T) {
	doc := strings.Replace(backendNetwork, "fleetiq-backend", "fleetiq-edge", -1)
	resources, err := manifests.Documents([]byte(doc))
	if err != nil {
		t.Fatal(err)
	}
	if err := manifests.NetworkPolicy(resources[0], true); err == nil {
		t.Fatal("phantom ingress accepted")
	}
	resources[0]["spec"].(manifests.Document)["ingress"] = []any{}
	if err := manifests.NetworkPolicy(resources[0], true); err != nil {
		t.Fatal(err)
	}
}
