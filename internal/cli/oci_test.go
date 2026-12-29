package cli_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/json/v2"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestInstalledOCI(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "fleetiq-deploy")
	cmd := exec.Command("go", "build", "-o", bin, "../../cmd/fleetiq-deploy")
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatal(string(b))
	}
	head := strings.Repeat("a", 40)
	receipt, _ := filepath.Abs("../verification/testdata/manifest.json")
	bundle, err := exec.Command(bin, "verify", "oci-bundle", head, receipt).Output()
	if err != nil {
		t.Fatal(err)
	}
	digest := func(b []byte) string { return fmt.Sprintf("sha256:%x", sha256.Sum256(b)) }
	id := digest(bundle)
	pin, err := os.ReadFile("../../charts/fleetiq-oci-qualification-draft/go-verifier.digest")
	if err != nil {
		t.Fatal(err)
	}
	encode := func(v any) string {
		b, err := json.Marshal(v, json.Deterministic(true))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	artifacts := map[string]any{}
	for _, role := range []string{"runtime", "data", "envelope"} {
		artifacts[role] = map[string]string{"archive": digest([]byte(role)), "oci": digest([]byte(role + "-oci"))}
	}
	message := encode(map[string]any{"revision": head, "inputDigest": id, "artifacts": artifacts, "checks": map[string]bool{"emptyCatalog": true, "archives": true, "renders": true, "missing": true, "overwrite": true, "retag": true}})
	job := "12345678-1234-1234-1234-123456789abc"
	source := strings.Repeat("b", 64)
	review := encode(map[string]any{"Revision": head, "Before": source, "After": source, "InputDigest": id, "Namespace": "oci-qualification", "Job": "pilot", "JobUID": job, "Condition": "Complete", "ConfigOwner": job, "Immutable": true, "DeleteUID": job, "JobGone": true, "PodGone": true, "ConfigGone": true,
		"Pods": []any{map[string]any{"OwnerUID": job, "Controller": true, "Phase": "Succeeded", "ImageID": strings.TrimSpace(string(pin)), "Exit": 0, "RegistryRestarts": 0, "VerifierRestarts": 0, "Message": message}}})
	run := func(r string, b []byte, approval string, pass bool) []byte {
		for name, raw := range map[string][]byte{"review.json": []byte(r), "reviewed.json": b} {
			if err := os.WriteFile(filepath.Join(dir, name), raw, 0600); err != nil {
				t.Fatal(err)
			}
		}
		out, err := exec.Command(bin, "verify", "oci-result", dir, approval).Output()
		if (err == nil) != pass || !pass && len(out) > 0 || pass && !bytes.Contains(out, []byte("offline-only")) {
			t.Fatalf("pass=%t %v %s", pass, err, out)
		}
		return out
	}
	good := run(review, bundle, digest([]byte(review)), true)
	qualified := strings.Replace(review, strings.TrimSpace(string(pin)), "registry.invalid:5000/example/image@"+strings.TrimSpace(string(pin)), 1)
	run(qualified, bundle, digest([]byte(qualified)), true)
	run(review, bundle, id, false)
	run(review, append(bundle, ' '), digest([]byte(review)), false)
	for _, pair := range [][2]string{{`\"retag\":true`, `\"retag\":false`}, {`"Exit":0,`, ""}, {`"PodGone":true`, `"PodGone":false`}, {`"RegistryRestarts":0`, `"RegistryRestarts":1`}, {`"OwnerUID":"1`, `"OwnerUID":"2`}, {strings.TrimSpace(string(pin)), "wrong@" + id + "@" + strings.TrimSpace(string(pin))}, {strings.TrimSpace(string(pin)), id}, {source, strings.Repeat("c", 64)}, {digest([]byte("runtime")), digest([]byte("data"))}} {
		bad := strings.Replace(review, pair[0], pair[1], 1)
		if bad == review {
			t.Fatal(pair)
		}
		run(bad, bundle, digest([]byte(bad)), false)
		if !bytes.Equal(good, run(review, bundle, digest([]byte(review)), true)) {
			t.Fatal("restoration")
		}
	}
}
