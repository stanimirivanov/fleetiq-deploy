package manifests

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Document is a parsed Kubernetes object. Qualification works on structured
// resources and never hands renderer diagnostics to the operator.
type Document = map[string]any

func Documents(raw []byte) ([]Document, error) {
	decoder := yaml.NewDecoder(bytes.NewReader(raw))
	var docs []Document
	for {
		var doc Document
		err := decoder.Decode(&doc)
		if errors.Is(err, io.EOF) {
			return docs, nil
		}
		if err != nil {
			return nil, errors.New("invalid or duplicate YAML fields")
		}
		if doc != nil {
			docs = append(docs, doc)
		}
	}
}

type PreviewState struct {
	Maintenance   bool `json:"maintenance"`
	Nonlocal      bool `json:"nonlocal"`
	ProviderLocal bool `json:"providerLocal,omitempty"`
	Analytics     bool `json:"analytics,omitempty"`
}

func PreviewStates() []PreviewState {
	return []PreviewState{
		{}, {Maintenance: true}, {Nonlocal: true}, {Maintenance: true, Nonlocal: true},
		{ProviderLocal: true}, {ProviderLocal: true, Maintenance: true},
		{Analytics: true}, {Analytics: true, Maintenance: true}, {Analytics: true, Nonlocal: true},
	}
}

type RenderTools interface {
	Run(context.Context, string, []string, string) ([]byte, error)
	SchemaLocation() string
}

type Renderer struct {
	tools      RenderTools
	data       fs.FS
	kubernetes string
}

func NewRenderer(tools RenderTools, data fs.FS, kubernetes string) *Renderer {
	return &Renderer{tools: tools, data: data, kubernetes: kubernetes}
}

const previewBase = "environments/local-preview"
const providerPreview = "environments/qualified-local-preview"
const bootstrapPath = "environments/local-installation/bootstrap"

var localComposition = Document{
	"apiVersion": "kustomize.config.k8s.io/v1beta1", "kind": "Kustomization",
	"resources": []any{"namespaces.yaml", "quotas.yaml"},
}
var providerComposition = Document{
	"apiVersion": "kustomize.config.k8s.io/v1beta1", "kind": "Kustomization",
	"resources": []any{"../local-preview"},
	"patches": []any{map[string]any{
		"target": map[string]any{"kind": "ResourceQuota", "name": "fleet-data-budget"},
		"patch":  "apiVersion: v1\nkind: ResourceQuota\nmetadata: { name: fleet-data-budget, namespace: fleetiq-data }\nspec:\n  hard:\n    requests.storage: 8Gi\n    persistentvolumeclaims: '4'",
	}},
}

func checkComposition(data fs.FS, dir string, expected Document) error {
	raw, err := fs.ReadFile(data, dir+"/kustomization.yaml")
	if err != nil {
		return errors.New("manifest composition unavailable")
	}
	docs, err := Documents(raw)
	if err != nil || len(docs) != 1 || !reflect.DeepEqual(docs[0], expected) {
		return errors.New("unregistered manifest composition")
	}
	return nil
}

// stage copies reviewed declarative files into the private renderer directory.
// A chart is admitted without dependencies or plugin discovery. Its data comes
// from the binary's embedded reviewed fixture tree, not the current directory.
func stage(data fs.FS, root, source string) error {
	return fs.WalkDir(data, source, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return errors.New("reviewed manifest input unavailable")
		}
		target := filepath.Join(root, filepath.FromSlash(path))
		if d.IsDir() {
			return os.MkdirAll(target, 0700)
		}
		if !d.Type().IsRegular() {
			return errors.New("unregistered manifest input type")
		}
		raw, err := fs.ReadFile(data, path)
		if err != nil {
			return errors.New("cannot read reviewed manifest input")
		}
		if err := os.WriteFile(target, raw, 0600); err != nil {
			return errors.New("cannot stage manifest input")
		}
		return nil
	})
}

