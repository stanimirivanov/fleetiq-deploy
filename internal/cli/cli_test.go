package cli_test

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/stanimirivanov/fleetiq-deploy/internal/cli"
)

func TestUnqualifiedManifestCandidateCannotClaimSuccess(t *testing.T) {
	var out, diagnostics bytes.Buffer
	code := cli.Run(context.Background(), []string{"verify", "manifests"}, &out, &diagnostics)
	if code != 1 || out.Len() != 0 || !strings.Contains(diagnostics.String(), "manifest verification incomplete") {
		t.Fatalf("unexpected CLI result %d %q %q", code, out.String(), diagnostics.String())
	}
}

func TestCLIRefusesUnregisteredOrAmbiguousOperations(t *testing.T) {
	for _, args := range [][]string{{"verify"}, {"verify", "manifest"}, {"release", "apply"}, {"verify", "manifests", "--execute"}, {"verify", "manifests", "--tools-dir", "relative"}, {"verify", "manifests", "--tools-dir", "/first", "--tools-dir", "/second"}} {
		var out, diagnostics bytes.Buffer
		code := cli.Run(context.Background(), args, &out, &diagnostics)
		if code != 2 || out.Len() != 0 || diagnostics.Len() == 0 {
			t.Fatalf("accepted unexpected grammar %q: %d", args, code)
		}
	}
}

func TestInstalledHelpAdvertisesOnlyVerifiedScope(t *testing.T) {
	for _, args := range [][]string{{}, {"--help"}, {"verify", "manifests", "--help"}} {
		var out, diagnostics bytes.Buffer
		code := cli.Run(context.Background(), args, &out, &diagnostics)
		if code != 0 || !strings.Contains(out.String(), "verify manifests") || diagnostics.Len() != 0 {
			t.Fatalf("unexpected help result %d %q %q", code, out.String(), diagnostics.String())
		}
	}
}

func TestCandidateRequiresReviewedBytes(t *testing.T) {
	var out, diagnostics bytes.Buffer
	code := cli.Run(context.Background(), []string{"verify", "candidate", t.TempDir(), "sha256:" + strings.Repeat("a", 64)}, &out, &diagnostics)
	if code != 1 || out.Len() != 0 || !strings.Contains(diagnostics.String(), "candidate verification incomplete") {
		t.Fatalf("missing evidence: %d %q %q", code, out.String(), diagnostics.String())
	}
}

func TestRestartRequiresOwnedInstallation(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, tc := range []struct {
		args string
		want int
	}{
		{"local restart ../test", 2}, {"local restart test --execute", 2}, {"local restart test --execute yes", 2}, {"local restart test", 1},
	} {
		var out, diag bytes.Buffer
		if code := cli.Run(t.Context(), strings.Fields(tc.args), &out, &diag); code != tc.want || out.Len() != 0 || diag.Len() == 0 {
			t.Fatalf("%s: %d %q %q", tc.args, code, out.String(), diag.String())
		}
	}
}
