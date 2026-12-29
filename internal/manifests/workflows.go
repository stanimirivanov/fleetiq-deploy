package manifests

import (
	"context"
	"crypto/sha256"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
)

const postgresImage = "ghcr.io/cloudnative-pg/postgresql:18.4-system-trixie@sha256:42708a75345b7a48fdd9257b071830783a97fd228529196b6313187a7198e185"

// These compositions can name remote resources. Admit only reviewed local
// graphs, before Kustomize reads or edits any of the staged declarations.
var compositions = map[string]string{
	"rebuild-current":                   "05fb38882bf968709c9693884e2575c56c3f5345f4411ef09d41374562acbb75",
	"rebuild-current-observer":          "34d7703ecc13ae6ac3a56df34fe0236d54df89bfc97571da32600a55c98a5625",
	"rebuild-current-owner/grant-v2":    "b6ee4bcb24334a667aa7a3b5f55d3641a3ea012193d51f4423c78622471b5d90",
	"rebuild-current-owner/grant":       "6e9493e71e553b87787a6ad16efba14d09638e5125e1062a802a915d4920c5fa",
	"rebuild-current-owner/withdraw-v2": "4c68f228d9fb1f646b32fcf3cf1fb7f56332d9887e8558ce4eeed4f1ab35466d",
	"rebuild-current-owner/withdraw":    "4cbf3c332e64372c488557c2da6e9c7c534880873fb6cdc5b9e2e8284651877d",
	"workload-database/base":            "abcdfe99465d6bc741ac778101e5c4d04e0245eb98897c588522691e0fb1938f",
	"workload-database/demo":            "c46b9a096d5a234006f62f01e619a7139b93cfb715e338996d3930696af5caad",
	"workload-database/example":         "875246fcbd5bbcd50d9c694f3e4344e4d6f1051df1e21ea3d9cbcb5a0b9a5a55",
}

func (f fixtures) workflows(ctx context.Context, result *CandidateEvidence) error {
	for path, digest := range compositions {
		raw, err := fs.ReadFile(f.data, "operations/"+path+"/kustomization.yaml")
		if err != nil || fmt.Sprintf("%x", sha256.Sum256(raw)) != digest {
			return errors.New("unreviewed workflow composition")
		}
	}
	inventory, err := fs.ReadFile(f.data, "operations/workload-database/example/inventory.json")
	if err != nil {
		return err
	}
	workloads, err := json.Marshal(commands)
	if err != nil {
		return err
	}
	for i, phase := range []string{"example", "demo", "grant", "withdraw", "grant-v2", "withdraw-v2"} {
		root := "workload-database"
		if i >= 2 {
			root = "rebuild-current-owner"
		}
		dir := filepath.Join(f.dir, "operations", root, phase)
		run := func(args ...string) ([]byte, error) { return f.tools.Run(ctx, "kustomize", args, dir) }
		if i != 0 {
			env := "reviewed-owner.env"
			suffix := fmt.Sprint(i - 1)
			extra := ""
			images := []string{"edit", "set", "image", "invalid.invalid/psql=" + postgresImage}
			if phase == "demo" {
				env = "reviewed-install.env"
				suffix = "c"
				extra = "PGUSER=fleetiq_migrator\nFLEETIQ_LEGACY_ROLE=fleetiq_runtime\n"
				images = append(images, "invalid.invalid/fleetiq-migrate="+f.image)
				if _, err := run("edit", "set", "namesuffix", "--", "-cccccccccccccccc"); err != nil {
					return err
				}
			}
			inputs := fmt.Sprintf("PGHOST=fleetiq-db-rw.fleetiq-data.svc\n%sFLEETIQ_DATABASE_OID=16401\nFLEETIQ_WORKLOADS=%s\nFLEETIQ_RELEASE_DIGEST=sha256:%s\n", extra, workloads, strings.Repeat(suffix, 64))
			if os.WriteFile(filepath.Join(dir, env), []byte(inputs), 0600) != nil || os.WriteFile(filepath.Join(dir, "inventory.json"), inventory, 0600) != nil {
				return errors.New("cannot stage synthetic workflow inputs")
			}
			if _, err := run("edit", "set", "namespace", "fleetiq-releases"); err != nil {
				return err
			}
			if _, err := run(images...); err != nil {
				return err
			}
		}
		raw, err := run("build", ".")
		if err != nil {
			return fmt.Errorf("%s composition: %w", phase, err)
		}
		docs, err := Documents(raw)
		if err != nil {
			return err
		}
		if err = f.workflowPolicy(docs, phase); err != nil {
			return fmt.Errorf("workflow %s: %w", phase, err)
		}
		count, err := f.ValidateSchemas(ctx, docs)
		if err != nil {
			return err
		}
		result.WorkflowSchemas += count
	}
	return nil
}

