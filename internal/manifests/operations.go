package manifests

import (
	"context"
	"encoding/json/v2"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"strings"
)

const dataNamespace = "fleetiq-data"
const endpointNamespace = "k8s:io.kubernetes.pod.namespace"
const accountLabel = "io.cilium.k8s.policy.serviceaccount"
const backendDigest = "640c563bb21697197242c69e345d43c6182f42733a406cec1fed0038c413bd31"

func ciliumPorts(port string, protocols ...string) []any {
	var ports []any
	for _, p := range protocols {
		ports = append(ports, Document{"port": port, "protocol": p})
	}
	return []any{Document{"ports": ports}}
}
func temporaryRoutes(phase, id string) []Document {
	ns, suffix := dataNamespace, ""
	labels := Document{accountLabel: strings.Replace(id, "launch", "run", 1), "k8s-infrastructure.io/demo-attempt": id}
	if phase == "migration" || phase == "rebuild-current-owner" {
		ns = "fleetiq-releases"
		component := "fleetiq-demo-database-maintenance"
		if phase == "rebuild-current-owner" {
			suffix = "-" + id
			component = "fleetiq-demo-rebuild-current-owner"
		}
		labels = Document{accountLabel: "release-executor", "app.kubernetes.io/component": component, "workflows.argoproj.io/workflow": id}
	}
	policy := func(side, namespace string, selector Document, direction string, rules []any) Document {
		return Document{"apiVersion": "cilium.io/v2", "kind": "CiliumNetworkPolicy", "metadata": Document{"name": "fleetiq-demo-" + phase + "-" + side + suffix, "namespace": namespace}, "spec": Document{"endpointSelector": Document{"matchLabels": selector}, direction: rules}}
	}
	db := Document{"cnpg.io/cluster": "fleetiq-db"}
	endpoint := func(space string, labels Document) []any {
		m := maps.Clone(labels)
		m[endpointNamespace] = space
		return []any{Document{"matchLabels": m}}
	}
	egress := []any{Document{"toEndpoints": endpoint("kube-system", Document{"k8s-app": "kube-dns"}), "toPorts": ciliumPorts("53", "UDP", "TCP")}, Document{"toEndpoints": endpoint(dataNamespace, db), "toPorts": ciliumPorts("5432", "TCP")}}
	if ns != dataNamespace {
		egress = append(egress, Document{"toEntities": []any{"kube-apiserver"}, "toPorts": ciliumPorts("6443", "TCP")})
	}
	ingress := []any{Document{"fromEndpoints": endpoint(ns, labels), "toPorts": ciliumPorts("5432", "TCP")}}
	return []Document{policy("client", ns, labels, "egress", egress), policy("postgres", dataNamespace, db, "ingress", ingress)}
}

