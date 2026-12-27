package manifests_test

import (
	"strings"
	"testing"

	"github.com/stanimirivanov/fleetiq-deploy/internal/manifests"
)

const edgeWorkload = `apiVersion: apps/v1
kind: Deployment
metadata: {name: fleetiq-edge, namespace: fleetiq-local}
spec:
  replicas: 1
  strategy: {type: RollingUpdate, rollingUpdate: {maxUnavailable: 0, maxSurge: 1}}
  template:
    spec:
      serviceAccountName: fleetiq-edge
      automountServiceAccountToken: false
      terminationGracePeriodSeconds: 60
      securityContext:
        runAsNonRoot: true
        runAsUser: 10001
        runAsGroup: 10001
        fsGroup: 10001
        seccompProfile: {type: RuntimeDefault}
      containers:
        - name: edge
          image: registry.invalid/fleetiq-edge@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef
          securityContext: {allowPrivilegeEscalation: false, readOnlyRootFilesystem: true, capabilities: {drop: [ALL]}}
          ports: [{name: http, containerPort: 8080, protocol: TCP}]
          resources: {requests: {cpu: 100m, memory: 64Mi}, limits: {cpu: 200m, memory: 128Mi}}
          env:
            - {name: FLEETIQ_PUBLIC_AUTHORITY, value: fleet.local.test}
            - {name: FLEETIQ_API_UPSTREAM, value: 'fleetiq-backend:8080'}
          startupProbe: {exec: {command: [wget, -q, --spider, 'http://127.0.0.1:8081/ready']}, periodSeconds: 5, timeoutSeconds: 3}
          readinessProbe: {exec: {command: [wget, -q, --spider, 'http://127.0.0.1:8081/ready']}, periodSeconds: 5, timeoutSeconds: 3}
          livenessProbe: {exec: {command: [wget, -q, --spider, 'http://127.0.0.1:8081/ready']}, periodSeconds: 10, timeoutSeconds: 3}
      volumes: [{name: tmp, emptyDir: {medium: Memory, sizeLimit: 64Mi}}]
`

func TestWorkloadPolicyRefusesSecurityAndEntryPointDrift(t *testing.T) {
	docs, err := manifests.Documents([]byte(edgeWorkload))
	if err != nil {
		t.Fatal(err)
	}
	if err := manifests.BaseWorkloadPolicy(docs[0], manifests.PreviewState{}, ""); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, old, new string }{
		{"privilege escalation", "allowPrivilegeEscalation: false", "allowPrivilegeEscalation: true"},
		{"host path", "emptyDir: {medium: Memory, sizeLimit: 64Mi}", "hostPath: {path: /etc}"},
		{"token mount", "automountServiceAccountToken: false", "automountServiceAccountToken: true"},
		{"mutable image", "registry.invalid/fleetiq-edge@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef", "registry.invalid/fleetiq-edge:latest"},
		{"lifecycle override", "name: edge\n          image:", "name: edge\n          command: [env]\n          image:"},
		{"duplicate runtime value", "FLEETIQ_API_UPSTREAM", "FLEETIQ_PUBLIC_AUTHORITY"},
		{"wrong probe", "8081/ready", "8081/live"},
		{"surge policy", "maxSurge: 1", "maxSurge: 4"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			docs, err := manifests.Documents([]byte(strings.Replace(edgeWorkload, tc.old, tc.new, 1)))
			if err != nil {
				t.Fatal(err)
			}
			if err := manifests.BaseWorkloadPolicy(docs[0], manifests.PreviewState{}, ""); err == nil {
				t.Fatal("weakened workload accepted")
			}
		})
	}
	if err := manifests.BaseWorkloadPolicy(docs[0], manifests.PreviewState{Maintenance: true}, ""); err == nil {
		t.Fatal("active writer accepted in maintenance")
	}
}

const backendWorkload = `apiVersion: apps/v1
kind: Deployment
metadata: {name: fleetiq-backend, namespace: fleetiq-local}
spec:
  replicas: 1
  strategy: {type: RollingUpdate, rollingUpdate: {maxUnavailable: 0, maxSurge: 1}}
  template:
    spec:
      serviceAccountName: fleetiq-backend
      automountServiceAccountToken: false
      terminationGracePeriodSeconds: 60
      securityContext:
        runAsNonRoot: true
        runAsUser: 10001
        runAsGroup: 10001
        fsGroup: 10001
        seccompProfile: {type: RuntimeDefault}
      containers:
        - name: backend
          image: registry.invalid/fleetiq-backend@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef
          args: [serve, --check-schema]
          securityContext: {allowPrivilegeEscalation: false, readOnlyRootFilesystem: true, capabilities: {drop: [ALL]}}
          ports: [{name: http, containerPort: 8080, protocol: TCP}]
          resources: {requests: {cpu: 100m, memory: 64Mi}, limits: {cpu: 200m, memory: 128Mi}}
          env:
            - {name: FLEETIQ_BIND_ADDRESS, value: '0.0.0.0:8080'}
            - {name: FLEETIQ_BROWSER_ORIGIN, value: 'https://fleet.local.test'}
            - {name: FLEETIQ_OIDC_ISSUER, value: 'https://identity.local.test/realms/fleet'}
            - {name: FLEETIQ_OIDC_CLIENT_ID, value: client}
            - {name: FLEETIQ_OIDC_IDENTITY_AUTHORITY, value: authority}
            - {name: DATABASE_URL, valueFrom: {secretKeyRef: {name: db-login, key: url}}}
            - {name: FLEETIQ_OIDC_CLIENT_SECRET, valueFrom: {secretKeyRef: {name: oidc-client, key: secret}}}
          startupProbe: {httpGet: {path: /health/ready, port: http}, periodSeconds: 5, timeoutSeconds: 3}
          readinessProbe: {httpGet: {path: /health/ready, port: http}, periodSeconds: 5, timeoutSeconds: 3}
          livenessProbe: {httpGet: {path: /health/live, port: http}, periodSeconds: 10, timeoutSeconds: 3}
          volumeMounts: [{name: database-trust, mountPath: /etc/fleetiq/database, readOnly: true}]
      volumes:
        - {name: tmp, emptyDir: {medium: Memory, sizeLimit: 64Mi}}
        - {name: database-trust, configMap: {name: db-ca, items: [{key: ca.crt, path: ca.crt}]}}
`

func TestBackendWorkloadRequiresCheckedSchemaAndSecretReferences(t *testing.T) {
	docs, err := manifests.Documents([]byte(backendWorkload))
	if err != nil {
		t.Fatal(err)
	}
	if err := manifests.BaseWorkloadPolicy(docs[0], manifests.PreviewState{}, ""); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, old, new string }{
		{"migration startup", "args: [serve, --check-schema]", "args: [migrate]"},
		{"optional DB Secret", "name: db-login, key: url", "name: db-login, key: url, optional: true"},
		{"plaintext issuer", "https://identity.local.test/realms/fleet", "http://identity.local.test/realms/fleet"},
		{"writable CA mount", "mountPath: /etc/fleetiq/database, readOnly: true", "mountPath: /etc/fleetiq/database, readOnly: false"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			docs, err := manifests.Documents([]byte(strings.Replace(backendWorkload, tc.old, tc.new, 1)))
			if err != nil {
				t.Fatal(err)
			}
			if err := manifests.BaseWorkloadPolicy(docs[0], manifests.PreviewState{}, ""); err == nil {
				t.Fatal("weakened backend workload accepted")
			}
		})
	}
}
