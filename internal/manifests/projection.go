package manifests

import (
	"context"
	"crypto/sha256"
	"encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"strings"

	manifestdata "github.com/stanimirivanov/fleetiq-deploy"
)

const projectionApps = "qual-projection-apps"
const readerAudience = "fleetiq-projection-reader"
const observerName = "fleetiq-rebuild-current-observer"

func find(docs []Document, kind, name string) Document {
	for _, d := range docs {
		if d["kind"] == kind && object(d["metadata"])["name"] == name {
			return d
		}
	}
	return nil
}
func (f fixtures) observer(ctx context.Context, namespace string, selection Document, recovery bool, flags ...string) ([]Document, error) {
	scope := Document{"tenant": "pilot:tenant", "asset": "asset-1", "property": "temperature", "version": 2}
	if recovery {
		scope = Document{"tenant": "tenant-recovery-normal", "asset": "asset", "property": "electrical.voltage", "version": 1}
	}
	args := []string{"-f", previewBase + "/runtime.yaml", "-f", providerPreview + "/runtime.yaml", "-f", demo + "/runtime.yaml", "--set", "maintenance=true,network.oidcCidrs={172.18.0.4/32}"}
	if namespace == projectionApps {
		scope["tokenReview"] = Document{"clusterUid": "5bea20f1-c9e2-459b-9980-dd3c0021bcce", "serviceAccountUid": "ac94f079-4ac8-4086-b4e7-cf747d124c85"}
	} else {
		args = append(args, "--set-string", "backend.image="+f.image)
	}
	b, err := json.Marshal(scope)
	if err != nil {
		return nil, err
	}
	args = append(args, "--set-json", "rebuildCurrentObserver="+string(b))
	if selection != nil {
		b, err = json.Marshal(selection)
		if err != nil {
			return nil, err
		}
		args = append(args, "--show-only", "templates/projection-reader.yaml", "--set-json", "projectionReader="+string(b))
	}
	return f.render(ctx, runtimeChart, "fleetiq", namespace, append(args, flags...)...)
}

func observerPolicy(docs []Document, ns string) error {
	gatewayNS := ns
	parent := Document{"group": "gateway.networking.k8s.io", "kind": "Gateway", "name": "fleetiq", "sectionName": "https"}
	if ns == projectionApps {
		gatewayNS = "qual-projection-gateway"
		parent["namespace"] = gatewayNS
	}
	route := find(docs, "HTTPRoute", "fleetiq")
	gateway := find(docs, "Gateway", "fleetiq")
	match := Document{"method": "GET", "path": Document{"type": "Exact", "value": "/api/v1/tenants/pilot:tenant/assets/asset-1/properties/temperature/versions/2/current"}}
	ref := Document{"group": "", "kind": "Service", "name": observerName, "port": 8080, "weight": 1}
	expected := Document{"parentRefs": []any{parent}, "hostnames": []any{"fleet.local.test"}, "rules": []any{Document{"matches": []any{match}, "backendRefs": []any{ref}}}}
	if object(gateway["metadata"])["namespace"] != gatewayNS || object(route["metadata"])["namespace"] != ns || !reflect.DeepEqual(route["spec"], expected) {
		return errors.New("unexpected observer route")
	}
	for _, role := range []string{"fleetiq-backend", "fleetiq-edge", observerName} {
		spec := object(find(docs, "Deployment", role)["spec"])
		want := 0
		if role == observerName {
			want = 1
		}
		pod := object(object(spec["template"])["spec"])
		if spec["replicas"] != want || pod["serviceAccountName"] != role || pod["automountServiceAccountToken"] != false {
			return errors.New("observer fence drift")
		}
		if role == observerName {
			c := named(list(pod["containers"]), "rebuild-current-observer")
			env := list(c["env"])
			if !reflect.DeepEqual(named(env, "DATABASE_URL"), dbEnv("rebuild-current-observer")) || !reflect.DeepEqual(c["args"], []any{"serve", "--check-schema"}) {
				return errors.New("observer runtime drift")
			}
			if ns == projectionApps && (named(env, "FLEETIQ_KUBERNETES_TOKEN_REVIEW_AUDIENCE")["value"] != readerAudience || named(env, "FLEETIQ_OIDC_ISSUER") != nil) {
				return errors.New("unreviewed token review context")
			}
		}
	}
	return nil
}

