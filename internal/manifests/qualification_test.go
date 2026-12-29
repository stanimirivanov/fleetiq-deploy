//go:build native

package manifests_test

import (
	"context"
	"encoding/json/v2"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/stanimirivanov/fleetiq-deploy/internal/manifests"
)

func TestInstalledInputs(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
	defer cancel()
	evidence, err := manifests.CheckCandidate(ctx, os.Getenv("FLEETIQ_MANIFEST_TOOLS"), manifests.AcquireNative, manifests.ExecuteNative)
	if !errors.Is(err, manifests.ErrIncomplete) || len(evidence.States) != 9 {
		t.Fatalf("native previews incomplete: %v", err)
	}
	if evidence.ProjectionSchemas["authorization"] != 38 || evidence.ProjectionSchemas["reader"] != 8 {
		t.Fatalf("missing reader checks %v", evidence.ProjectionSchemas)
	}
	if evidence.NetworkSchemas != 27 || evidence.ArgoSchemas != 2 {
		t.Fatal("missing network and Argo schemas")
	}
	if !slices.Equal(evidence.ScopedSchemas, []int{27, 27, 27, 27, 38}) {
		t.Fatalf("missing scoped grants %v", evidence.ScopedSchemas)
	}
	if evidence.WorkflowSchemas != 18 {
		t.Fatal("missing upgrade, demo or owner workflows")
	}
	if evidence.OperationSchemas != 13 {
		t.Fatalf("missing operation schemas %d", evidence.OperationSchemas)
	}
	if len(evidence.DemoData) != 7 || len(evidence.Workers) != 4 {
		t.Fatal("missing demo phase evidence")
	}
	b, err := json.Marshal(evidence)
	if err != nil {
		t.Fatal(err)
	}
	t.Log(string(b))
}

func TestWarmNativeSubstitutionAndRestoration(t *testing.T) {
	source := os.Getenv("FLEETIQ_MANIFEST_TOOLS")
	dir := filepath.Join(t.TempDir(), "cache")
	if err := os.CopyFS(dir, os.DirFS(source)); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{dir, filepath.Join(dir, "schemas")} {
		if err := os.Chmod(p, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		return os.Chmod(path, 0600)
	}); err != nil {
		t.Fatal(err)
	}
	check := func(valid bool) {
		t.Helper()
		calls := 0
		run := func(ctx context.Context, call manifests.Invocation) ([]byte, error) {
			calls++
			return manifests.ExecuteNative(ctx, call)
		}
		result, err := manifests.CheckCandidate(t.Context(), dir, manifests.AcquireNative, run)
		if valid {
			if !errors.Is(err, manifests.ErrIncomplete) || len(result.States) != 9 || calls == 0 {
				t.Fatalf("restored preview failed %v", err)
			}
		} else if err == nil || calls != 0 || len(result.States) != 0 || result.Activation != "" {
			t.Fatal("unverified cache reached native execution")
		}
	}
	check(true)
	for _, name := range []string{"helm", "schemas/namespace_v1.json"} {
		path := filepath.Join(dir, name)
		saved := path + ".saved"
		if err := os.Rename(path, saved); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("altered"), 0600); err != nil {
			t.Fatal(err)
		}
		check(false)
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(saved, path); err != nil {
			t.Fatal(err)
		}
		check(false)
		if err := os.Rename(saved, path); err != nil {
			t.Fatal(err)
		}
		check(true)
	}
}
