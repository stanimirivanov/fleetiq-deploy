package verification_test

import (
	"crypto/sha256"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

func workflowText(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile("../../" + path)
	if err != nil {
		t.Fatal(err)
	}
	return strings.ReplaceAll(string(b), "\r\n", "\n")
}

// Until maintainer cutover, match the exact protected workflow and its
// reviewed literal independently. Never evaluate or regenerate the renderer.
func TestProtectedWorkflow(t *testing.T) {
	actual := workflowText(t, ".github/workflows/ci.yml")
	const frozen = "10312322d6acc8319051bdc4214215d591a8f20342fd157c573986c0dd03b943"
	if fmt.Sprintf("%x", sha256.Sum256([]byte(actual))) != frozen {
		t.Fatal("protected workflow changed; review caller parity and event safety")
	}
	_, rest, ok := strings.Cut(workflowText(t, "tools/ci.mjs"), "export const expectedWorkflow = `")
	literal, end, closed := strings.Cut(rest, "`;")
	if !ok || !closed || !strings.HasPrefix(end, "\nexport function verifyWorkflow(") {
		t.Fatal("missing reviewed workflow literal")
	}
	expected := strings.NewReplacer("\\$", "$", "\\\\", "\\").Replace(literal)
	if expected != actual {
		t.Fatal("workflow differs from reviewed renderer")
	}
}

func TestCandidateTrigger(t *testing.T) {
	var workflow struct {
		Events      map[string]any    `yaml:"on"`
		Permissions map[string]string `yaml:"permissions"`
	}
	if err := yaml.Unmarshal([]byte(workflowText(t, ".github/workflows/manifest-candidate.yml")), &workflow); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"push": map[string]any{"branches": []any{"feature/issue-217"}}}
	if !reflect.DeepEqual(workflow.Events, want) || !reflect.DeepEqual(workflow.Permissions, map[string]string{"contents": "read"}) {
		t.Fatal("candidate must remain read-only and limited to issue-branch pushes")
	}
}
