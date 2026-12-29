package manifests

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json/v2"
	"errors"
	"fmt"
	"github.com/stanimirivanov/fleetiq-deploy/internal/orderedjson"
	"go.yaml.in/yaml/v3"
	"io"
	"io/fs"
	"os"
	"reflect"
	"strings"
)

const demo = "environments/minimal-demo"
const operationsChart = "charts/fleetiq-minimal-demo-operations"
const runtimeChart = "charts/fleetiq-runtime"
const dataChart = "charts/fleetiq-data"

type fixtures struct {
	*Renderer
	dir   string
	image string
}

func (r *Renderer) checkSpecialists(ctx context.Context, result *CandidateEvidence) (err error) {
	b, err := fs.ReadFile(r.data, demo+"/backend.json")
	// This selection binds the producer revision, pool sizes and migration inventory.
	if err != nil || fmt.Sprintf("%x", sha256.Sum256(b)) != backendDigest {
		return errors.New("unreviewed backend selection")
	}
	var selection Document
	if err = json.Unmarshal(b, &selection); err != nil {
		return errors.New("invalid backend selection")
	}
	dir, err := os.MkdirTemp("", "fleetiq-specialists-")
	if err != nil {
		return errors.New("cannot stage specialist fixtures")
	}
	defer func() {
		if os.RemoveAll(dir) != nil {
			err = errors.Join(err, errors.New("specialist cleanup failed"))
		}
	}()
	if err = checkChartInputs(r.data, operationsChart); err != nil {
		return err
	}
	for _, path := range []string{demo, operationsChart, runtimeChart, dataChart, previewBase, providerPreview, "operations", "harness/manifests"} {
		if err = stage(r.data, dir, path); err != nil {
			return err
		}
	}
	f := fixtures{r, dir, text(object(selection["backend"])["reference"])}
	if err = f.probes(ctx, result); err != nil {
		return err
	}
	if err = f.network(ctx, result); err != nil {
		return err
	}
	if err = f.scoped(ctx, result); err != nil {
		return err
	}
	if err = f.dataPhases(ctx, result); err != nil {
		return err
	}
	if err = f.operations(ctx, result); err != nil {
		return err
	}
	if err = f.workflows(ctx, result); err != nil {
		return err
	}
	if err = f.projection(ctx, result); err != nil {
		return err
	}
	return f.workerPhases(ctx, result)
}

func (f fixtures) render(ctx context.Context, chart, release, namespace string, flags ...string) ([]Document, error) {
	return f.renderOrdered(ctx, nil, chart, release, namespace, flags...)
}
func (f fixtures) renderOrdered(ctx context.Context, fingerprint *string, chart, release, namespace string, flags ...string) ([]Document, error) {
	args := []string{"template", release, chart, "--namespace", namespace, "--kube-version", f.kubernetes}
	raw, err := f.tools.Run(ctx, "helm", append(args, flags...), f.dir)
	if err != nil {
		return nil, err
	}
	docs, err := Documents(raw)
	if err != nil || len(docs) == 0 {
		return nil, errors.New("empty or invalid fixture")
	}
	for _, d := range docs {
		if _, ok := object(object(d["metadata"])["annotations"])["helm.sh/hook"]; ok {
			return nil, errors.New("fixture hook refused")
		}
	}
	if fingerprint != nil {
		*fingerprint, err = phaseFingerprint(raw, len(docs))
		if err != nil {
			return nil, err
		}
	}
	return docs, nil
}

var commands = []string{"serve --check-schema", "ingest-tcp", "replay-worker", "semantic-worker", "project-current", "analytics-worker", "notification-worker", "archive-worker"}
var retention = Document{"helm.sh/resource-policy": "keep", "argocd.argoproj.io/sync-options": "Prune=false,Delete=false"}

type databasePhase struct {
	name                                      string
	workloads                                 []string
	maintenance, migration, bootstrap, retire bool
	rebuild, observer                         bool
}