func (f fixtures) projection(ctx context.Context, result *CandidateEvidence) error {
	if err := verifyCarrier(); err != nil {
		return err
	}
	if err := stage(manifestdata.Projection(), f.dir, runtimeChart); err != nil {
		return err
	}
	counts := map[string]int{}
	result.ProjectionSchemas = counts
	for _, ns := range []string{apps, projectionApps} {
		docs, err := f.observer(ctx, ns, nil, false)
		if err != nil {
			return err
		}
		if ns == apps {
			if err := f.observerBaseline(ctx, docs); err != nil {
				return err
			}
		}
		if err = observerPolicy(docs, ns); err != nil {
			return err
		}
		if err := projectionInventory(ns, docs); err != nil {
			return err
		}
		counts[ns], err = f.ValidateSchemas(ctx, docs)
		if err != nil {
			return err
		}
	}
	account := Document{"phase": "account", "attempt": "attempt-01"}
	setup, err := f.observer(ctx, projectionApps, account, false)
	if err != nil || len(setup) != 2 {
		return errors.New("missing projection reader account")
	}
	account["qualification"] = "recovery"
	if _, err = f.observer(ctx, projectionApps, account, false); !errors.Is(err, errRejected) {
		return errors.New("unscoped recovery account not refused")
	}
	extended, err := f.observer(ctx, projectionApps, account, true)
	if err != nil || len(extended) != 5 {
		return errors.New("recovery reader setup changed")
	}
	for _, d := range setup {
		if !reflect.DeepEqual(find(extended, text(d["kind"]), text(object(d["metadata"])["name"])), d) {
			return errors.New("recovery changed reader account")
		}
	}
	readers := extended
	reviewer, err := f.render(ctx, operationsChart, "projection", projectionApps, "--set-string", "operation=projection-reviewer-grant")
	if err != nil {
		return err
	}
	name := projectionApps + "-projection-reviewer"
	rules := []any{Document{"apiGroups": []any{"authentication.k8s.io"}, "resources": []any{"tokenreviews"}, "verbs": []any{"create"}}}
	subjects := []any{Document{"kind": "ServiceAccount", "namespace": projectionApps, "name": observerName}}
	if len(reviewer) != 2 || !reflect.DeepEqual(find(reviewer, "ClusterRole", name)["rules"], rules) || !reflect.DeepEqual(find(reviewer, "ClusterRoleBinding", name)["subjects"], subjects) {
		return errors.New("unexpected reviewer grant")
	}
	controls := reviewer
	normal := Document{"phase": "pod", "attempt": "attempt-01", "audience": readerAudience, "gatewayAddress": "172.18.0.4", "observerServiceAddress": "10.96.40.2", "observerPodAddress": "10.244.1.12"}
	stalled := maps.Clone(normal)
	stalled["qualification"] = "stalled-get"
	copied := Document{"phase": "pod", "attempt": "attempt-04", "gatewayAddress": "172.18.0.4", "copiedLabelAttempt": "attempt-01"}
	for _, selection := range []Document{normal, stalled, copied} {
		pod, err := f.observer(ctx, projectionApps, selection, false)
		if err != nil || len(pod) != 1 {
			return errors.New("invalid reader Pod")
		}
		guard, err := f.guards(ctx, pod[0], selection)
		if err != nil {
			return err
		}
		controls = append(controls, guard...)
		readers = append(readers, pod[0])
	}
	for _, invalid := range []Document{normal, stalled, copied} {
		bad := maps.Clone(invalid)
		bad["qualification"] = "arbitrary"
		if _, err = f.observer(ctx, projectionApps, bad, false); !errors.Is(err, errRejected) {
			return errors.New("invalid projection selection not refused")
		}
	}
	if _, err = f.observer(ctx, projectionApps, stalled, false, "--set", "gateway.listenerPort=9443"); !errors.Is(err, errRejected) {
		return errors.New("alternate stalled listener not refused")
	}
	if err := f.recovery(ctx, normal, stalled, copied, &readers, &controls); err != nil {
		return err
	}
	if err := projectionInventory("reader", readers); err != nil {
		return err
	}
	if err := projectionInventory("authorization", controls); err != nil {
		return err
	}
	counts["reader"], err = f.ValidateSchemas(ctx, readers)
	if err != nil {
		return err
	}
	counts["authorization"], err = f.ValidateSchemas(ctx, controls)
	return err
}

