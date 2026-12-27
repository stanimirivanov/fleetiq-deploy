package manifests_test

import (
	"strings"
	"testing"

	"github.com/stanimirivanov/fleetiq-deploy/internal/manifests"
)

const gatewayPreview = `apiVersion: gateway.networking.k8s.io/v1
kind: Gateway
metadata: {name: fleetiq, namespace: fleetiq-local}
spec:
  gatewayClassName: cilium
  listeners:
    - name: https
      hostname: fleet.local.test
      port: 8443
      protocol: HTTPS
      tls: {mode: Terminate, certificateRefs: [{name: tls, kind: Secret, group: ''}]}
      allowedRoutes: {namespaces: {from: Same}}
`

func TestGatewayPolicyRejectsExternalRoutesAndCertificateNamespaces(t *testing.T) {
	docs, err := manifests.Documents([]byte(gatewayPreview))
	if err != nil {
		t.Fatal(err)
	}
	if err := manifests.GatewayPolicy(docs[0], true); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, old, new string }{
		{"wrong port", "port: 8443", "port: 443"},
		{"remote namespace", "from: Same", "from: All"},
		{"cross namespace Secret", "name: tls, kind: Secret", "name: tls, namespace: another, kind: Secret"},
		{"unencrypted", "protocol: HTTPS", "protocol: HTTP"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			docs, err := manifests.Documents([]byte(strings.Replace(gatewayPreview, tc.old, tc.new, 1)))
			if err != nil {
				t.Fatal(err)
			}
			if err := manifests.GatewayPolicy(docs[0], true); err == nil {
				t.Fatal("weakened Gateway accepted")
			}
		})
	}
}
