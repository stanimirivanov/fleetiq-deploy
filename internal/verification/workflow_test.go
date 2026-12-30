package verification_test

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// Pin the entire reviewed workflows, including commands and job overrides.
// The old renderer remains inert migration evidence.
func TestProtectedWorkflow(t *testing.T) {
	for path, want := range map[string]string{
		".github/workflows/ci.yml":                 "a03eba3fb262502a54ec242258317680cc9a5525676a8df0cf7e2530287e056a",
		".github/workflows/publish-release.yml":    "01c132f5f99d187f00adccbae4f281d104cce1a1725959d50482cdf9449fdc50",
		"tools/ci.mjs":                             "613dc83aab9acd59c177e4fd68e529bc02e280780ccfd81bd81914d670cfe67e",
		".github/workflows/manifest-candidate.yml": "e299c63906905a6029a1b971644ff98b406447660ac50f1c5367467a7e566666",
		".github/workflows/h7-reporting.yml":       "90371895cb1c09ff57d98e351f42e846c9682d13d6b769032bbe70fb761ae7a0",
	} {
		raw, err := os.ReadFile("../../" + path)
		if err != nil {
			t.Fatal(err)
		}
		normalized := strings.ReplaceAll(string(raw), "\r\n", "\n")
		if fmt.Sprintf("%x", sha256.Sum256([]byte(normalized))) != want {
			t.Errorf("%s changed; review caller parity, permissions and event safety", path)
		}
	}
}

// An offline pass must never be a ci.yml PR run. The separate publisher
// consults that particular workflow as evidence of real qualification.
func TestWorkflowEvents(t *testing.T) {
	const dir = "../../.github/workflows"
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var workflows []string
	for _, entry := range entries {
		if ext := filepath.Ext(entry.Name()); ext == ".yaml" || ext == ".yml" {
			workflows = append(workflows, entry.Name())
		}
	}
	if !reflect.DeepEqual(workflows, []string{"ci.yml", "h7-reporting.yml", "manifest-candidate.yml", "publish-release.yml"}) {
		t.Fatalf("review workflow inventory %v", workflows)
	}
	for _, name := range workflows {
		raw, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if !safeEvents(name, string(raw)) {
			t.Errorf("unsafe triggers or permissions for %s", name)
		}
		if name == "h7-reporting.yml" {
			for _, change := range [][2]string{
				{"push:", "pull_request:\n  push:"},
				{"feature/h7-reporting", "main"},
				{"contents: read", "contents: write"},
				{"report:", "report:\n    permissions: write-all"},
			} {
				if safeEvents(name, strings.Replace(string(raw), change[0], change[1], 1)) {
					t.Fatalf("unsafe reporting change accepted: %q", change)
				}
			}
		} else if name == "manifest-candidate.yml" {
			for _, change := range [][2]string{
				{"pull_request:", "pull_request_target:"},
				{"contents: read", "contents: write"},
				{"offline:", "offline:\n    permissions: write-all"},
				{"pull_request:", "pull_request:\n    paths: ['docs/**']"},
			} {
				if safeEvents(name, strings.Replace(string(raw), change[0], change[1], 1)) || !safeEvents(name, string(raw)) {
					t.Fatalf("event control failed for %q", change)
				}
			}
		} else if safeEvents(name, strings.Replace(string(raw), "workflow_dispatch:", "pull_request:\n  workflow_dispatch:", 1)) {
			t.Fatalf("PR reached %s", name)
		}
	}
}

func safeEvents(name, raw string) bool {
	var workflow struct {
		Events      map[string]any            `yaml:"on"`
		Permissions map[string]string         `yaml:"permissions"`
		Jobs        map[string]map[string]any `yaml:"jobs"`
	}
	if yaml.Unmarshal([]byte(raw), &workflow) != nil || !reflect.DeepEqual(workflow.Permissions, map[string]string{"contents": "read"}) {
		return false
	}
	if name == "ci.yml" {
		if workflow.Jobs["route"]["if"] != "github.ref == 'refs/heads/main' && inputs.source_revision == github.sha" {
			return false
		}
		for _, id := range []string{"structural", "packages", "build"} {
			if workflow.Jobs[id]["needs"] != "route" {
				return false
			}
		}
	}
	if name == "h7-reporting.yml" {
		want := map[string]any{"push": map[string]any{"branches": []any{"feature/h7-reporting"}}}
		job, ok := workflow.Jobs["report"]
		_, override := job["permissions"]
		return reflect.DeepEqual(workflow.Events, want) && len(workflow.Jobs) == 1 && ok && !override
	}
	if name != "manifest-candidate.yml" {
		_, manual := workflow.Events["workflow_dispatch"]
		return manual && len(workflow.Events) == 1
	}
	want := map[string]any{"pull_request": nil, "push": map[string]any{"branches": []any{"feature/issue-217"}}}
	job, ok := workflow.Jobs["offline"]
	_, override := job["permissions"]
	return reflect.DeepEqual(workflow.Events, want) && len(workflow.Jobs) == 1 && ok && !override
}
