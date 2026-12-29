//go:build native

package manifests

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	data "github.com/stanimirivanov/fleetiq-deploy"
	"github.com/stanimirivanov/fleetiq-deploy/tools/manifests"
)

// This migration control renders the frozen source declaration as inert chart
// data. No interpreter or recovery executable is built into the installed CLI.
func TestRecoveryChartCompatibility(t *testing.T) {
	ctx := t.Context()
	cache := os.Getenv("FLEETIQ_MANIFEST_TOOLS")
	lock, err := ParseLock([]byte(manifestlock.Reviewed()))
	if err != nil {
		t.Fatal(err)
	}
	entries, err := lock.Inputs("linux", "amd64")
	if err != nil {
		t.Fatal(err)
	}
	inputs, err := AcquireNative(ctx, cache, entries, AggregateInputBytes)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := inputs.Close(); err != nil {
			t.Error(err)
		}
	}()
	tools, err := OpenToolset(ctx, lock, inputs, ExecuteNative)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := tools.Close(); err != nil {
			t.Error(err)
		}
	}()
	f := fixtures{Renderer: NewRenderer(tools, data.Reviewed(), lock.KubernetesVersion()), dir: t.TempDir()}
	for _, path := range []string{runtimeChart, operationsChart, previewBase, providerPreview, demo} {
		if err := stage(f.data, f.dir, path); err != nil {
			t.Fatal(err)
		}
	}
	if err := stage(data.Projection(), f.dir, runtimeChart); err != nil {
		t.Fatal(err)
	}
	filename := runtimeChart + "/files/projection-reader-recovery.py"
	b, err := os.ReadFile("../../" + filename)
	if err != nil || fmt.Sprintf("%x", sha256.Sum256(b)) != "bc9d7d181eac7073a6fadbe53b14cfbd10d81eb11311accd6aeef3c61082e05e" {
		t.Fatal("unreviewed historical reader")
	}
	if err := os.Mkdir(filepath.Join(f.dir, runtimeChart, "files"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.dir, filename), b, 0400); err != nil {
		t.Fatal(err)
	}
	selection := Document{"phase": "pod", "attempt": "attempt-01", "audience": readerAudience, "gatewayAddress": "172.18.0.4", "observerServiceAddress": "10.96.40.2", "observerPodAddress": "10.244.1.12", "qualification": "recovery", "readerImage": "registry.invalid/staged-python@sha256:" + strings.Repeat("a", 64)}
	for _, tenant := range []string{"tenant-recovery-normal", "tenant-recovery-lost-response"} {
		docs, err := f.observer(ctx, projectionApps, selection, true, "--set-literal", "rebuildCurrentObserver.tenant="+tenant)
		if err != nil || len(docs) != 1 {
			t.Fatal("recovery fixture failed", err)
		}
		c := named(list(object(docs[0]["spec"])["containers"]), "reader")
		want := []any{strings.TrimSpace(string(b)), "fleet.local.test", "18443", "172.18.0.4", "/api/v1/tenants/" + tenant + "/assets/asset/properties/electrical.voltage/versions/1/current"}
		if !reflect.DeepEqual(c["args"], want) || !reflect.DeepEqual(c["command"], []any{"python3", "-I", "-u", "-c"}) {
			t.Fatal("unexpected recovery carrier")
		}
		if tenant == "tenant-recovery-normal" {
			controls, err := f.guards(ctx, docs[0], selection)
			if err != nil {
				t.Fatal(err)
			}
			policy := object(find(controls, "ValidatingAdmissionPolicy", projectionApps+"-fleetiq-projection-reader-attempt-01")["spec"])
			saved := policy["matchConstraints"]
			policy["matchConstraints"] = Document{}
			inputs := Document{"phase": "admit", "launcher": "projection-launcher", "witness": "system:serviceaccount:qual-projection-177-operations:fleetiq-projection-witness"}
			if guardPolicy(controls[:6], "fleetiq-projection-reader-attempt-01", inputs, "recovery") == nil {
				t.Fatal("missing admission scope accepted")
			}
			policy["matchConstraints"] = saved
			docs = append(docs, controls...)
		}
		if _, err = f.ValidateSchemas(ctx, docs); err != nil {
			t.Fatal(err)
		}
	}
}
