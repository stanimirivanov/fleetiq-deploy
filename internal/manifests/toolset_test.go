package manifests_test

import (
	"encoding/json"
	"testing"

	"github.com/stanimirivanov/fleetiq-deploy/internal/manifests"
	"github.com/stanimirivanov/fleetiq-deploy/tools/manifests"
)

func TestReviewedLockSelectsCompleteInputSet(t *testing.T) {
	lock, err := manifests.ParseLock([]byte(manifestlock.Reviewed()))
	if err != nil {
		t.Fatal(err)
	}
	entries, err := lock.Inputs("linux", "amd64")
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 24 || lock.KubernetesVersion() != "1.35.0" {
		t.Fatalf("unexpected declaration: %d members, Kubernetes %s", len(entries), lock.KubernetesVersion())
	}
	expected := map[string]string{
		"helm":                      "b66cb19f2b31f9d427632ea6c4b4a1ff89b74ecaeaee323cd166da41a7af53bd",
		"schemas/namespace_v1.json": "324fae677b98d1a6d54340db0c334d053e8ffbafceb3f73326e41de2610d5843",
	}
	for _, entry := range entries {
		if digest, ok := expected[entry.Name]; ok {
			if entry.SHA256 != digest || entry.MaxBytes <= 0 {
				t.Fatalf("incorrect input %s", entry.Name)
			}
			delete(expected, entry.Name)
		}
	}
	if len(expected) != 0 {
		t.Fatalf("missing inputs: %v", expected)
	}
	if _, err := lock.Inputs("linux", "arm64"); err == nil {
		t.Fatal("unsupported platform selected")
	}
}

func TestLockRefusesUnregisteredInputs(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(map[string]any)
	}{
		{"extra tool", func(m map[string]any) { m["tools"].(map[string]any)["other"] = m["tools"].(map[string]any)["helm"] }},
		{"path escape", func(m map[string]any) { m["schemas"].([]any)[0].(map[string]any)["file"] = "../namespace_v1.json" }},
		{"duplicate schema", func(m map[string]any) { m["schemas"] = append(m["schemas"].([]any), m["schemas"].([]any)[0]) }},
		{"wrong version argv", func(m map[string]any) {
			m["tools"].(map[string]any)["helm"].(map[string]any)["versionArgs"] = []any{"plugin", "install"}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var m map[string]any
			if err := json.Unmarshal([]byte(manifestlock.Reviewed()), &m); err != nil {
				t.Fatal(err)
			}
			tc.mutate(m)
			b, err := json.Marshal(m)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := manifests.ParseLock(b); err == nil {
				t.Fatal("unsafe declaration accepted")
			}
		})
	}
}

func TestLockRefusesDuplicateKeys(t *testing.T) {
	raw := `{"format":"unexpected",` + manifestlock.Reviewed()[1:]
	if _, err := manifests.ParseLock([]byte(raw)); err == nil {
		t.Fatal("ambiguous lock admitted")
	}
}
