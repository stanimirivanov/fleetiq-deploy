package manifests

import (
	"errors"
	"reflect"
	"regexp"

	manifestdata "github.com/stanimirivanov/fleetiq-deploy"
)

var digestImage = regexp.MustCompile(`^[a-z0-9.-]+(?::[0-9]+)?/[a-z0-9._/-]+(?::[a-zA-Z0-9][a-zA-Z0-9._-]*)?@sha256:[a-f0-9]{64}$`)

var rollingStrategy = Document{"type": "RollingUpdate", "rollingUpdate": Document{"maxUnavailable": 0, "maxSurge": 1}}
var restrictedPod = Document{"runAsNonRoot": true, "runAsUser": 10001, "runAsGroup": 10001, "fsGroup": 10001, "seccompProfile": Document{"type": "RuntimeDefault"}}
var restrictedContainer = Document{"allowPrivilegeEscalation": false, "readOnlyRootFilesystem": true, "capabilities": Document{"drop": []any{"ALL"}}}
var tmpVolume = Document{"name": "tmp", "emptyDir": Document{"medium": "Memory", "sizeLimit": "64Mi"}}

func named(items []any, name string) Document {
	for _, item := range items {
		if value := object(item); value["name"] == name {
			return value
		}
	}
	return nil
}

func falseOrAbsent(v any) bool { return v == nil || v == false }

// BaseWorkloadPolicy qualifies the ordinary backend and edge preview workloads.
// Scoped database and projection workloads have separate role and token
// contracts and are excluded from this particular preview-state policy.
func BaseWorkloadPolicy(resource Document, state PreviewState, qualifiedEdge string) error {
	return workloadPolicy(resource, state, qualifiedEdge, nil, false)
}

func workloadPolicy(resource Document, state PreviewState, qualifiedEdge string, backend Document, scoped bool) error {
	meta := object(resource["metadata"])
	spec := object(resource["spec"])
	replicas := 1
	if state.Nonlocal && backend == nil {
		replicas = 2
	}
	if state.Maintenance {
		replicas = 0
	}
	if spec["replicas"] != replicas || !reflect.DeepEqual(spec["strategy"], rollingStrategy) {
		return errors.New("unexpected preview replica or rollout state")
	}
	pod := object(object(spec["template"])["spec"])
	if pod["automountServiceAccountToken"] != false || pod["serviceAccountName"] != meta["name"] || pod["terminationGracePeriodSeconds"] != 60 || !reflect.DeepEqual(pod["securityContext"], restrictedPod) {
		return errors.New("unreviewed application Pod settings")
	}
	if !falseOrAbsent(pod["hostNetwork"]) || !falseOrAbsent(pod["hostPID"]) || !falseOrAbsent(pod["hostIPC"]) || pod["initContainers"] != nil || pod["ephemeralContainers"] != nil {
		return errors.New("unreviewed Pod execution boundary")
	}
	containers := list(pod["containers"])
	if len(containers) != 1 {
		return errors.New("unreviewed sidecar or writer")
	}
	container := object(containers[0])
	name := "fleetiq-" + text(container["name"])
	labels := object(object(spec["template"])["metadata"])["labels"]
	if meta["name"] != name || !reflect.DeepEqual(spec["selector"], Document{"matchLabels": appLabels(name)}) || !reflect.DeepEqual(labels, Document{"app.kubernetes.io/name": name, "app.kubernetes.io/part-of": "fleetiq"}) {
		return errors.New("deployment, selector and Pod role must agree")
	}
	if !digestImage.MatchString(text(container["image"])) || container["command"] != nil || container["envFrom"] != nil || container["lifecycle"] != nil || !reflect.DeepEqual(container["securityContext"], restrictedContainer) {
		return errors.New("unreviewed container image, entry point or security context")
	}
	if err := ResourcePolicy(object(container["resources"])); err != nil {
		return err
	}
	if backend != nil {
		return analyticsContainer(pod, container, backend, scoped)
	}
	if !reflect.DeepEqual(container["ports"], []any{Document{"name": "http", "containerPort": 8080, "protocol": "TCP"}}) {
		return errors.New("unreviewed application container ports")
	}
	volumes := list(pod["volumes"])
	for _, value := range volumes {
		volume := object(value)
		name := volume["name"]
		if name != "tmp" && name != "database-trust" && name != "oidc-trust" || volume["hostPath"] != nil || volume["secret"] != nil {
			return errors.New("unreviewed application volume")
		}
	}
	if !reflect.DeepEqual(named(volumes, "tmp"), tmpVolume) {
		return errors.New("unreviewed application temporary volume")
	}
	env := make(map[string]Document)
	for _, value := range list(container["env"]) {
		entry := object(value)
		name := text(entry["name"])
		if name == "" || env[name] != nil {
			return errors.New("duplicate or invalid runtime setting")
		}
		env[name] = entry
	}
	for _, kind := range []string{"startupProbe", "readinessProbe", "livenessProbe"} {
		probe := object(container[kind])
		frequency, ok := probe["periodSeconds"].(int)
		if probe["timeoutSeconds"] != 3 || !ok || frequency < 1 || frequency > 10 {
			return errors.New("unreviewed application probe budget")
		}
	}
	switch container["name"] {
	case "backend":
		return backendPolicy(container, env, volumes, state)
	case "edge":
		if state.Nonlocal && container["image"] != qualifiedEdge {
			return errors.New("unqualified nonlocal edge image")
		}
		if container["args"] != nil || len(volumes) != 1 || len(env) != 2 || env["FLEETIQ_PUBLIC_AUTHORITY"]["value"] != "fleet.local.test" || env["FLEETIQ_API_UPSTREAM"]["value"] != "fleetiq-backend:8080" {
			return errors.New("unreviewed edge runtime settings")
		}
		expected := Document{"command": []any{"wget", "-q", "--spider", "http://127.0.0.1:8081/ready"}}
		for _, kind := range []string{"startupProbe", "readinessProbe", "livenessProbe"} {
			if !reflect.DeepEqual(object(container[kind])["exec"], expected) {
				return errors.New("unreviewed edge probe")
			}
		}
		return nil
	default:
		return errors.New("unregistered preview application container")
	}
}

