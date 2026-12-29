package manifests

import (
	"context"
	"encoding/json/v2"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
)

const apps = "fleetiq-apps"
const support = "fleetiq-demo-support"
const consumer = "k8s-infrastructure.io/consumer"
const routine = "k8s-infrastructure.io/demo-routine"
const attemptLabel = "k8s-infrastructure.io/demo-attempt"
const simulatorAttempt = "demo-launch-0123456789abcdef01234567"
const simulatorAccount = "demo-run-0123456789abcdef01234567"

func resource(api, kind, namespace, name string) Document {
	m := Document{"name": name}
	if namespace != "" {
		m["namespace"] = namespace
	}
	return Document{"apiVersion": api, "kind": kind, "metadata": m}
}
func demoNamespace(name string) Document {
	d := resource("v1", "Namespace", "", name)
	m := object(d["metadata"])
	m["labels"] = Document{"app.kubernetes.io/part-of": "fleetiq", consumer: "fleetiq", "pod-security.kubernetes.io/enforce": "baseline", "pod-security.kubernetes.io/enforce-version": "v1.35"}
	m["annotations"] = Document{"argocd.argoproj.io/sync-options": "Prune=false,Delete=false"}
	return d
}
func selector(labels Document) Document {
	if labels == nil {
		return Document{}
	}
	s := Document{"matchLabels": labels}
	if name := text(labels["app.kubernetes.io/name"]); name != "" && name != "fleetiq-edge" || labels[attemptLabel] != nil {
		s["matchExpressions"] = []any{Document{"key": routine, "operator": "DoesNotExist"}}
	}
	return s
}
func demoPeer(namespace string, labels Document) Document {
	p := peer(namespace, labels)
	p["podSelector"] = selector(labels)
	return p
}
func endpoint(namespace string, labels Document) Document {
	m := maps.Clone(labels)
	m[endpointNamespace] = namespace
	return selector(m)
}
func app(role string) Document { return appLabels("fleetiq-" + role) }
func ipv4Service(namespace, name string, labels Document, portName string, port, target int) Document {
	d := resource("v1", "Service", namespace, name)
	d["spec"] = Document{"type": "ClusterIP", "ipFamilyPolicy": "SingleStack", "ipFamilies": []any{"IPv4"}, "selector": labels, "ports": []any{Document{"name": portName, "protocol": "TCP", "port": port, "targetPort": target}}}
	return d
}
func demoNetwork() []Document {
	var docs []Document
	add := func(namespace, name string, labels Document, in, out []any) {
		d := resource("networking.k8s.io/v1", "NetworkPolicy", namespace, "fleetiq-"+name)
		spec := Document{"podSelector": selector(labels), "policyTypes": []any{"Ingress", "Egress"}}
		if labels != nil {
			spec["ingress"] = in
			spec["egress"] = out
		}
		d["spec"] = spec
		docs = append(docs, d)
	}
	cilium := func(ns, name string, labels Document, direction string, rules ...any) {
		d := resource("cilium.io/v2", "CiliumNetworkPolicy", ns, "fleetiq-"+name)
		d["spec"] = Document{"endpointSelector": selector(labels), direction: rules}
		docs = append(docs, d)
	}
	for _, ns := range []string{apps, dataNamespace, support} {
		docs = append(docs, demoNamespace(ns))
		add(ns, "default-deny", nil, nil, nil)
	}
	service := ipv4Service(apps, "tcp-ingestion", app("ingest-tcp"), "ingest", 55027, 55027)
	object(service["metadata"])["labels"] = Document{routine: "true"}
	config := resource("v1", "ConfigMap", apps, "fleetiq-ingest-tcp-network")
	config["data"] = Document{"FLEETIQ_TCP_BIND_ADDRESS": "0.0.0.0:55027"}
	docs = append(docs, service, config)
	simulator := Document{attemptLabel: simulatorAttempt, accountLabel: simulatorAccount}
	dnsLabels := Document{"k8s-app": "kube-dns"}
	cilium(apps, "simulator", simulator, "egress",
		Document{"toEndpoints": []any{endpoint("kube-system", dnsLabels)}, "toPorts": ciliumPorts("53", "UDP", "TCP")},
		Document{"toEndpoints": []any{endpoint(apps, app("ingest-tcp"))}, "toPorts": ciliumPorts("55027", "TCP")})
	cilium(apps, "ingest-tcp-simulator", app("ingest-tcp"), "ingress", Document{"fromEndpoints": []any{endpoint(apps, simulator)}, "toPorts": ciliumPorts("55027", "TCP")})
	db := Document{"cnpg.io/cluster": "fleetiq-db"}
	dns := outbound(demoPeer("kube-system", dnsLabels), Document{"protocol": "UDP", "port": 53}, tcp(53))
	add(apps, "edge", app("edge"), []any{}, []any{dns, outbound(demoPeer("", app("backend")), tcp(8080))})
	var clients []any
	for _, role := range []string{"backend", "ingest-tcp", "replay-worker", "semantic-worker", "project-current", "analytics-worker", "notification-worker", "archive-worker"} {
		clients = append(clients, demoPeer(apps, app(role)))
		in := []any{}
		out := []any{dns, outbound(demoPeer(dataNamespace, db), tcp(5432))}
		if role == "backend" || role == "archive-worker" {
			out = append(out, outbound(demoPeer(support, app("object-store")), tcp(9000)))
		}
		if role == "backend" {
			in = append(in, inbound(demoPeer("", app("edge")), tcp(8080)))
			out = append(out, outbound(address("10.254.0.4/32"), tcp(18443)))
		}
		if role == "notification-worker" {
			out = append(out, outbound(demoPeer("", app("alertmanager")), tcp(9093)))
		}
		add(apps, role, app(role), in, out)
	}
	add(apps, "alertmanager", app("alertmanager"), []any{inbound(demoPeer("", app("notification-worker")), tcp(9093))}, []any{dns, outbound(demoPeer(support, app("receiver")), tcp(8443))})
	add(dataNamespace, "db", db, []any{Document{"from": clients, "ports": []any{tcp(5432)}}, inbound(demoPeer("", db), tcp(5432), tcp(8000)), inbound(demoPeer("cnpg-system", appLabels("cloudnative-pg")), tcp(8000))}, []any{dns, outbound(demoPeer("", db), tcp(5432), tcp(8000))})
	add(support, "receiver", app("receiver"), []any{inbound(demoPeer(apps, app("alertmanager")), tcp(8443))}, []any{})
	add(support, "object-store", app("object-store"), []any{Document{"from": []any{demoPeer(apps, app("backend")), demoPeer(apps, app("archive-worker"))}, "ports": []any{tcp(9000)}}}, []any{})
	for ns, role := range map[string]string{apps: "edge", support: "issuer"} {
		cilium(ns, role+"-gateway", app(role), "ingress", Document{"fromEntities": []any{"ingress"}, "toPorts": ciliumPorts("8080", "TCP")})
	}
	cilium(apps, "backend-gateway", app("backend"), "egress", Document{"toEntities": []any{"host"}, "toPorts": ciliumPorts("8443", "TCP")})
	cilium(dataNamespace, "db-apiserver", db, "egress", Document{"toEntities": []any{"kube-apiserver"}, "toPorts": ciliumPorts("6443", "TCP")})
	return docs
}

