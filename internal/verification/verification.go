// Package verification preserves the deployment catalogue, PR change
// classification and receipt checks during the migration of individual sensors.
package verification

import (
	"errors"
	"regexp"
	"strings"
)

func Groups() map[string][]string {
	structural := []string{"toolchain", "harness-tests", "style", "policy", "manifests", "release-contracts", "secrets", "dependencies"}
	return map[string][]string{
		"development":         {"toolchain", "policy", "development-reload"},
		"structural":          structural,
		"docker":              {"toolchain", "policy", "installation", "analytics-routing", "demo-lifecycle"},
		"product":             {"toolchain", "policy", "installed-product"},
		"product-keycloak":    {"toolchain", "policy", "keycloak-product-refresh"},
		"simulator":           {"toolchain", "policy", "installed-simulator"},
		"manifests":           {"toolchain", "policy", "manifests"},
		"packages":            {"toolchain", "policy", "release-contracts", "oci-packages"},
		"packages-kubernetes": {"toolchain", "policy", "release-contracts", "manifests", "oci-packages-kubernetes"},
		"acceptance":          append(structural, "installation", "analytics-routing", "demo-lifecycle", "installed-product", "installed-simulator", "oci-packages"),
	}
}

var offline = regexp.MustCompile(`^(?:(?:charts|environments|gitops|operations|harness/manifests|tools/manifests)/|book/minimal-demo/index\.html$|(?:docs/(?:[^\r\n\x{2028}\x{2029}]+/)?)?[\w.-]+\.md$)`)

func impact(path string) string {
	switch path {
	case "local/demo/dev-browser.mjs", "local/demo/dev.yaml", "local/demo/scanner.Dockerfile", "local/demo/vite.config.mjs", "tools/demo-dev-lifecycle.mjs", "tools/demo-dev-platform-scan.mjs", "tools/demo-dev-qualification.mjs", "tools/demo-dev-sources.mjs", "tools/tests/demo-dev.test.mjs":
		return "development"
	case "charts/fleetiq-runtime/qualified-edge.json", "environments/minimal-demo/backend.json":
		return "full"
	}
	if offline.MatchString(path) {
		return "offline"
	}
	return "full"
}

// Route accepts git diff --name-status --no-renames --no-ext-diff -z output
// from a separately verified base and merge commit.
func Route(diff string) (string, error) {
	route := "offline"
	for diff != "" {
		status, tail, ok := strings.Cut(diff, "\x00")
		path, rest, terminated := strings.Cut(tail, "\x00")
		if !ok || !terminated || path == "" {
			return "", errors.New("malformed name-status diff")
		}
		diff = rest
		if status != "A" && status != "D" && status != "M" {
			route = "full"
			continue
		}
		switch impact(path) {
		case "full":
			route = "full"
		case "development":
			if route != "full" {
				route = "development"
			}
		}
	}
	return route, nil
}

type Evidence struct {
	Plan, Harness, Packages, Build, Qualification string
	Image                                         string
	Receipts                                      map[string]string
}

var artifactID = regexp.MustCompile(`^[1-9][0-9]*$`)

func (e Evidence) Passes(route string) bool {
	if e.Plan != "success" || e.Harness != "success" || e.Packages != "success" {
		return false
	}
	if route == "offline" {
		return e.Build == "skipped" && e.Qualification == "skipped"
	}
	if e.Build != "success" || e.Qualification != "success" || !artifactID.MatchString(e.Image) || e.Receipts["development"] != e.Image {
		return false
	}
	return route == "development" || route == "full" && e.Receipts["docker"] == e.Image && e.Receipts["product"] == e.Image && e.Receipts["simulator"] == e.Image
}

var fingerprint = regexp.MustCompile("^[0-9a-f]{64}$")

func (r Report) Completed(group, head string) bool {
	names, known := Groups()[group]
	if !known || r.SchemaVersion != 1 || r.Group != group || r.Outcome != "passed" || !revision.MatchString(head) || r.Head != head || !fingerprint.MatchString(r.SourceBefore) || r.SourceBefore != r.SourceAfter || len(r.Checks) != len(names) {
		return false
	}
	for i, name := range names {
		if r.Checks[i] != (Check{name, "passed"}) {
			return false
		}
	}
	return true
}

// Job captures the verifier and its always-run evidence upload separately.
type Job struct {
	Images            Images
	Verifier, Summary string
	Status, Upload    string
	Report            Report
}

// Accepts joins the recorded routing, job evidence and matrix receipts. A
// successful step alone cannot replace the matching complete group report.
func (e Event) Accepts(git Git, results Evidence, jobs map[string]Job) bool {
	plan, err := e.Select(git)
	if err != nil || !results.Passes(plan.Route) || len(results.Receipts) != len(plan.Qualifiers) {
		return false
	}
	if plan.Route == "offline" && results.Image != "" {
		return false
	}
	required := append([]string{"structural", "packages"}, plan.Qualifiers...)
	if len(jobs) != len(required) {
		return false
	}
	for _, group := range required {
		j := jobs[group]
		if group == "structural" || group == "packages" {
			if j.Images != (Images{}) {
				return false
			}
		} else if j.Images.ArtifactID != results.Image || !j.Images.Verified(e.SHA) || j.Images != jobs["development"].Images {
			return false
		}
		if j.Status != "success" || j.Upload != "success" || !j.Report.Completed(group, e.SHA) || j.Report.SourceBefore != jobs["structural"].Report.SourceBefore || !j.corroborated() {
			return false
		}
	}
	return true
}
