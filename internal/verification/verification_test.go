package verification_test

import (
	"os"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/stanimirivanov/fleetiq-deploy/internal/verification"
)

func TestEveryGroupMatchesFrozenCatalogue(t *testing.T) {
	raw, err := os.ReadFile("../../tools/verification-catalogue.mjs")
	if err != nil {
		t.Fatal(err)
	}
	// Read only the declaration. No evaluation of the legacy runner.
	entries := regexp.MustCompile(`(?m)^  '?([a-z-]+)'?: \[([^\]]+)\],`).FindAllStringSubmatch(string(raw), -1)
	if len(entries) != 10 {
		t.Fatal("expected ten existing groups")
	}
	want := map[string][]string{}
	for _, entry := range entries {
		for _, sensor := range strings.Split(entry[2], ",") {
			if name := strings.Trim(strings.TrimSpace(sensor), "'"); name != "" {
				want[entry[1]] = append(want[entry[1]], name)
			}
		}
	}
	if !reflect.DeepEqual(verification.Groups(), want) {
		t.Fatal("verification groups or sensor order changed")
	}
}

func TestPlanKeepsBroadestImpact(t *testing.T) {
	for _, tc := range []struct{ diff, route string }{
		{"M\x00charts/example.yaml\x00", "offline"},
		{"A\x00docs/development/a.md\x00M\x00local/demo/dev.yaml\x00", "development"},
		{"M\x00charts/example.yaml\x00A\x00go.mod\x00", "full"},
		{"M\x00environments/minimal-demo/backend.json\x00", "full"},
		{"M\x00charts/fleetiq-runtime/qualified-edge.json\x00", "full"},
		{"T\x00README.md\x00", "full"},
	} {
		got, err := verification.Route(tc.diff)
		if err != nil || got != tc.route {
			t.Errorf("%q: %s %v", tc.diff, got, err)
		}
	}
	for _, bad := range []string{"M\x00", "M\x00\x00", "M\x00charts/example"} {
		if _, err := verification.Route(bad); err == nil {
			t.Fatal("accepted malformed diff")
		}
	}
}

func TestVerdictRequiresEverySelectedReceipt(t *testing.T) {
	e := verification.Evidence{Plan: "success", Harness: "success", Packages: "success", Build: "skipped", Qualification: "skipped"}
	if !e.Passes("offline") || e.Passes("full") || e.Passes("other") {
		t.Fatal("wrong offline verdict")
	}
	e.Build, e.Qualification, e.Image = "success", "success", "123"
	e.Receipts = map[string]string{"development": "123"}
	if !e.Passes("development") || e.Passes("full") || e.Passes("offline") {
		t.Fatal("wrong development verdict")
	}
	for _, group := range []string{"product", "docker", "simulator"} {
		e.Receipts[group] = e.Image
	}
	if !e.Passes("full") {
		t.Fatal("complete receipts rejected")
	}
	for group := range e.Receipts {
		e.Receipts[group] = "999"
		if e.Passes("full") {
			t.Fatalf("mismatched %s receipt accepted", group)
		}
		e.Receipts[group] = e.Image
	}
	e.Packages = "skipped"
	if e.Passes("full") {
		t.Fatal("missing package evidence accepted")
	}
}