func (f fixtures) network(ctx context.Context, result *CandidateEvidence) error {
	desired := demoNetwork()
	var files []string
	for _, d := range desired {
		m := object(d["metadata"])
		name := strings.Join([]string{text(d["kind"]), text(m["namespace"]), text(m["name"])}, "-") + ".json"
		b, err := json.Marshal(d)
		if err != nil || os.WriteFile(filepath.Join(f.dir, name), b, 0600) != nil {
			return errors.New("cannot stage network resources")
		}
		files = append(files, name)
	}
	b, err := json.Marshal(Document{"apiVersion": "kustomize.config.k8s.io/v1beta1", "kind": "Kustomization", "resources": files})
	if err != nil || os.WriteFile(filepath.Join(f.dir, "kustomization.yaml"), b, 0600) != nil {
		return errors.New("cannot stage network composition")
	}
	raw, err := f.tools.Run(ctx, "kustomize", []string{"build", "."}, f.dir)
	if err != nil {
		return err
	}
	docs, err := Documents(raw)
	if err != nil || len(docs) != len(desired) {
		return errors.New("unexpected network inventory")
	}
	for _, d := range docs {
		idx := slices.IndexFunc(desired, func(w Document) bool { return reflect.DeepEqual(w, d) })
		if idx < 0 {
			return errors.New("network composition changed a resource")
		}
		desired = slices.Delete(desired, idx, idx+1)
	}
	result.NetworkSchemas, err = f.ValidateSchemas(ctx, docs)
	if err != nil {
		return err
	}
	workload := demoNamespace(apps)
	object(object(workload["metadata"])["labels"])["app.kubernetes.io/managed-by"] = "fleetiq"
	releases := resource("v1", "Namespace", "", "fleetiq-releases")
	object(releases["metadata"])["labels"] = Document{consumer: "fleetiq", "app.kubernetes.io/managed-by": "fleetiq"}
	result.ArgoSchemas, err = f.ValidateSchemas(ctx, []Document{workload, releases})
	return err
}
