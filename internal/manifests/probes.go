package manifests

import (
	"context"
	"maps"
	"strconv"
	"strings"
)

const probePrefix = "network-probe-"
const rbac = "rbac.authorization.k8s.io"
const gatewayAPI = "gateway.networking.k8s.io"
const foreign = "fleetiq-network-probe-foreign"

func probeLabels(labels Document) Document {
	m := Document{"app.kubernetes.io/part-of": "fleetiq-network-probe"}
	maps.Copy(m, labels)
	return m
}

func probeResource(api, kind, namespace, name string) Document {
	d := resource(api, kind, namespace, name)
	object(d["metadata"])["labels"] = probeLabels(nil)
	return d
}

// These schema-only fixtures use a synthetic digest. They confer no authority
// to stage an image or to start a Pod.
func probePod(role, ns, account string, labels Document, ports ...int) Document {
	d := probeResource("v1", "Pod", ns, probePrefix+role)
	object(d["metadata"])["labels"] = probeLabels(labels)
	args := []any{role}
	var exposed []any
	for i, port := range ports {
		name := "probe"
		if i > 0 {
			name += "-" + strconv.Itoa(i)
		}
		exposed = append(exposed, Document{"name": name, "containerPort": port})
		args = append(args, strconv.Itoa(port))
	}
	c := Document{"name": "probe", "image": "registry.invalid/probe@sha256:" + strings.Repeat("0", 64), "imagePullPolicy": "Never",
		"command": []any{"/usr/local/bin/fleetiq-network-probe"}, "args": args, "securityContext": restrictedContainer,
		"resources": Document{"requests": Document{"cpu": "5m", "memory": "16Mi"}, "limits": Document{"cpu": "100m", "memory": "32Mi"}}}
	if len(ports) > 0 {
		c["ports"] = exposed
		c["readinessProbe"] = Document{"tcpSocket": Document{"port": "probe"}, "periodSeconds": 2, "timeoutSeconds": 1}
	}
	d["spec"] = Document{"automountServiceAccountToken": false, "serviceAccountName": account, "dnsPolicy": "ClusterFirst", "enableServiceLinks": false, "restartPolicy": "Never", "activeDeadlineSeconds": 600, "terminationGracePeriodSeconds": 1,
		"nodeSelector":    Document{consumer: "fleetiq", "k8s-infrastructure.io/role": "worker"},
		"securityContext": Document{"runAsNonRoot": true, "runAsUser": 65532, "runAsGroup": 65532, "seccompProfile": Document{"type": "RuntimeDefault"}},
		"containers":      []any{c}}
	return d
}

func probeAccount(ns, name string) Document {
	d := probeResource("v1", "ServiceAccount", ns, name)
	d["automountServiceAccountToken"] = false
	return d
}

func networkFixtures(phase string) []Document {
	ns := probeResource("v1", "Namespace", "", foreign)
	object(ns["metadata"])["labels"] = probeLabels(Document{"pod-security.kubernetes.io/enforce": "restricted", "pod-security.kubernetes.io/enforce-version": "v1.35"})
	attempt := Document{attemptLabel: simulatorAttempt}
	docs := []Document{ns, probeAccount(foreign, simulatorAccount),
		probePod("simulator", apps, simulatorAccount, attempt), probePod("other", apps, "default", attempt),
		probePod("foreign", foreign, simulatorAccount, attempt), probePod("foreign-listener", foreign, "default", nil, 8080)}
	if phase == "services" {
		for _, role := range []string{"edge", "notification-worker", "archive-worker"} {
			docs = append(docs, probePod(role, apps, "default", app(role)))
		}
	}
	if phase == "database" {
		for _, role := range []string{"replay-worker", "semantic-worker", "project-current", "analytics-worker"} {
			docs = append(docs, probePod(role, apps, "default", app(role)))
		}
		docs = append(docs, probePod("database-peer", dataNamespace, "default", Document{"cnpg.io/cluster": "fleetiq-db", "app.kubernetes.io/name": "fleetiq-network-probe-peer"}, 5432, 8000))
	}
	for _, route := range []struct {
		role, ns, name string
		port, target   int
	}{
		{"ingest-tcp", apps, "tcp-ingestion", 55027, 55027}, {"backend", apps, "fleetiq-backend", 8080, 8080},
		{"database", dataNamespace, "fleetiq-db-rw", 5432, 5432}, {"alertmanager", apps, "fleetiq-alertmanager", 9093, 9093},
		{"receiver", support, "fleetiq-receiver", 443, 8443}, {"object-store", support, "fleetiq-object-store", 443, 9000},
	} {
		if route.role != "ingest-tcp" && phase != "services" && !(phase == "database" && route.role == "database") {
			continue
		}
		labels := app(route.role)
		ports := []int{route.target}
		if route.role == "database" {
			labels = Document{"cnpg.io/cluster": "fleetiq-db"}
			if phase == "database" {
				labels["app.kubernetes.io/component"] = "network-probe-primary"
				ports = append(ports, 8000)
			}
		}
		docs = append(docs, probePod(route.role, route.ns, "default", labels, ports...))
		if route.role != "ingest-tcp" {
			svc := ipv4Service(route.ns, route.name, probeLabels(labels), "tcp", route.port, route.target)
			object(svc["metadata"])["labels"] = probeLabels(nil)
			docs = append(docs, svc)
		}
	}
	return docs
}

