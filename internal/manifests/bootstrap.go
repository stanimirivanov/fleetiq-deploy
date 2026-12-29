package manifests

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
)

type BootstrapReceipt struct {
	Namespaces    []string `json:"namespaces"`
	Resources     int      `json:"resources"`
	Schemas       int      `json:"schemas"`
	Execution     string   `json:"execution"`
	Ownership     string   `json:"ownership"`
	Authorization string   `json:"authorization"`
}

var bootstrapBudgets = []struct {
	namespace, name string
	hard            Document
}{
	{"fleetiq-apps", "fleet-budget", Document{"requests.cpu": "1", "requests.memory": "1Gi", "limits.cpu": "4", "limits.memory": "2Gi", "pods": "6"}},
	{"fleetiq-data", "fleet-data-budget", Document{"requests.cpu": "1", "requests.memory": "1Gi", "limits.cpu": "2", "limits.memory": "2Gi", "requests.storage": "8Gi", "persistentvolumeclaims": "4", "pods": "4"}},
	{"fleetiq-releases", "fleet-release-budget", Document{"requests.cpu": "1", "requests.memory": "1Gi", "limits.cpu": "2", "limits.memory": "2Gi", "pods": "2", "count/jobs.batch": "2"}},
}

// BootstrapPolicy checks exact resource shape independently of the embedded
// declarations. A matching namespace remains declared ownership intent.
func BootstrapPolicy(resources []Document) error {
	if len(resources) != len(bootstrapBudgets)*2 {
		return errors.New("bootstrap requires exactly three namespace/quota pairs")
	}
	labels := Document{"app.kubernetes.io/part-of": "fleetiq", "k8s-infrastructure.io/consumer": "fleetiq"}
	psa := Document{"app.kubernetes.io/part-of": "fleetiq", "k8s-infrastructure.io/consumer": "fleetiq"}
	for _, mode := range []string{"enforce", "audit", "warn"} {
		psa["pod-security.kubernetes.io/"+mode] = "restricted"
		psa["pod-security.kubernetes.io/"+mode+"-version"] = "v1.35"
	}
	annotations := Document{"argocd.argoproj.io/sync-options": "Prune=false,Delete=false"}
	expected := make(map[string]Document)
	for _, budget := range bootstrapBudgets {
		expected["Namespace//"+budget.namespace] = Document{"apiVersion": "v1", "kind": "Namespace", "metadata": Document{"name": budget.namespace, "labels": psa, "annotations": annotations}}
		expected["ResourceQuota/"+budget.namespace+"/"+budget.name] = Document{"apiVersion": "v1", "kind": "ResourceQuota", "metadata": Document{"name": budget.name, "namespace": budget.namespace, "labels": labels, "annotations": annotations}, "spec": Document{"hard": budget.hard}}
	}
	for _, resource := range resources {
		metadata, _ := resource["metadata"].(Document)
		kind, _ := resource["kind"].(string)
		name, _ := metadata["name"].(string)
		namespace, _ := metadata["namespace"].(string)
		key := kind + "/" + namespace + "/" + name
		if match, found := expected[key]; !found || !reflect.DeepEqual(resource, match) {
			return errors.New("bootstrap differs from reviewed ownership, retention, security or quota policy")
		}
		delete(expected, key)
	}
	return nil
}

func (r *Renderer) CheckBootstrap(ctx context.Context) (receipt BootstrapReceipt, err error) {
	if err := checkComposition(r.data, bootstrapPath, localComposition); err != nil {
		return receipt, err
	}
	for _, name := range []string{"namespaces.yaml", "quotas.yaml", "kustomization.yaml"} {
		info, err := fs.Stat(r.data, bootstrapPath+"/"+name)
		if err != nil || !info.Mode().IsRegular() || info.Size() > 128*1024 {
			return receipt, errors.New("bootstrap input must be a bounded ordinary file")
		}
	}
	temporary, err := os.MkdirTemp("", "fleetiq-manifest-bootstrap-")
	if err != nil {
		return receipt, errors.New("cannot create private bootstrap directory")
	}
	defer func() {
		if os.RemoveAll(temporary) != nil {
			receipt = BootstrapReceipt{}
			err = errors.Join(err, errors.New("bootstrap cleanup failed"))
		}
	}()
	if err := stage(r.data, temporary, bootstrapPath); err != nil {
		return receipt, err
	}
	raw, err := r.tools.Run(ctx, "kustomize", []string{"build", filepath.Join(temporary, bootstrapPath)}, temporary)
	if err != nil {
		return receipt, err
	}
	docs, err := Documents(raw)
	if err != nil {
		return receipt, err
	}
	if err := BootstrapPolicy(docs); err != nil {
		return receipt, err
	}
	count, err := r.ValidateSchemas(ctx, docs)
	if err != nil {
		return receipt, err
	}
	return BootstrapReceipt{Namespaces: []string{"fleetiq-apps", "fleetiq-data", "fleetiq-releases"}, Resources: len(docs), Schemas: count, Execution: "not-performed", Ownership: "not-observed", Authorization: "not-granted"}, nil
}