func (f fixtures) operations(ctx context.Context, result *CandidateEvidence) error {
	backend := "backend=" + demo + "/backend.json"
	render := func(release, op string, flags ...string) ([]Document, error) {
		return f.render(ctx, operationsChart, release, dataNamespace, append([]string{"--set-string", "operation=" + op}, flags...)...)
	}
	docs, err := render("demo-bootstrap-01", "bootstrap", "--set-file", backend)
	if err != nil || len(docs) != 1 {
		return errors.New("invalid demo bootstrap")
	}
	var operation Document
	if json.Unmarshal([]byte(text(object(docs[0]["data"])["operation.json"])), &operation) != nil {
		return errors.New("invalid bootstrap carrier")
	}
	containers := list(object(operation["podSpec"])["containers"])
	if len(containers) != 1 || object(containers[0])["image"] != f.image || !reflect.DeepEqual(object(containers[0])["args"], []any{"bootstrap-platform-operator", "--check-schema"}) {
		return errors.New("unreviewed bootstrap command")
	}
	for _, route := range []struct{ phase, key, id string }{
		{"migration", "workflowName", "demo-migration-0123456789abcdef01234567"}, {"bootstrap", "attempt", "demo-launch-0123456789abcdef01234567"},
		{"rebuild-current-owner", "workflowName", "demo-owner-grant-01"}, {"rebuild-current-owner", "workflowName", "demo-owner-withdraw-01"},
	} {
		pair, err := render("fleetiq", route.phase+"-route", "--set-string", route.key+"="+route.id)
		if err != nil || !reflect.DeepEqual(pair, temporaryRoutes(route.phase, route.id)) {
			return errors.New("unexpected temporary route for " + route.phase)
		}
		docs = append(docs, pair...)
	}
	for _, bad := range [][]string{nil, {"--set-string", "workflowName=demo-owner-*"}, {"--set-string", "workflowName=demo-owner-grant-01", "--set-string", "attempt=" + simulatorAttempt}} {
		if _, err := render("fleetiq", "rebuild-current-owner-route", bad...); !errors.Is(err, errRejected) {
			return errors.New("invalid owner route not refused")
		}
	}
	const attempt = "demo-launch-abcdef0123456789abcdef01"
	routes, err := render("fleetiq", "rebuild-current-route", "--set-string", "attempt="+attempt)
	if err != nil {
		return err
	}
	docs = append(docs, routes...)
	target := Document{"registration": "qualification/fleetiq-recovery", "clusterName": "fleetiq-recovery", "kubeSystemUid": "5bea20f1-c9e2-459b-9980-dd3c0021bcce"}
	handoff, err := json.Marshal(Document{"profile": "kind-recovery-qualification", "outcome": "qualified", "target": target})
	if err != nil || os.WriteFile(filepath.Join(f.dir, "handoff.json"), handoff, 0600) != nil {
		return errors.New("cannot stage synthetic target")
	}
	for _, registered := range []bool{false, true} {
		const tenant = "qual-pilot/tenant-01"
		const name = "demo-rebuild-01"
		approved := Document{"name": name, "namespace": dataNamespace, "image": f.image, "tenant": tenant, "attempt": attempt}
		flags := []string{"--set-literal", "tenant=" + tenant, "--set-string", "backendDigest=sha256:" + backendDigest, "--set-file", backend}
		if registered {
			observer := Document{"kind": "User", "name": "deployment-observer@example.test"}
			raw, err := json.Marshal(observer)
			if err != nil {
				return err
			}
			approved["target"], approved["observer"], approved["launchWindowSeconds"] = target, observer, 120
			flags = append(flags, "--set-file", "registeredTargetHandoff=handoff.json", "--set-json", "observer="+string(raw), "--set", "launchWindowSeconds=120")
		}
		carrier, err := render(name, "rebuild-current", flags...)
		if err != nil {
			return err
		}
		if err = f.rebuildPolicy(ctx, approved, carrier, routes); err != nil {
			return err
		}
		if !registered {
			if err = f.rebuildPolicy(ctx, approved, carrier, nil); !errors.Is(err, errRejected) {
				return errors.New("missing route policy control failed")
			}
			if err = f.rebuildPolicy(ctx, approved, nil, routes); !errors.Is(err, errRejected) {
				return errors.New("missing carrier policy control failed")
			}
		}
		docs = append(docs, carrier...)
	}
	result.OperationSchemas, err = f.ValidateSchemas(ctx, docs)
	return err
}

func (f fixtures) rebuildPolicy(ctx context.Context, approved Document, carrier, routes []Document) error {
	const filename = "minimal-demo-rebuild.json"
	b, err := json.Marshal(Document{"approved": approved, "carrier": carrier, "routes": routes})
	if err != nil || os.WriteFile(filepath.Join(f.dir, filename), b, 0600) != nil {
		return errors.New("cannot stage rebuild policy input")
	}
	raw, err := f.tools.Run(ctx, "conftest", []string{"test", "--config-file", "harness/manifests/conftest.toml", "--policy", "harness/manifests/rebuild-current.rego", "--strict", "--show-builtin-errors", "--fail-on-warn", "--parser", "json", "--output", "json", filename}, f.dir)
	if err != nil {
		return err
	}
	var reports []struct {
		Filename   string `json:"filename"`
		Namespace  string `json:"namespace"`
		Successes  int    `json:"successes"`
		Failures   []any  `json:"failures"`
		Warnings   []any  `json:"warnings"`
		Exceptions []any  `json:"exceptions"`
	}
	if json.Unmarshal(raw, &reports) != nil || len(reports) != 1 {
		return errors.New("invalid rebuild policy report")
	}
	report := reports[0]
	if report.Filename != filename || report.Namespace != "fleetiq.minimal_demo.rebuild" || report.Successes != 2 || len(report.Failures)+len(report.Warnings)+len(report.Exceptions) != 0 {
		return errors.New("incomplete rebuild policy report")
	}
	return nil
}
