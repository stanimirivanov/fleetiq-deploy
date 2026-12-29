package manifests_test

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	data "github.com/stanimirivanov/fleetiq-deploy"
	"github.com/stanimirivanov/fleetiq-deploy/internal/manifests"
)

type rendererCall struct {
	tool string
	args []string
}
type renderTools struct {
	calls          []rendererCall
	t              *testing.T
	schemaResponse string
}

func (r *renderTools) SchemaLocation() string {
	return "/private/schemas/{{.ResourceKind}}_{{.ResourceAPIVersion}}.json"
}
func (r *renderTools) Run(_ context.Context, tool string, args []string, dir string) ([]byte, error) {
	r.calls = append(r.calls, rendererCall{tool, append([]string(nil), args...)})
	if !filepath.IsAbs(dir) {
		r.t.Fatal("relative command directory")
	}
	switch tool {
	case "kustomize":
		if _, err := os.Stat(filepath.Join(args[1], "kustomization.yaml")); err != nil {
			r.t.Fatal("composition not staged")
		}
		return []byte("apiVersion: v1\nkind: Namespace\nmetadata: {name: fleetiq-local}\n"), nil
	case "helm":
		if args[0] == "lint" {
			return nil, nil
		}
		if strings.HasSuffix(args[2], "fleetiq-runtime") {
			if _, err := os.Stat(filepath.Join(args[2], "templates", "_helpers.tpl")); err != nil {
				r.t.Fatal("chart helper not staged")
			}
		}
		if _, err := os.Stat(filepath.Join(args[2], "Chart.yaml")); err != nil {
			r.t.Fatal("chart not staged")
		}
		return []byte("apiVersion: v1\nkind: ServiceAccount\nmetadata: {name: example}\n"), nil
	case "kubeconform":
		if !slices.Contains(args, "-strict") || slices.Contains(args, "-ignore-missing-schemas") || !slices.Contains(args, r.SchemaLocation()) {
			r.t.Fatal("strict local-schema grammar changed")
		}
		bytes, err := os.ReadFile(args[len(args)-1])
		if err != nil || len(bytes) == 0 {
			r.t.Fatal("no staged resources")
		}
		return []byte(r.schemaResponse), nil
	}
	r.t.Fatalf("unexpected tool %s", tool)
	return nil, nil
}

func TestPreviewMatrixRunsRealToolGrammarAgainstStagedData(t *testing.T) {
	states := manifests.PreviewStates()
	if len(states) != 9 {
		t.Fatalf("unexpected matrix size %d", len(states))
	}
	for _, state := range states {
		tools := &renderTools{t: t, schemaResponse: `{"summary":{"valid":3,"invalid":0,"errors":0,"skipped":0}}`}
		renderer := manifests.NewRenderer(tools, data.Reviewed(), "1.35.0")
		resources, err := renderer.RenderPreview(context.Background(), state)
		if err != nil {
			t.Fatal(err)
		}
		if len(resources) != 3 || len(tools.calls) != 5 {
			t.Fatalf("wrong aggregation or native calls: %d / %d", len(resources), len(tools.calls))
		}
		for _, c := range tools.calls {
			if c.tool == "helm" && c.args[0] == "template" {
				if slices.Contains(c.args, "--dependency-update") || !slices.Contains(c.args, "1.35.0") {
					t.Fatal("wrong helm invocation")
				}
				if state.Nonlocal != slices.Contains(c.args, "profile=nonlocal") {
					t.Fatal("nonlocal selection lost")
				}
				if state.ProviderLocal != strings.Contains(strings.Join(c.args, " "), "qualified-local-preview") {
					t.Fatal("provider selection lost")
				}
			}
		}
		if count, err := renderer.ValidateSchemas(context.Background(), resources); err != nil || count != 3 {
			t.Fatalf("schema validation: %d %v", count, err)
		}
		if _, err := os.Stat(filepath.Dir(tools.calls[0].args[1])); !os.IsNotExist(err) {
			t.Fatal("render directory remained")
		}
	}
}