func (f fixtures) workflowPolicy(docs []Document, phase string) error {
	if len(docs) != 3 || docs[0]["kind"] != "ConfigMap" || docs[1]["kind"] != "ConfigMap" || docs[2]["kind"] != "WorkflowTemplate" || docs[0]["immutable"] != true || docs[1]["immutable"] != true {
		return errors.New("expected two immutable inputs and a workflow")
	}
	for _, d := range docs {
		if object(d["metadata"])["namespace"] != "fleetiq-releases" {
			return errors.New("workflow namespace drift")
		}
	}
	inputs := object(docs[0]["metadata"])["name"]
	sql := object(docs[1]["data"])
	spec := object(docs[2]["spec"])
	batch := object(named(list(spec["volumes"]), "operation")["configMap"])
	if batch["name"] != object(docs[1]["metadata"])["name"] || spec["serviceAccountName"] != "release-executor" || spec["onExit"] != nil {
		return errors.New("unexpected workflow execution authority")
	}
	for _, name := range []string{"context", "policy", "fence", "grant", "verification", "verify"} {
		b, err := fs.ReadFile(f.data, "operations/workload-database/base/sql/"+name+".sql")
		if err != nil || sql[name+".sql"] != string(b) {
			return errors.New("SQL content drift")
		}
	}
	templates := list(spec["templates"])
	if phase != "demo" && phase != "example" {
		action, _, _ := strings.Cut(phase, "-")
		if len(spec) != 8 || len(templates) != 1 || spec["entrypoint"] != "execute" || spec["synchronization"] != nil {
			return errors.New("owner workflow controls changed")
		}
		t := object(templates[0])
		c := object(t["container"])
		args := list(c["args"])
		if c["image"] != postgresImage || !reflect.DeepEqual(c["command"], []any{"psql"}) || len(args) != 5 || args[4] != "--file=/operation/rebuild-current/"+action+".sql" || !reflect.DeepEqual(t["synchronization"], Document{"mutexes": []any{Document{"name": "fleetiq-workload-database"}}}) {
			return errors.New("unreviewed owner batch")
		}
		expected := map[string]string{"context.sql": "workload-database/base/sql/context.sql", "policy.sql": "workload-database/base/sql/policy.sql"}
		for _, name := range []string{"acl", "apply-acl", "context", "revoke", action} {
			expected["rebuild-"+name+".sql"] = "rebuild-current/" + name + ".sql"
		}
		if action == "grant" {
			expected["verification.sql"] = "workload-database/base/sql/verification.sql"
		}
		if strings.HasSuffix(phase, "-v2") {
			for _, name := range []string{"acl", "revoke"} {
				expected["observer-"+name+".sql"] = "rebuild-current/" + name + ".sql"
				expected["rebuild-"+name+".sql"] = "rebuild-current/rebuild-" + name + "-v1.sql"
			}
		}
		for _, raw := range list(batch["items"]) {
			item := object(raw)
			key := text(item["key"])
			path, ok := expected[key]
			if !ok || item["path"] != path {
				return errors.New("unreviewed SQL projection")
			}
			source := path
			if strings.HasPrefix(key, "observer-") {
				source = "rebuild-current-observer/" + strings.TrimPrefix(key, "observer-")
			} else if strings.HasPrefix(key, "rebuild-") {
				source = "rebuild-current/" + strings.TrimPrefix(key, "rebuild-")
			}
			b, err := fs.ReadFile(f.data, "operations/"+source)
			if err != nil || sql[key] != string(b) {
				return errors.New("owner SQL differs from source")
			}
			delete(expected, key)
		}
		if len(expected) != 0 {
			return errors.New("missing SQL projection")
		}
		return nil
	}
	if len(templates) != 5 {
		return errors.New("upgrade step inventory drift")
	}
	steps := list(object(templates[0])["steps"])
	if len(steps) != 4 {
		return errors.New("invalid upgrade sequence")
	}
	for i, name := range []string{"fence", "migrate", "grant", "verify"} {
		group := list(steps[i])
		if len(group) != 1 || object(group[0])["template"] != name {
			return errors.New("wrong upgrade order")
		}
		t := named(templates, name)
		c := object(t["container"])
		if t["resource"] != nil || t["script"] != nil || t["retryStrategy"] != nil || !reflect.DeepEqual(c["envFrom"], []any{Document{"configMapRef": Document{"name": inputs}}}) {
			return errors.New("invalid upgrade inputs")
		}
		image := text(c["image"])
		if !digestImage.MatchString(image) {
			return errors.New("mutable workflow image")
		}
		if name == "migrate" {
			if !strings.HasPrefix(image, "ghcr.io/stanimirivanov/fleetiq-platform@sha256:") {
				return errors.New("unexpected migrator repository")
			}
			if !reflect.DeepEqual(c["command"], []any{"/usr/local/bin/fleetiq-server"}) || !reflect.DeepEqual(c["args"], []any{"migrate"}) || phase == "demo" && image != f.image {
				return errors.New("migration command drift")
			}
		} else {
			args := list(c["args"])
			if phase == "example" && !strings.HasPrefix(image, "ghcr.io/cloudnative-pg/postgresql@sha256:") {
				return errors.New("unexpected SQL repository")
			}
			ref := named(list(c["env"]), "FLEETIQ_MIGRATION_INVENTORY")["valueFrom"]
			if !reflect.DeepEqual(ref, Document{"configMapKeyRef": Document{"name": batch["name"], "key": "inventory.json"}}) {
				return errors.New("workflow inventory reference drift")
			}
			if !reflect.DeepEqual(c["command"], []any{"psql"}) || len(args) == 0 || args[len(args)-1] != "--file=/operation/"+name+".sql" || phase == "demo" && image != postgresImage {
				return errors.New("unreviewed SQL command")
			}
		}
	}
	return nil
}