func secretReference(entry Document) bool {
	reference := object(object(entry["valueFrom"])["secretKeyRef"])
	return (entry["value"] == nil || entry["value"] == "") && text(reference["name"]) != "" && text(reference["key"]) != "" && falseOrAbsent(reference["optional"])
}

func trustMount(container Document, name, path string) bool {
	for _, value := range list(container["volumeMounts"]) {
		mount := object(value)
		if mount["name"] == name && mount["mountPath"] == path && mount["readOnly"] == true {
			return true
		}
	}
	return false
}

func backendPolicy(container Document, env map[string]Document, volumes []any, state PreviewState) error {
	if !reflect.DeepEqual(container["args"], []any{"serve", "--check-schema"}) || env["FLEETIQ_BIND_ADDRESS"]["value"] != "0.0.0.0:8080" {
		return errors.New("runtime must serve with checked schema")
	}
	browser := "https://fleet.local.test"
	issuer := "https://identity.local.test/realms/fleet"
	if state.ProviderLocal {
		browser = "https://fleet.local.test:18443"
		issuer = "https://identity.local.test:19443/realms/fleet"
	}
	if env["FLEETIQ_BROWSER_ORIGIN"]["value"] != browser || env["FLEETIQ_OIDC_ISSUER"]["value"] != issuer || text(env["FLEETIQ_OIDC_CLIENT_ID"]["value"]) == "" || text(env["FLEETIQ_OIDC_IDENTITY_AUTHORITY"]["value"]) == "" || !secretReference(env["DATABASE_URL"]) || !secretReference(env["FLEETIQ_OIDC_CLIENT_SECRET"]) {
		return errors.New("unreviewed backend identity or Secret reference")
	}
	trust := object(named(volumes, "database-trust")["configMap"])
	items := list(trust["items"])
	if text(trust["name"]) == "" || len(items) == 0 || object(items[0])["path"] != "ca.crt" || !trustMount(container, "database-trust", "/etc/fleetiq/database") {
		return errors.New("database CA reference required")
	}
	keys := 7
	if oidc := named(volumes, "oidc-trust"); oidc != nil {
		if text(object(oidc["configMap"])["name"]) == "" || env["FLEETIQ_OIDC_ADDITIONAL_CA_BUNDLE"]["value"] != "/etc/fleetiq/oidc/ca.crt" || !trustMount(container, "oidc-trust", "/etc/fleetiq/oidc") {
			return errors.New("unreviewed OIDC trust mount")
		}
		keys++
	}
	if len(env) != keys {
		return errors.New("unregistered backend settings")
	}
	for _, kind := range []string{"startupProbe", "readinessProbe", "livenessProbe"} {
		path := "/health/ready"
		if kind == "livenessProbe" {
			path = "/health/live"
		}
		if !reflect.DeepEqual(object(container[kind])["httpGet"], Document{"path": path, "port": "http"}) {
			return errors.New("unreviewed backend health probe")
		}
	}
	return nil
}