func reviewedFiles(t *testing.T) fstest.MapFS {
	t.Helper()
	var files fstest.MapFS = map[string]*fstest.MapFile{}
	err := fs.WalkDir(data.Reviewed(), ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		b, err := fs.ReadFile(data.Reviewed(), path)
		if err != nil {
			return err
		}
		files[path] = &fstest.MapFile{Data: b}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}
func TestUnregisteredCompositionRefusesBeforeNativeExecution(t *testing.T) {
	files := reviewedFiles(t)
	files["environments/local-preview/kustomization.yaml"].Data = []byte("apiVersion: kustomize.config.k8s.io/v1beta1\nkind: Kustomization\nresources: [https://invalid.invalid/base]\n")
	tools := &renderTools{t: t}
	renderer := manifests.NewRenderer(tools, files, "1.35.0")
	if _, err := renderer.RenderPreview(context.Background(), manifests.PreviewStates()[0]); err == nil || len(tools.calls) != 0 {
		t.Fatal("unregistered input reached renderer")
	}
}

func TestSchemaSummaryRefusesSkippedOrLostResources(t *testing.T) {
	docs, err := manifests.Documents([]byte("apiVersion: v1\nkind: Namespace\nmetadata: {name: fleet}\n"))
	if err != nil {
		t.Fatal(err)
	}
	for _, summary := range []string{`{"summary":{"valid":1,"invalid":null,"errors":0,"skipped":0}}`, `{"summary":{"valid":1,"invalid":1,"invalid":0,"errors":0,"skipped":0}}`, `{"summary":{"valid":1,"invalid":0,"errors":0,"skipped":1}}`, `{"summary":{"valid":0,"invalid":0,"errors":0,"skipped":0}}`, `{"summary":{"valid":1}}`} {
		tools := &renderTools{t: t, schemaResponse: summary}
		renderer := manifests.NewRenderer(tools, data.Reviewed(), "1.35.0")
		if _, err := renderer.ValidateSchemas(context.Background(), docs); err == nil {
			t.Fatalf("accepted incomplete summary %s", summary)
		}
	}
}

func TestDocumentsRejectDuplicateYAMLFields(t *testing.T) {
	if _, err := manifests.Documents([]byte("kind: Namespace\nkind: Secret\n")); err == nil {
		t.Fatal("duplicate YAML fields accepted")
	}
}

func TestPreviewBundleExcludesScriptedProjectionTemplate(t *testing.T) {
	if _, err := fs.Stat(data.Reviewed(), "charts/fleetiq-runtime/templates/projection-reader.yaml"); !os.IsNotExist(err) {
		t.Fatal("scripted projection template was embedded")
	}
	files := reviewedFiles(t)
	files["environments/local-preview/runtime.yaml"].Data = append(files["environments/local-preview/runtime.yaml"].Data, []byte("\nprojectionReader: {phase: pod}\n")...)
	tools := &renderTools{t: t}
	renderer := manifests.NewRenderer(tools, files, "1.35.0")
	if _, err := renderer.RenderPreview(context.Background(), manifests.PreviewState{}); err == nil || len(tools.calls) != 0 {
		t.Fatal("unported scripted projection selection reached a renderer")
	}
}

func TestOnlyReviewedPreviewStatesReachTools(t *testing.T) {
	for _, state := range []manifests.PreviewState{
		{Analytics: true, ProviderLocal: true},
		{Analytics: true, Maintenance: true, Nonlocal: true},
		{Nonlocal: true, ProviderLocal: true},
	} {
		tools := &renderTools{t: t}
		renderer := manifests.NewRenderer(tools, data.Reviewed(), "1.35.0")
		if _, err := renderer.RenderPreview(t.Context(), state); err == nil || len(tools.calls) != 0 {
			t.Errorf("unregistered state reached tools: %+v", state)
		}
		if err := manifests.PreviewInventory(previewIdentities(basePreviewIdentities+"\n"+analyticsIdentities), state); err == nil {
			t.Errorf("unregistered inventory accepted: %+v", state)
		}
	}
}

func TestChartReferencesCheckedBeforeRendering(t *testing.T) {
	for _, chart := range []string{"runtime", "data"} {
		files := reviewedFiles(t)
		files["charts/fleetiq-"+chart+"/values.schema.json"].Data = []byte(`{"properties":{"nested":{"$ref":"https://invalid.invalid/schema"}}}`)
		tools := &renderTools{t: t}
		renderer := manifests.NewRenderer(tools, files, "1.35.0")
		if _, err := renderer.RenderPreview(t.Context(), manifests.PreviewState{}); err == nil || len(tools.calls) != 0 {
			t.Errorf("%s external schema reached renderer", chart)
		}
	}
}