func (f fixtures) guards(ctx context.Context, pod, selection Document) ([]Document, error) {
	name := "fleetiq-projection-reader-" + text(selection["attempt"])
	spec := object(pod["spec"])
	if pod["kind"] != "Pod" || object(pod["metadata"])["name"] != name || spec["serviceAccountName"] != name || spec["automountServiceAccountToken"] != false || spec["restartPolicy"] != "Never" || spec["activeDeadlineSeconds"] != 600 {
		return nil, errors.New("reader Pod custody changed")
	}
	volumes := list(spec["volumes"])
	if len(volumes) != 1 || object(object(volumes[0])["projected"])["defaultMode"] != 0440 {
		return nil, errors.New("reader projected mode drift")
	}
	raw, err := json.Marshal(pod)
	if err != nil || os.WriteFile(filepath.Join(f.dir, "approved.json"), raw, 0600) != nil {
		return nil, errors.New("cannot stage synthetic reader Pod")
	}
	inputs := Document{"attempt": selection["attempt"], "launcher": "projection-launcher", "witness": "system:serviceaccount:qual-projection-177-operations:fleetiq-projection-witness", "worker": "fleetiq-projection-177-worker", "audience": readerAudience}
	if selection["copiedLabelAttempt"] != nil {
		delete(inputs, "audience")
		inputs["copiedLabelAttempt"] = "attempt-01"
		inputs["launcher"] = "projection-copied-label-launcher"
	}
	var all []Document
	for _, phase := range []string{"admit", "retire"} {
		inputs["phase"] = phase
		b, err := json.Marshal(inputs)
		if err != nil {
			return nil, err
		}
		flags := []string{"--set-string", "operation=projection-reader-guard", "--set-json", "projectionReaderGuard=" + string(b)}
		if phase == "admit" {
			flags = append(flags, "--set-file", "projectionReaderPod=approved.json")
		}
		docs, err := f.render(ctx, operationsChart, "projection", projectionApps, flags...)
		if err != nil {
			return nil, err
		}
		if err = guardPolicy(docs, name, inputs, text(selection["qualification"])); err != nil {
			return nil, err
		}
		all = append(all, docs...)
	}
	return all, nil
}

func expressionHash(v any) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(text(v)))) }
func guardPolicy(docs []Document, pod string, inputs Document, qualification string) error {
	admitted := inputs["phase"] == "admit"
	copied := inputs["copiedLabelAttempt"] != nil
	name := projectionApps + "-" + pod
	policy := object(find(docs, "ValidatingAdmissionPolicy", name)["spec"])
	conditions, validations := list(policy["matchConditions"]), list(policy["validations"])
	if len(docs) != 6 || len(conditions) != 1 || len(validations) != 1 || policy["failurePolicy"] != "Fail" {
		return errors.New("missing reader admission controls")
	}
	if !admissionScope(policy, admitted) || object(conditions[0])["name"] != "named-reader-and-its-credential" {
		return errors.New("unreviewed reader admission scope")
	}
	condition := "4b2c5074a1875a7dc6078bf3414e3995c5c67d401300495602a76e62d1ed57ab"
	validation := "b218914a5ee3a717482fb18bfb3159bf70274f64988f7fc503166c4d91b79c48"
	if copied {
		condition = "9b225e1b97b85cf83554af76ce0801de9b2abffe7630ae7e1080a02b892d30f4"
		validation = "c9b9b77cff45eae19c53c246f3666610c8e67496bed32819083d29f3c2b0c777"
	}
	if qualification == "recovery" {
		validation = "b306f6bd2f5261a6c9c3cb5bc591d271b87737fe50da69ada99570170ff38616"
	}
	if qualification == "stalled-get" {
		validation = "e2269e1c486d25af4ae27cb45881d56e81984806a44af58b22319653b0056e63"
	}
	expression := object(validations[0])["expression"]
	if admitted {
		// The former YAML 1.2 reader treated 0440 as decimal 440. Verify the
		// actual projected mode first. Compare only a copy of the CEL string
		// against the old fingerprint, without rewriting the Pod or policy.
		const actual = `"defaultMode": dyn(288)`
		if strings.Count(text(expression), actual) != 1 {
			return errors.New("unreviewed projected mode in admission")
		}
		expression = strings.Replace(text(expression), actual, `"defaultMode": dyn(440)`, 1)
	}
	if expressionHash(object(conditions[0])["expression"]) != condition || admitted && expressionHash(expression) != validation || !admitted && expression != "false" {
		return errors.New("reader admission expression changed")
	}
	binding := Document{"policyName": name, "validationActions": []any{"Deny"}, "matchResources": Document{"namespaceSelector": Document{"matchLabels": Document{"kubernetes.io/metadata.name": projectionApps}}}}
	if !reflect.DeepEqual(find(docs, "ValidatingAdmissionPolicyBinding", name)["spec"], binding) {
		return errors.New("reader binding drift")
	}
	for _, suffix := range []string{"launcher", "witness"} {
		roleName := pod + "-" + suffix
		role := find(docs, "Role", roleName)
		grant := find(docs, "RoleBinding", roleName)
		group := "rbac.authorization.k8s.io"
		subjects := []any{Document{"kind": "User", "apiGroup": group, "name": inputs[suffix]}}
		rules := []any{Document{"apiGroups": []any{""}, "resources": []any{"pods"}, "verbs": []any{"create"}}}
		if suffix == "witness" {
			rule := func(resource string, verbs ...any) Document {
				return Document{"apiGroups": []any{""}, "resources": []any{resource}, "resourceNames": []any{pod}, "verbs": verbs}
			}
			rules = []any{rule("pods", "get")}
			if admitted {
				rules = append(rules, rule("pods/log", "get"))
				if !copied {
					rules = append(rules, rule("pods/exec", "create", "get"))
				}
			}
		} else if !admitted {
			subjects = []any{}
		}
		if object(role["metadata"])["namespace"] != projectionApps || object(grant["metadata"])["namespace"] != projectionApps || !reflect.DeepEqual(role["rules"], rules) || !reflect.DeepEqual(grant["subjects"], subjects) || !reflect.DeepEqual(grant["roleRef"], Document{"kind": "Role", "apiGroup": group, "name": roleName}) {
			return errors.New("reader grants changed")
		}
	}
	return nil
}

