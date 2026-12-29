package verification_test

import (
	v "github.com/stanimirivanov/fleetiq-deploy/internal/verification"
	"slices"
	"strings"
	"testing"
)

var head = strings.Repeat("a", 40)

func TestReviewBinding(t *testing.T) {
	base, tip := strings.Repeat("b", 40), strings.Repeat("c", 40)
	event := v.Event{Name: "pull_request", SHA: head, Base: base, Tip: tip}
	recorded := map[string]string{
		"rev-parse HEAD":                head,
		"rev-list --parents -1 " + head: head + " " + base + " " + tip,
		"diff --name-status --no-renames --no-ext-diff -z " + base + " " + head + " --": "M\x00go.mod\x00",
	}
	git := func(args ...string) (string, error) {
		s, ok := recorded[strings.Join(args, " ")]
		if !ok {
			t.Fatalf("unexpected git %v", args)
		}
		return s, nil
	}
	check := func(want string, groups ...string) {
		t.Helper()
		plan, err := event.Select(git)
		if (err == nil) != (want != "") || plan.Route != want || !slices.Equal(plan.Qualifiers, groups) {
			t.Fatalf("plan %v %v", plan, err)
		}
	}
	full := func() { check("full", "docker", "product", "simulator", "development") }
	full()
	for k, value := range recorded {
		recorded[k] = value + "x"
		check("")
		recorded[k] = value
		full()
	}
	for k := range recorded {
		if strings.HasPrefix(k, "diff ") {
			recorded[k] = "M\x00local/demo/dev.yaml\x00"
			check("development", "development")
			recorded[k] = "M\x00README.md\x00"
			check("offline")
		}
	}
	event = v.Event{Name: "workflow_dispatch", SHA: head, Ref: "refs/heads/main", Source: head}
	full()
	event.Source = tip
	check("")
	event.Source = head
	full()
	event.Ref = "refs/heads/feature"
	check("")
	event.Ref = "refs/heads/main"
	full()
	event.Name = "push"
	check("")
}

func TestDocsLineSeparators(t *testing.T) {
	for _, sep := range []string{"\r", "\n", "\u2028", "\u2029"} {
		if got, _ := v.Route("M\x00docs/a" + sep + "b/doc.md\x00"); got != "full" {
			t.Error("underclassified documentation path")
		}
	}
}