func checkChartInputs(data fs.FS, chart string) error {
	schema, err := fs.ReadFile(data, chart+"/values.schema.json")
	if err != nil || checkLocalSchema(schema) != nil {
		return errors.New("invalid or external chart schema reference")
	}
	raw, err := fs.ReadFile(data, chart+"/Chart.yaml")
	if err != nil {
		return errors.New("reviewed chart unavailable")
	}
	docs, err := Documents(raw)
	if err != nil || len(docs) != 1 || docs[0]["dependencies"] != nil {
		return errors.New("unregistered Helm dependencies")
	}
	return nil
}

func readQualifiedEdge(data fs.FS) (string, error) {
	raw, err := fs.ReadFile(data, "charts/fleetiq-runtime/qualified-edge.json")
	var edge struct {
		Image string `json:"image"`
	}
	if err != nil || json.Unmarshal(raw, &edge) != nil || !digestImage.MatchString(edge.Image) {
		return "", errors.New("reviewed qualified edge unavailable")
	}
	return edge.Image, nil
}

func checkOrdinaryRuntimeInputs(data fs.FS, providerLocal bool) error {
	paths := []string{"charts/fleetiq-runtime/values.yaml", previewBase + "/runtime.yaml"}
	if providerLocal {
		paths = append(paths, providerPreview+"/runtime.yaml")
	}
	for _, path := range paths {
		raw, err := fs.ReadFile(data, path)
		if err != nil {
			return errors.New("reviewed runtime values unavailable")
		}
		docs, err := Documents(raw)
		if err != nil || len(docs) != 1 || docs[0]["projectionReader"] != nil {
			return errors.New("projection reader requires its own Go qualification")
		}
	}
	return nil
}

// RenderPreview runs Kustomize, Helm lint and Helm template for one of the nine
// reviewed preview states. Its output still requires schema and product policy
// checks before it can qualify an installation.
func (r *Renderer) RenderPreview(ctx context.Context, state PreviewState) (resources []Document, err error) {
	return r.renderPreview(ctx, state, nil)
}

func (r *Renderer) renderPreview(ctx context.Context, state PreviewState, scoped Document) (resources []Document, err error) {
	if !slices.Contains(PreviewStates(), state) {
		return nil, errors.New("unregistered preview state")
	}
	if err := checkOrdinaryRuntimeInputs(r.data, state.ProviderLocal); err != nil {
		return nil, err
	}
	if err := checkComposition(r.data, previewBase, localComposition); err != nil {
		return nil, err
	}
	if state.ProviderLocal {
		if err := checkComposition(r.data, providerPreview, providerComposition); err != nil {
			return nil, err
		}
	}
	for _, name := range []string{"charts/fleetiq-runtime", "charts/fleetiq-data"} {
		if err := checkChartInputs(r.data, name); err != nil {
			return nil, err
		}
	}
	temporary, err := os.MkdirTemp("", "fleetiq-manifest-preview-")
	if err != nil {
		return nil, errors.New("cannot create private preview directory")
	}
	defer func() {
		if os.RemoveAll(temporary) != nil {
			resources = nil
			err = errors.Join(err, errors.New("manifest preview cleanup failed"))
		}
	}()
	for _, source := range []string{previewBase, "charts/fleetiq-runtime", "charts/fleetiq-data"} {
		if err := stage(r.data, temporary, source); err != nil {
			return nil, err
		}
	}
	dir := previewBase
	if state.ProviderLocal {
		dir = providerPreview
		if err := stage(r.data, temporary, dir); err != nil {
			return nil, err
		}
	}
	output, err := r.tools.Run(ctx, "kustomize", []string{"build", filepath.Join(temporary, dir)}, temporary)
	if err != nil {
		return nil, err
	}
	result, err := Documents(output)
	if err != nil {
		return nil, err
	}
	runtimeValues := map[string]any{"maintenance": state.Maintenance}
	if state.Nonlocal {
		edge, err := readQualifiedEdge(r.data)
		if err != nil {
			return nil, err
		}
		runtimeValues["edge"] = map[string]any{"image": edge}
	}
	if state.Analytics {
		runtimeValues["analytics"] = map[string]any{"enabled": true, "alertmanager": map[string]any{"configurationSecret": "fleet-alertmanager", "receiverCidrs": []string{"192.0.2.10/32"}}}
	}
	if scoped != nil {
		runtimeValues["workloadDatabase"] = Document{"workloads": scoped["workloads"]}
	}
	dataValues := map[string]any{"network": map[string]any{"runtimeNamespace": "fleetiq-local", "analyticsEnabled": state.Analytics}}
	if scoped != nil {
		dataValues["workloadDatabase"] = scoped
	}
	for _, chart := range []struct {
		name, namespace, nonlocal string
		values                    map[string]any
	}{
		{"runtime", "fleetiq-local", "backend.replicas=2,edge.replicas=2", runtimeValues},
		{"data", "fleetiq-data", "instances=3", dataValues},
	} {
		values, err := json.Marshal(chart.values)
		if err != nil {
			return nil, errors.New("cannot encode reviewed chart values")
		}
		override := filepath.Join(temporary, chart.name+".json")
		if err := os.WriteFile(override, values, 0600); err != nil {
			return nil, errors.New("cannot stage reviewed chart values")
		}
		args := []string{filepath.Join(temporary, "charts/fleetiq-"+chart.name), "--namespace", chart.namespace, "--kube-version", r.kubernetes, "--values", filepath.Join(temporary, previewBase, chart.name+".yaml")}
		if state.ProviderLocal {
			args = append(args, "--values", filepath.Join(temporary, dir, chart.name+".yaml"))
		}
		args = append(args, "--values", override)
		if state.Nonlocal {
			args = append(args, "--set", "profile=nonlocal", "--set", chart.nonlocal)
		}
		if _, err := r.tools.Run(ctx, "helm", append([]string{"lint", "--strict"}, args...), temporary); err != nil {
			return nil, err
		}
		rendered, err := r.tools.Run(ctx, "helm", append([]string{"template", "fleetiq"}, args...), temporary)
		if err != nil {
			return nil, err
		}
		docs, err := Documents(rendered)
		if err != nil {
			return nil, err
		}
		result = append(result, docs...)
	}
	return result, nil
}

