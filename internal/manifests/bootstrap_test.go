package manifests_test

import (
	"context"
	"io/fs"
	"testing"

	data "github.com/stanimirivanov/fleetiq-deploy"
	"github.com/stanimirivanov/fleetiq-deploy/internal/manifests"
)

func bootstrapResources(t *testing.T) []manifests.Document {
	t.Helper()
	var docs []manifests.Document
	for _, name := range []string{"namespaces.yaml", "quotas.yaml"} {
		raw, err := fs.ReadFile(data.Reviewed(), "environments/local-installation/bootstrap/"+name)
		if err != nil {
			t.Fatal(err)
		}
		parsed, err := manifests.Documents(raw)
		if err != nil {
			t.Fatal(err)
		}
		docs = append(docs, parsed...)
	}
	return docs
}

func TestBootstrapPolicyProtectsOwnershipRetentionAndQuota(t *testing.T) {
	docs := bootstrapResources(t)
	if err := manifests.BootstrapPolicy(docs); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		mutate func([]manifests.Document) []manifests.Document
	}{
		{"missing namespace", func(d []manifests.Document) []manifests.Document { return d[1:] }},
		{"duplicate", func(d []manifests.Document) []manifests.Document { d[0] = d[1]; return d }},
		{"relaxed security", func(d []manifests.Document) []manifests.Document {
			d[0]["metadata"].(map[string]any)["labels"].(map[string]any)["pod-security.kubernetes.io/enforce"] = "baseline"
			return d
		}},
		{"prunable", func(d []manifests.Document) []manifests.Document {
			delete(d[0]["metadata"].(map[string]any), "annotations")
			return d
		}},
		{"over quota", func(d []manifests.Document) []manifests.Document {
			d[3]["spec"].(map[string]any)["hard"].(map[string]any)["pods"] = "100"
			return d
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := manifests.BootstrapPolicy(tc.mutate(bootstrapResources(t))); err == nil {
				t.Fatal("weakened bootstrap accepted")
			}
		})
	}
}

type bootstrapTools struct {
	t          *testing.T
	rendered   []byte
	operations []string
}

func (b *bootstrapTools) SchemaLocation() string {
	return "/private/schemas/{{.ResourceKind}}_{{.ResourceAPIVersion}}.json"
}
func (b *bootstrapTools) Run(_ context.Context, tool string, args []string, dir string) ([]byte, error) {
	b.operations = append(b.operations, tool)
	if tool == "kustomize" {
		return b.rendered, nil
	}
	if tool == "kubeconform" {
		return []byte(`{"summary":{"valid":6,"invalid":0,"errors":0,"skipped":0}}`), nil
	}
	b.t.Fatalf("unexpected bootstrap tool %s", tool)
	return nil, nil
}
func TestBootstrapReceiptRequiresRenderPolicyAndSchemas(t *testing.T) {
	names, _ := fs.ReadFile(data.Reviewed(), "environments/local-installation/bootstrap/namespaces.yaml")
	quotas, _ := fs.ReadFile(data.Reviewed(), "environments/local-installation/bootstrap/quotas.yaml")
	tools := &bootstrapTools{t: t, rendered: append(append(names, []byte("\n---\n")...), quotas...)}
	renderer := manifests.NewRenderer(tools, data.Reviewed(), "1.35.0")
	receipt, err := renderer.CheckBootstrap(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if receipt.Resources != 6 || receipt.Schemas != 6 || receipt.Execution != "not-performed" || receipt.Ownership != "not-observed" || receipt.Authorization != "not-granted" || len(tools.operations) != 2 {
		t.Fatalf("unexpected bootstrap receipt %+v", receipt)
	}
}
