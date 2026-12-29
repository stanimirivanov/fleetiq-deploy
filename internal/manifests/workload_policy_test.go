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
  selector: {matchLabels: {app.kubernetes.io/name: fleetiq-edge}}
  template:
    metadata: {labels: {app.kubernetes.io/name: fleetiq-edge, app.kubernetes.io/part-of: fleetiq}}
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
		{"role substitution", "name: edge", "name: backend"},
		{"wrong selector", "name: fleetiq-edge}}", "name: fleetiq-backend}}"},
		{"wrong pod labels", "name: fleetiq-edge, app", "name: fleetiq-backend, app"},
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
  selector: {matchLabels: {app.kubernetes.io/name: fleetiq-backend}}
  template:
    metadata: {labels: {app.kubernetes.io/name: fleetiq-backend, app.kubernetes.io/part-of: fleetiq}}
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

func TestDeploymentCannotAssumeAnotherRole(t *testing.T) {
	raw := strings.ReplaceAll(edgeWorkload, "fleetiq-edge", "fleetiq-backend")
	docs, err := manifests.Documents([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	if manifests.BaseWorkloadPolicy(docs[0], manifests.PreviewState{}, "") == nil {
		t.Fatal("edge container accepted as backend")
	}
}

func TestAnalyticsWorkerMatchesBackendAndPhase(t *testing.T) {
	backend, err := manifests.Documents([]byte(backendWorkload))
	if err != nil {
		t.Fatal(err)
	}
	const worker = `kind: Deployment
metadata: {name: fleetiq-analytics-worker}
spec:
  replicas: 1
  strategy: {type: RollingUpdate, rollingUpdate: {maxUnavailable: 0, maxSurge: 1}}
  selector: {matchLabels: {app.kubernetes.io/name: fleetiq-analytics-worker}}
  template:
    metadata: {labels: {app.kubernetes.io/name: fleetiq-analytics-worker, app.kubernetes.io/part-of: fleetiq}}
    spec:
      serviceAccountName: fleetiq-analytics-worker
      automountServiceAccountToken: false
      terminationGracePeriodSeconds: 60
      securityContext: {runAsNonRoot: true, runAsUser: 10001, runAsGroup: 10001, fsGroup: 10001, seccompProfile: {type: RuntimeDefault}}
      containers:
        - name: analytics-worker
          image: registry.invalid/fleetiq-backend@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef
          securityContext: {allowPrivilegeEscalation: false, readOnlyRootFilesystem: true, capabilities: {drop: [ALL]}}
          resources: {requests: {cpu: 50m, memory: 64Mi}, limits: {cpu: 250m, memory: 128Mi}}
          args: [analytics-worker]
          env:
            - {name: DATABASE_URL, valueFrom: {secretKeyRef: {name: db-login, key: url}}}
          volumeMounts:
            - {name: database-trust, mountPath: /etc/fleetiq/database, readOnly: true}
            - {name: tmp, mountPath: /tmp}
      volumes:
        - {name: database-trust, configMap: {name: db-ca, items: [{key: ca.crt, path: ca.crt}]}}
        - {name: tmp, emptyDir: {medium: Memory, sizeLimit: 64Mi}}
`
	for _, tc := range []struct {
		from, to           string
		maintenance, valid bool
	}{
		{"", "", false, true}, {"replicas: 1", "replicas: 0", true, true}, {"", "", true, false},
		{"db-login", "wrong", false, false}, {"db-ca", "wrong", false, false}, {"fleetiq-backend", "other", false, false},
		{"[analytics-worker]", "[serve]", false, false}, {"args:", "ports: []\n          args:", false, false},
	} {
		docs, err := manifests.Documents([]byte(strings.Replace(worker, tc.from, tc.to, 1)))
		if err != nil {
			t.Fatal(err)
		}
		state := manifests.PreviewState{Analytics: true, Maintenance: tc.maintenance}
		if err := manifests.AnalyticsWorkloadPolicy(docs[0], backend[0], state); (err == nil) != tc.valid {
			t.Errorf("%+v: %v", tc, err)
		}
	}
	notification := strings.ReplaceAll(worker, "analytics-worker", "notification-worker")
	notification = strings.Replace(notification, "          volumeMounts:", "            - {name: FLEETIQ_ALERTMANAGER_URL, value: http://fleetiq-alertmanager:9093/api/v2/alerts}\n          volumeMounts:", 1)
	for _, port := range []string{"9093", "8080"} {
		docs, err := manifests.Documents([]byte(strings.Replace(notification, "9093", port, 1)))
		if err != nil {
			t.Fatal(err)
		}
		if err := manifests.AnalyticsWorkloadPolicy(docs[0], backend[0], manifests.PreviewState{Analytics: true, Nonlocal: true}); (err == nil) != (port == "9093") {
			t.Errorf("notification port %s: %v", port, err)
		}
	}
}

func TestAlertmanagerPreview(t *testing.T) {
	backend, err := manifests.Documents([]byte(backendWorkload))
	if err != nil {
		t.Fatal(err)
	}
	const settings = `          args: [--config.file=/etc/alertmanager/alertmanager.yml, --storage.path=/alertmanager, '--cluster.listen-address=', --web.listen-address=0.0.0.0:9093]
          ports: [{name: router, containerPort: 9093, protocol: TCP}]
          startupProbe: {httpGet: {path: /-/ready, port: router}, periodSeconds: 5, timeoutSeconds: 3, failureThreshold: 24}
          readinessProbe: {httpGet: {path: /-/ready, port: router}, periodSeconds: 5, timeoutSeconds: 3}
          livenessProbe: {httpGet: {path: /-/healthy, port: router}, periodSeconds: 10, timeoutSeconds: 3}
          volumeMounts:
            - {name: configuration, mountPath: /etc/alertmanager, readOnly: true}
            - {name: router-data, mountPath: /alertmanager}
      volumes:
        - {name: configuration, secret: {secretName: fleet-alertmanager, defaultMode: 288}}
        - {name: router-data, emptyDir: {sizeLimit: 128Mi}}
`
	prefix, _, _ := strings.Cut(edgeWorkload, "          ports:")
	raw := strings.NewReplacer("edge", "alertmanager", "registry.invalid/fleetiq-edge@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef", "prom/alertmanager:v0.34.2@sha256:39d8bb3966c694a124428a3a88fbcffd40bd069129ecd47c059f8a3f17c55f3b").Replace(prefix)
	raw += "          resources: {requests: {cpu: 50m, memory: 64Mi}, limits: {cpu: 250m, memory: 128Mi}}\n" + settings
	for _, tc := range []struct{ from, to string }{
		{"", ""}, {"fleet-alertmanager", "other"}, {"39d8bb", "99d8bb"}, {"9093", "9999"}, {"healthy", "ready"}, {"sizeLimit: 128Mi", "sizeLimit: 1Gi"},
	} {
		docs, err := manifests.Documents([]byte(strings.Replace(raw, tc.from, tc.to, 1)))
		if err != nil {
			t.Fatal(err)
		}
		if err := manifests.AnalyticsWorkloadPolicy(docs[0], backend[0], manifests.PreviewState{Analytics: true}); (err == nil) != (tc.from == "") {
			t.Errorf("%+v: %v", tc, err)
		}
	}
}