func clockFixtures(missing bool) []Document {
	const status = probePrefix + "neutral-status"
	pod := probePod("neutral-reader", apps, "default", nil)
	mode := "complete"
	if missing {
		mode = "missing"
	}
	object(list(object(pod["spec"])["containers"])[0])["args"] = []any{"neutral-reader", mode}
	role := probeResource(rbac+"/v1", "Role", apps, status)
	role["rules"] = []any{Document{"apiGroups": []any{""}, "resources": []any{"pods", "pods/log"}, "resourceNames": []any{probePrefix + "neutral-reader"}, "verbs": []any{"get"}}}
	binding := probeResource(rbac+"/v1", "RoleBinding", apps, status)
	binding["roleRef"] = Document{"apiGroup": rbac, "kind": "Role", "name": status}
	binding["subjects"] = []any{Document{"kind": "ServiceAccount", "name": status, "namespace": apps}}
	return []Document{pod, probeAccount(apps, status), role, binding}
}

func gatewayFixtures(candidate bool) []Document {
	const ns = "fleetiq-gateway"
	const gw = probePrefix + "neutral-https"
	const backend = probePrefix + "neutral-backend"
	const client = probePrefix + "neutral-client"
	const other = probePrefix + "neutral-peer"
	identity := func(name string) Document { return Document{"app.kubernetes.io/name": name, accountLabel: name} }
	policy := func(name, direction string, rules ...any) Document {
		d := probeResource("cilium.io/v2", "CiliumNetworkPolicy", apps, name)
		d["spec"] = Document{"endpointSelector": selector(identity(name)), direction: rules}
		return d
	}
	listener := Document{"toEntities": []any{"host"}, "toPorts": ciliumPorts("8443", "TCP")}
	direct := Document{"toEndpoints": []any{endpoint(apps, identity(backend))}, "toPorts": ciliumPorts("8080", "TCP")}
	if candidate {
		return []Document{policy(client, "egress", listener, direct)}
	}
	docs := []Document{probeResource("v1", "Namespace", "", ns)}
	for _, name := range []string{client, other, backend} {
		var ports []int
		if name == backend {
			ports = []int{8080}
		}
		docs = append(docs, probeAccount(apps, name), probePod(strings.TrimPrefix(name, probePrefix), apps, name, appLabels(name), ports...))
	}
	svc := ipv4Service(apps, backend, probeLabels(appLabels(backend)), "probe", 8080, 8080)
	object(svc["metadata"])["labels"] = probeLabels(nil)
	gateway := probeResource(gatewayAPI+"/v1", "Gateway", ns, gw)
	tls := Document{"mode": "Terminate", "certificateRefs": []any{Document{"group": "", "kind": "Secret", "name": "neutral-tls"}}}
	allowed := Document{"namespaces": Document{"from": "Selector", "selector": Document{"matchLabels": Document{"kubernetes.io/metadata.name": apps}}}}
	gateway["spec"] = Document{"gatewayClassName": "cilium", "listeners": []any{Document{"name": "https", "hostname": "fleet.local.test", "protocol": "HTTPS", "port": 8443, "tls": tls, "allowedRoutes": allowed}}}
	route := probeResource(gatewayAPI+"/v1", "HTTPRoute", apps, probePrefix+"neutral-route")
	parent := Document{"group": gatewayAPI, "kind": "Gateway", "namespace": ns, "name": gw, "sectionName": "https"}
	match := Document{"method": "GET", "path": Document{"type": "Exact", "value": "/.well-known/fleetiq-neutral-gateway"}}
	ref := Document{"group": "", "kind": "Service", "name": backend, "port": 8080, "weight": 1}
	route["spec"] = Document{"parentRefs": []any{parent}, "hostnames": []any{"fleet.local.test"}, "rules": []any{Document{"matches": []any{match}, "backendRefs": []any{ref}}}}
	return append(docs, svc, gateway, route, policy(client, "egress", listener), policy(other, "egress", listener, direct),
		policy(backend, "ingress", Document{"fromEntities": []any{"ingress"}, "toPorts": ciliumPorts("8080", "TCP")}, Document{"fromEndpoints": []any{endpoint(apps, identity(other))}, "toPorts": ciliumPorts("8080", "TCP")}))
}

func (f fixtures) probes(ctx context.Context, result *CandidateEvidence) error {
	sets := map[string][]Document{"gateway-neutral": gatewayFixtures(false), "gateway-neutral-candidate": gatewayFixtures(true), "clock-neutral": clockFixtures(false), "clock-neutral-missing-sample": clockFixtures(true)}
	for _, phase := range []string{"ingestion", "services", "database"} {
		sets[phase] = networkFixtures(phase)
	}
	result.FixtureSchemas = map[string]int{}
	for phase, docs := range sets {
		n, err := f.ValidateSchemas(ctx, docs)
		if err != nil {
			return err
		}
		result.FixtureSchemas[phase] = n
	}
	return nil
}