func (f fixtures) dataPhases(ctx context.Context, result *CandidateEvidence) error {
	result.DemoData = map[string]int{}
	result.Fingerprints = map[string]string{}
	for _, phase := range []databasePhase{
		{name: "migration", migration: true}, {name: "bootstrap", bootstrap: true}, {name: "runtime", workloads: commands},
		{name: "rebuild-current-owner", migration: true, rebuild: true}, {name: "rebuild-current", rebuild: true},
		{name: "rebuild-current-observer-owner", migration: true, rebuild: true, observer: true}, {name: "rebuild-current-observer", rebuild: true, observer: true},
	} {
		phase.maintenance = phase.name != "runtime"
		phase.retire = true
		if err := phase.checkValues(f.data); err != nil {
			return err
		}
		var digest string
		docs, err := f.renderOrdered(ctx, &digest, dataChart, "fleetiq", "fleetiq-data", "-f", demo+"/data.yaml", "-f", demo+"/"+phase.name+".yaml")
		if err != nil {
			return fmt.Errorf("demo %s: %w", phase.name, err)
		}
		if err = phase.checkRoles(docs, true); err != nil {
			return fmt.Errorf("demo %s: %w", phase.name, err)
		}
		count, err := f.ValidateSchemas(ctx, docs)
		if err != nil {
			return err
		}
		result.DemoData[phase.name] = count
		result.Fingerprints[phase.name] = digest
	}
	return nil
}

func (p databasePhase) checkValues(data fs.FS) error {
	workloads := make([]any, len(p.workloads))
	for i, cmd := range p.workloads {
		workloads[i] = cmd
	}
	want := Document{"workloads": workloads}
	if p.maintenance {
		want["maintenance"] = true
	}
	if p.migration {
		want["migrationLogin"] = true
	}
	if p.bootstrap {
		want["bootstrapLogin"] = true
	}
	if p.rebuild {
		want["rebuildCurrentLogin"] = !p.migration
	}
	if p.observer {
		want["rebuildCurrentObserverLogin"] = !p.migration
	}
	raw, err := fs.ReadFile(data, demo+"/"+p.name+".yaml")
	if err != nil {
		return errors.New("missing phase values")
	}
	docs, err := Documents(raw)
	if err != nil || !reflect.DeepEqual(docs, []Document{{"workloadDatabase": want}}) {
		return errors.New("unexpected phase values")
	}
	return nil
}

func password(role Document, enabled bool, secret string) {
	role["login"] = enabled
	if enabled {
		role["passwordSecret"] = Document{"name": secret}
	} else {
		role["disablePassword"] = true
	}
}

func (p databasePhase) checkRoles(docs []Document, isDemo bool) error {
	selected := map[string]bool{"bootstrap-platform-operator": p.bootstrap}
	for _, cmd := range commands {
		selected[strings.Fields(cmd)[0]] = false
	}
	for _, cmd := range p.workloads {
		selected[strings.Fields(cmd)[0]] = true
	}
	if p.rebuild {
		selected["rebuild-current"] = !p.migration
	}
	if p.observer {
		selected["rebuild-current-observer"] = !p.migration
	}
	var cluster Document
	for _, doc := range docs {
		m := object(doc["metadata"])
		if doc["apiVersion"] != "postgresql.cnpg.io/v1" || m["namespace"] != "fleetiq-data" || !reflect.DeepEqual(m["annotations"], retention) {
			return errors.New("unretained data object")
		}
		if doc["kind"] == "Cluster" && cluster == nil && m["name"] == "fleetiq-db" {
			cluster = object(doc["spec"])
			continue
		}
		name := text(object(doc["spec"])["name"])
		suffix := strings.ReplaceAll(strings.TrimPrefix(name, "fleetiq_"), "_", "-")
		enabled, ok := selected[suffix]
		if !ok || name != "fleetiq_"+strings.ReplaceAll(suffix, "-", "_") || doc["kind"] != "DatabaseRole" || m["name"] != "fleetiq-db-fleetiq-"+suffix {
			return errors.New("unexpected database role")
		}
		want := Document{"name": name, "cluster": Document{"name": "fleetiq-db"}, "inherit": false, "databaseRoleReclaimPolicy": "retain"}
		password(want, enabled, "fleetiq-db-"+suffix)
		if suffix == "rebuild-current" {
			want["connectionLimit"] = 2
		}
		if suffix == "rebuild-current-observer" {
			want["connectionLimit"] = 10
		}
		if len(doc) != 4 || len(m) != 3 || !reflect.DeepEqual(doc["spec"], want) {
			return errors.New("database role privilege or login drift")
		}
		delete(selected, suffix)
	}
	if len(selected) != 0 || cluster == nil {
		return errors.New("missing data inventory")
	}
	owner, legacy := "fleet-migration-owner", "fleet-database-runtime"
	if isDemo {
		owner, legacy = "fleetiq-db-migrator", "fleetiq-db-legacy-unused"
	}
	roles := []any{}
	for _, name := range []string{"fleetiq_migrator", "fleetiq_runtime"} {
		role := Document{"name": name, "ensure": "present", "superuser": false, "createdb": false, "createrole": false, "replication": false, "bypassrls": false, "inherit": false, "inRoles": []any{}}
		if name == "fleetiq_migrator" {
			password(role, p.migration, owner)
		} else {
			password(role, !p.retire, legacy)
		}
		roles = append(roles, role)
	}
	initdb := Document{"database": "fleetiq", "owner": "fleetiq_migrator", "secret": Document{"name": owner}}
	if !reflect.DeepEqual(cluster["managed"], Document{"roles": roles}) || !reflect.DeepEqual(cluster["bootstrap"], Document{"initdb": initdb}) {
		return errors.New("owner or legacy login drift")
	}
	params := Document{"password_encryption": "scram-sha-256"}
	hba := []any{}
	if isDemo {
		params["max_connections"] = "64"
		if !reflect.DeepEqual(cluster["storage"], Document{"storageClass": "local-retained", "size": "4Gi"}) || cluster["imageName"] != postgresImage {
			return errors.New("unexpected demo storage or image")
		}
	}
	if p.maintenance {
		allow := func(name string) { hba = append(hba, "hostssl fleetiq fleetiq_"+name+" all scram-sha-256") }
		switch {
		case p.migration:
			allow("migrator")
		case p.bootstrap:
			allow("bootstrap_platform_operator")
		case p.rebuild:
			allow("rebuild_current")
			if p.observer {
				allow("rebuild_current_observer")
			}
		}
		hba = append(hba, "host all all all reject")
	} else {
		if isDemo {
			hba = append(hba, "hostnossl all all all reject")
		}
		hba = append(hba, "hostssl all all all scram-sha-256")
	}
	if !reflect.DeepEqual(cluster["postgresql"], Document{"parameters": params, "pg_hba": hba}) {
		return errors.New("unexpected database access rules")
	}
	return clusterPolicy(cluster, PreviewState{ProviderLocal: isDemo})
}

