package manifests

import (
	"context"
	"errors"
	"reflect"
	"strings"
)

func (f fixtures) scoped(ctx context.Context, result *CandidateEvidence) error {
	for i, phase := range []databasePhase{
		{maintenance: true, migration: true}, {maintenance: true, bootstrap: true}, {maintenance: true}, {retire: true}, {retire: true, workloads: commands},
	} {
		if phase.workloads == nil {
			phase.workloads = commands[:3]
		}
		state := PreviewState{Maintenance: phase.maintenance, Analytics: i == 4}
		values := Document{"workloads": phase.workloads}
		for key, on := range map[string]bool{"maintenance": phase.maintenance, "migrationLogin": phase.migration, "bootstrapLogin": phase.bootstrap, "retireLegacy": phase.retire} {
			if on {
				values[key] = true
			}
		}
		docs, err := f.renderPreview(ctx, state, values)
		if err != nil {
			return err
		}
		n, err := f.ValidateSchemas(ctx, docs)
		if err != nil {
			return err
		}
		if err = phase.scopedPolicy(docs, state); err != nil {
			return err
		}
		result.ScopedSchemas = append(result.ScopedSchemas, n)
		if state.Analytics {
			for _, doc := range docs {
				var target Document
				var field string
				switch doc["kind"] {
				case "Cluster":
					target = object(doc["spec"])
					field = "imageName"
				case "DatabaseRole":
					target = object(doc["metadata"])
					field = "labels"
				default:
					continue
				}
				original, exists := target[field]
				target[field] = "unreviewed"
				refused := phase.scopedPolicy(docs, state) != nil
				if exists {
					target[field] = original
				} else {
					delete(target, field)
				}
				if !refused || phase.scopedPolicy(docs, state) != nil {
					return errors.New("scoped database policy control failed")
				}
			}
			for _, d := range docs {
				spec := object(d["spec"])
				if d["kind"] == "DatabaseRole" && spec["name"] == "fleetiq_replay_worker" {
					spec["createdb"] = true
					if phase.scopedPolicy(docs, state) == nil {
						return errors.New("database privilege control failed")
					}
				}
			}
		}
	}
	for _, values := range []Document{
		{"workloads": commands[:3]},
		{"workloads": commands[:3], "maintenance": true, "migrationLogin": true, "bootstrapLogin": true},
	} {
		_, err := f.renderPreview(ctx, PreviewState{Maintenance: values["maintenance"] == true, Analytics: values["maintenance"] == nil}, values)
		if !errors.Is(err, errRejected) {
			return errors.New("expected Helm refusal for invalid scoped workloads")
		}
	}
	return nil
}

func (p databasePhase) scopedPolicy(docs []Document, state PreviewState) error {
	var data, base []Document
	for _, d := range docs {
		switch d["kind"] {
		case "DatabaseRole":
			data = append(data, d)
			continue
		case "Cluster":
			data = append(data, d)
		case "Deployment":
			role := strings.TrimPrefix(text(object(d["metadata"])["name"]), "fleetiq-")
			if role == "backend" {
				role = "serve"
			}
			if role != "edge" && role != "alertmanager" {
				pod := object(object(object(d["spec"])["template"])["spec"])
				containers := list(pod["containers"])
				if len(containers) != 1 {
					return errors.New("unexpected scoped sidecar")
				}
				db := named(list(object(containers[0])["env"]), "DATABASE_URL")
				if !reflect.DeepEqual(db, dbEnv(role)) {
					return errors.New("wrong scoped database reference")
				}
			}
		}
		base = append(base, d)
	}
	if err := p.checkRoles(data, false); err != nil {
		return err
	}
	return previewPolicy(base, state, "", true)
}

func dbEnv(role string) Document {
	return Document{"name": "DATABASE_URL", "valueFrom": Document{"secretKeyRef": Document{"name": "fleetiq-db-" + role + "-url", "key": "url"}}}
}
