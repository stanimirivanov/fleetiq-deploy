//go:build native

package manifests_test

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stanimirivanov/fleetiq-deploy/internal/manifests"
)

func TestInstalledInputs(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
	defer cancel()
	evidence, err := manifests.CheckCandidate(ctx, os.Getenv("FLEETIQ_MANIFEST_TOOLS"), manifests.AcquireNative, manifests.ExecuteNative)
	if err != nil || len(evidence.States) != 9 {
		t.Fatalf("native previews incomplete: %v", err)
	}
	if !maps.Equal(evidence.FixtureSchemas, map[string]int{"ingestion": 7, "services": 20, "database": 14, "gateway-neutral": 13, "gateway-neutral-candidate": 1, "clock-neutral": 4, "clock-neutral-missing-sample": 4}) {
		t.Fatalf("missing probe phases %v", evidence.FixtureSchemas)
	}
	if evidence.ProjectionSchemas["authorization"] != 50 || evidence.ProjectionSchemas["reader"] != 10 {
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
	receipt, err := evidence.Receipt()
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(receipt, json.Deterministic(true))
	if err != nil {
		t.Fatal(err)
	}
	t.Log(string(b))
	for _, change := range []func(*manifests.CandidateEvidence){
		func(e *manifests.CandidateEvidence) {
			e.ProjectionSchemas = maps.Clone(e.ProjectionSchemas)
			e.ProjectionSchemas["reader"] = 8
		},
		func(e *manifests.CandidateEvidence) {
			e.ProjectionSchemas = maps.Clone(e.ProjectionSchemas)
			e.ProjectionSchemas["authorization"] = 38
		},
		func(e *manifests.CandidateEvidence) { e.States = e.States[:8] },
		func(e *manifests.CandidateEvidence) { e.Fingerprints = nil },
		func(e *manifests.CandidateEvidence) { e.WorkflowCounts = nil },
		func(e *manifests.CandidateEvidence) { e.Activation = "performed" },
	} {
		bad := evidence
		change(&bad)
		if got, err := bad.Receipt(); err == nil || got != nil {
			t.Fatal("issued incomplete receipt")
		}
	}
}

func TestWarmNativeSubstitutionAndRestoration(t *testing.T) {
	source := os.Getenv("FLEETIQ_MANIFEST_TOOLS")
	dir := copyCache(t, source)
	checkWarmInputs(t, dir)
}

func copyCache(t *testing.T, source string) string {
	t.Helper()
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
	return dir
}

func checkWarmInputs(t *testing.T, dir string) {
	check := func(valid bool) {
		t.Helper()
		calls := 0
		run := func(ctx context.Context, call manifests.Invocation) ([]byte, error) {
			calls++
			return manifests.ExecuteNative(ctx, call)
		}
		result, err := manifests.CheckCandidate(t.Context(), dir, manifests.AcquireNative, run)
		if valid {
			if err != nil || len(result.States) != 9 || calls == 0 {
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

func TestNativeWorkerRefusesSubstitution(t *testing.T) {
	cache := os.Getenv("FLEETIQ_MANIFEST_TOOLS")
	// The executable remains the real pinned Helm. Change its rendered output at
	// the policy boundary to exercise a schema-valid workload substitution.
	changed := false
	run := func(ctx context.Context, call manifests.Invocation) ([]byte, error) {
		b, err := manifests.ExecuteNative(ctx, call)
		if err == nil && filepath.Base(call.Program) == "helm" && slices.Contains(call.Args, "operation=workers") {
			mutated := bytes.Replace(b, []byte("fleetiq-db-ingest-tcp-url"), []byte("fleetiq-db-replay-worker-url"), 1)
			changed = !bytes.Equal(b, mutated)
			return mutated, nil
		}
		return b, err
	}
	_, err := manifests.CheckCandidate(t.Context(), cache, manifests.AcquireNative, run)
	if !changed || err == nil || !strings.Contains(err.Error(), "worker identity") {
		t.Fatalf("wrong worker refusal: %v", err)
	}
}