func (f fixtures) workerPhases(ctx context.Context, result *CandidateEvidence) error {
	result.Workers = map[string]int{}
	var baseline []Document
	for _, phase := range []struct {
		key, operation  string
		normal, archive int
	}{
		{"runtimeSchemas", "workers", 1, 0}, {"maintenanceSchemas", "workers-maintenance", 0, 0}, {"archivePublicationSchemas", "workers-archive-publication", 1, 1}, {"archiveMaintenanceSchemas", "workers-archive-maintenance", 1, 0},
	} {
		docs, err := f.render(ctx, operationsChart, "fleetiq", "fleetiq-apps", "--set", "operation="+phase.operation, "--set-file", "backend="+demo+"/backend.json")
		if err != nil {
			return fmt.Errorf("demo workers: %w", err)
		}
		count, err := f.ValidateSchemas(ctx, docs)
		if err != nil {
			return err
		}
		result.Workers[phase.key] = count
		for _, d := range docs {
			if d["kind"] != "Deployment" {
				continue
			}
			spec := object(d["spec"])
			want := phase.normal
			if object(d["metadata"])["name"] == "fleetiq-archive-worker" {
				want = phase.archive
			}
			if spec["replicas"] != want {
				return errors.New("worker phase drift")
			}
			delete(spec, "replicas")
		}
		if baseline == nil {
			if err := f.workerPolicy(docs); err != nil {
				return err
			}
			baseline = docs
		} else if !reflect.DeepEqual(baseline, docs) {
			return errors.New("worker phase changed more than replica counts")
		}
	}
	return nil
}

// The original phase identity is SHA256(JSON.stringify(rendered)). Go maps
// discard insertion order, so encode the same validated document stream in
// source order for this one wire-level identity.
func phaseFingerprint(raw []byte, count int) (string, error) {
	decoder := yaml.NewDecoder(bytes.NewReader(raw))
	seq := yaml.Node{Kind: yaml.SequenceNode}
	for {
		var n yaml.Node
		err := decoder.Decode(&n)
		if err == io.EOF {
			break
		}
		if err != nil || len(n.Content) != 1 || n.Content[0].Kind != yaml.MappingNode {
			return "", errors.New("invalid data phase YAML")
		}
		seq.Content = append(seq.Content, n.Content[0])
	}
	if len(seq.Content) != count {
		return "", errors.New("data phase fingerprint inventory changed")
	}
	var b bytes.Buffer
	if err := orderedjson.Write(&b, &seq); err != nil {
		return "", err
	}
	return fmt.Sprintf("sha256:%x", sha256.Sum256(b.Bytes())), nil
}
