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

var offline = regexp.MustCompile(`^(?:(?:charts|environments|gitops|operations|harness/manifests|tools/manifests)/|book/minimal-demo/index\.html$|(?:docs/(?:.+/)?)?[\w.-]+\.md$)`)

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