func appLabels(name string) Document {
	return Document{"app.kubernetes.io/name": name}
}

// AnalyticsWorkloadPolicy binds optional preview workers to the backend in
// the same render. Nonlocal previews still use one of each worker.
func AnalyticsWorkloadPolicy(resource, backend Document, state PreviewState) error {
	if !state.Analytics || object(backend["metadata"])["name"] != "fleetiq-backend" {
		return errors.New("analytics requires the selected backend")
	}
	return workloadPolicy(resource, state, "", backend, false)
}

func analyticsContainer(pod, container, backend Document, scoped bool) error {
	base := object(object(object(backend["spec"])["template"])["spec"])
	if !reflect.DeepEqual(pod["imagePullSecrets"], base["imagePullSecrets"]) {
		return errors.New("analytics pull references differ from backend")
	}
	role := text(container["name"])
	switch role {
	case "alertmanager":
		return alertmanagerPolicy(pod, container)
	case "analytics-worker", "notification-worker":
	default:
		return errors.New("unexpected analytics role")
	}
	server := named(list(base["containers"]), "backend")
	db := named(list(server["env"]), "DATABASE_URL")
	trust := named(list(base["volumes"]), "database-trust")
	if !secretReference(db) || trust == nil {
		return errors.New("missing backend database references")
	}
	if scoped {
		db = dbEnv(role)
	}
	env := []any{db}
	if role == "notification-worker" {
		env = append(env, Document{"name": "FLEETIQ_ALERTMANAGER_URL", "value": "http://fleetiq-alertmanager:9093/api/v2/alerts"})
	}
	mounts := []any{Document{"name": "database-trust", "mountPath": "/etc/fleetiq/database", "readOnly": true}, Document{"name": "tmp", "mountPath": "/tmp"}}
	if container["image"] != server["image"] || !reflect.DeepEqual(container["args"], []any{role}) || !reflect.DeepEqual(container["env"], env) || !reflect.DeepEqual(container["volumeMounts"], mounts) || !reflect.DeepEqual(pod["volumes"], []any{trust, tmpVolume}) {
		return errors.New("unexpected analytics worker runtime")
	}
	for _, field := range []string{"ports", "startupProbe", "readinessProbe", "livenessProbe"} {
		if container[field] != nil {
			return errors.New("worker cannot expose an HTTP endpoint")
		}
	}
	return nil
}

func alertmanagerPolicy(pod, container Document) error {
	return checkRouter(pod, container, Document{"name": "configuration", "secret": Document{"secretName": "fleet-alertmanager", "defaultMode": 288}})
}
func checkRouter(pod, container, configuration Document) error {
	args := []any{"--config.file=/etc/alertmanager/alertmanager.yml", "--storage.path=/alertmanager", "--cluster.listen-address=", "--web.listen-address=0.0.0.0:9093"}
	ports := []any{Document{"name": "router", "containerPort": 9093, "protocol": "TCP"}}
	volumes := []any{
		configuration,
		Document{"name": "router-data", "emptyDir": Document{"sizeLimit": "128Mi"}},
	}
	mounts := []any{
		Document{"name": "configuration", "mountPath": "/etc/alertmanager", "readOnly": true},
		Document{"name": "router-data", "mountPath": "/alertmanager"},
	}
	if container["image"] != manifestdata.AlertmanagerImage() || container["env"] != nil || !reflect.DeepEqual(container["args"], args) || !reflect.DeepEqual(container["ports"], ports) || !reflect.DeepEqual(pod["volumes"], volumes) || !reflect.DeepEqual(container["volumeMounts"], mounts) {
		return errors.New("unreviewed Alertmanager configuration")
	}
	for _, kind := range []string{"startupProbe", "readinessProbe", "livenessProbe"} {
		path, period := "/-/ready", 5
		if kind == "livenessProbe" {
			path, period = "/-/healthy", 10
		}
		probe := Document{"httpGet": Document{"path": path, "port": "router"}, "periodSeconds": period, "timeoutSeconds": 3}
		if kind == "startupProbe" {
			probe["failureThreshold"] = 24
		}
		if !reflect.DeepEqual(container[kind], probe) {
			return errors.New("unreviewed Alertmanager probe")
		}
	}
	return nil
}