func admissionScope(policy Document, admitted bool) bool {
	rule := func(ops []any, resources ...any) Document {
		return Document{"apiGroups": []any{""}, "apiVersions": []any{"v1"}, "operations": ops, "resources": resources}
	}
	rules := []any{rule([]any{"CREATE", "UPDATE"}, "pods", "secrets"), rule([]any{"CREATE"}, "serviceaccounts/token"),
		rule([]any{"CONNECT", "CREATE", "UPDATE", "DELETE"}, "pods/exec", "pods/attach", "pods/portforward", "pods/proxy", "pods/ephemeralcontainers", "pods/resize")}
	if admitted {
		rules = append(rules, rule([]any{"UPDATE"}, "pods/status"))
	}
	vars := []any{Document{"name": "reviewObject", "expression": "dyn(object)"}, Document{"name": "priorObject", "expression": "dyn(oldObject)"}}
	return len(policy) == 5 && reflect.DeepEqual(policy["matchConstraints"], Document{"resourceRules": rules}) && reflect.DeepEqual(policy["variables"], vars)
}

// Bind the complete fixed fixtures in addition to the field checks. These
// cover sidecars, credential projections, egress, copied labels and grants,
// including fields that Kubernetes schemas otherwise leave optional.
func projectionInventory(group string, docs []Document) error {
	expected := map[string]string{
		apps:            "0ab33c35c0648a404141688f2ad349ee7343baa154e25d980c8b2865ffd3dc8c",
		projectionApps:  "6623ea6892480d24bd3e981544766f2c48eb3e5426c7b611830f46c3f6e4a0c6",
		"reader":        "c55c8c4e80b154d1889bdef049be103efdb031b0dff1b844c165b5903c5e87b2",
		"authorization": "c28a3bb2428485c98a7a85427104ffbd973fc4663737f191356009399af51df1",
	}
	raw, err := json.Marshal(docs, json.Deterministic(true))
	if err != nil || fmt.Sprintf("%x", sha256.Sum256(raw)) != expected[group] {
		return fmt.Errorf("unreviewed %s projection inventory", group)
	}
	return nil
}

func (f fixtures) observerBaseline(ctx context.Context, docs []Document) error {
	baseline, err := f.render(ctx, runtimeChart, "fleetiq", apps, "-f", previewBase+"/runtime.yaml", "-f", providerPreview+"/runtime.yaml", "-f", demo+"/runtime.yaml", "--set", "maintenance=true,network.oidcCidrs={172.18.0.4/32}", "--set-string", "backend.image="+f.image)
	if err != nil {
		return err
	}
	var unchanged []Document
	for _, d := range docs {
		switch object(d["metadata"])["name"] {
		case observerName, observerName + "-postgres":
			continue
		}
		if d["kind"] == "HTTPRoute" {
			d = find(baseline, "HTTPRoute", "fleetiq")
		}
		unchanged = append(unchanged, d)
	}
	if len(docs) != len(baseline)+5 || !reflect.DeepEqual(unchanged, baseline) {
		return errors.New("observer changed unrelated resources")
	}
	return nil
}
