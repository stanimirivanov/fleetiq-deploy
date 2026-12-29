package manifests_test

import (
	"strings"
	"testing"

	"github.com/stanimirivanov/fleetiq-deploy/internal/manifests"
)

func TestNetworkPolicyRetainsExplicitBoundedPeersAndPorts(t *testing.T) {
	docs, err := manifests.Documents([]byte(backendNetwork))
	if err != nil {
		t.Fatal(err)
	}
	if err := manifests.NetworkPolicy(docs[0], false); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, old, new string }{
		{"all peer", "{cidr: 203.0.113.10/32}", "{cidr: 0.0.0.0/0}"},
		{"all port", "[{protocol: TCP, port: 443}]", "[]"},
		{"port range", "port: 443", "port: 443, endPort: 445"},
		{"expression peer", "matchLabels: {app.kubernetes.io/name: fleetiq-edge}", "matchExpressions: [{key: app, operator: Exists}]"},
		{"ingress CIDR", "podSelector: {matchLabels: {app.kubernetes.io/name: fleetiq-edge}}", "ipBlock: {cidr: 203.0.113.10/32}"},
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
	doc := `kind: NetworkPolicy
metadata: {name: fleetiq-edge}
spec:
  policyTypes: [Ingress, Egress]
  podSelector: {matchLabels: {app.kubernetes.io/name: fleetiq-edge}}
  ingress:
    - from:
        - namespaceSelector: {matchLabels: {kubernetes.io/metadata.name: gateway-system}}
          podSelector: {matchLabels: {app.kubernetes.io/name: fleet-gateway}}
      ports: [{protocol: TCP, port: 8080}]
  egress:
    - to: [{podSelector: {matchLabels: {app.kubernetes.io/name: fleetiq-backend}}}]
      ports: [{protocol: TCP, port: 8080}]
    - to:
        - namespaceSelector: {matchLabels: {kubernetes.io/metadata.name: kube-system}}
          podSelector: {matchLabels: {k8s-app: kube-dns}}
      ports: [{protocol: UDP, port: 53}, {protocol: TCP, port: 53}]
`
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

func TestPreviewNetworkRequiresMatchingRoutes(t *testing.T) {
	for _, tc := range []struct {
		from, to        string
		provider, valid bool
	}{
		{"", "", false, true}, {"443", "19443", true, true}, {"", "", true, false},
		{"name: fleetiq-backend}}", "name: fleetiq-edge}}", false, false},
		{"kube-dns", "other", false, false}, {"fleetiq-data", "other", false, false},
		{"203.0.113.10", "203.0.113.11", false, false}, {"5432", "5433", false, false},
	} {
		docs, err := manifests.Documents([]byte(strings.Replace(backendNetwork, tc.from, tc.to, 1)))
		if err != nil {
			t.Fatal(err)
		}
		if err := manifests.NetworkPolicy(docs[0], tc.provider); (err == nil) != tc.valid {
			t.Errorf("%+v: %v", tc, err)
		}
	}
}

const backendNetwork = `kind: NetworkPolicy
metadata: {name: fleetiq-backend, namespace: fleetiq-local}
spec:
  policyTypes: [Ingress, Egress]
  podSelector: {matchLabels: {app.kubernetes.io/name: fleetiq-backend}}
  ingress:
    - from: [{podSelector: {matchLabels: {app.kubernetes.io/name: fleetiq-edge}}}]
      ports: [{protocol: TCP, port: 8080}]
  egress:
    - to:
        - namespaceSelector: {matchLabels: {kubernetes.io/metadata.name: fleetiq-data}}
          podSelector: {matchLabels: {cnpg.io/cluster: fleetiq-db}}
      ports: [{protocol: TCP, port: 5432}]
    - to:
        - namespaceSelector: {matchLabels: {kubernetes.io/metadata.name: kube-system}}
          podSelector: {matchLabels: {k8s-app: kube-dns}}
      ports: [{protocol: UDP, port: 53}, {protocol: TCP, port: 53}]
    - to: [{ipBlock: {cidr: 203.0.113.10/32}}]
      ports: [{protocol: TCP, port: 443}]
`