// ValidateSchemas requires a valid result for every document. The single schema
// location points to a private copy of the exact verified local catalogue.
func (r *Renderer) ValidateSchemas(ctx context.Context, resources []Document) (count int, err error) {
	if len(resources) == 0 {
		return 0, errors.New("no manifest resources to validate")
	}
	temporary, err := os.MkdirTemp("", "fleetiq-manifest-schema-")
	if err != nil {
		return 0, errors.New("cannot create private schema validation directory")
	}
	defer func() {
		if os.RemoveAll(temporary) != nil {
			count = 0
			err = errors.Join(err, errors.New("manifest schema cleanup failed"))
		}
	}()
	var encoded bytes.Buffer
	for _, resource := range resources {
		raw, err := json.Marshal(resource)
		if err != nil {
			return 0, errors.New("invalid manifest resource")
		}
		if encoded.Len() != 0 {
			encoded.WriteString("---\n")
		}
		encoded.Write(raw)
		encoded.WriteByte('\n')
	}
	file := filepath.Join(temporary, "rendered.yaml")
	if err := os.WriteFile(file, encoded.Bytes(), 0600); err != nil {
		return 0, errors.New("cannot stage rendered manifest")
	}
	schema := r.tools.SchemaLocation()
	if !filepath.IsAbs(schema) || !strings.HasSuffix(schema, "{{.ResourceKind}}_{{.ResourceAPIVersion}}.json") {
		return 0, errors.New("invalid local schema location")
	}
	raw, err := r.tools.Run(ctx, "kubeconform", []string{"-strict", "-summary", "-output", "json", "-kubernetes-version", r.kubernetes, "-schema-location", schema, file}, temporary)
	if err != nil {
		return 0, err
	}
	var result struct {
		Summary map[string]*int `json:"summary"`
	}
	if json.Unmarshal(raw, &result) != nil {
		return 0, errors.New("invalid manifest schema response")
	}
	for name, want := range map[string]int{"valid": len(resources), "invalid": 0, "errors": 0, "skipped": 0} {
		if count := result.Summary[name]; count == nil || *count != want {
			return 0, fmt.Errorf("manifest schema validation incomplete for %d resources", len(resources))
		}
	}
	return len(resources), nil
}
