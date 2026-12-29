// Package cli owns the installed FleetIQ deployment command grammar.
package cli

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/stanimirivanov/fleetiq-deploy/internal/manifests"
)

const help = `Usage: fleetiq-deploy verify manifests [--tools-dir ABSOLUTE_PATH]

Offline manifest qualification candidate. Full verification is unavailable
until every product gate is qualified.
`

// Run adapts the installed entry point to the manifest qualification gate. Until
// the remaining product checks are complete, the command
// refuses rather than producing a misleading successful receipt.
func Run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	switch {
	case len(args) == 0 || len(args) == 1 && args[0] == "--help":
		fmt.Fprint(stdout, help)
		return 0
	case len(args) < 2 || args[0] != "verify" || args[1] != "manifests":
		fmt.Fprintln(stderr, "usage: fleetiq-deploy verify manifests [--tools-dir ABSOLUTE_PATH]")
		return 2
	}
	switch {
	case len(args) == 3 && args[2] == "--help":
		fmt.Fprint(stdout, help)
		return 0
	case len(args) == 2:
	case len(args) == 4 && args[2] == "--tools-dir" && filepath.IsAbs(args[3]) && filepath.Clean(args[3]) == args[3]:
	default:
		fmt.Fprintln(stderr, "invalid manifest verification arguments")
		return 2
	}
	cache := ""
	if len(args) == 4 {
		cache = args[3]
	} else {
		if executable, err := os.Executable(); err == nil {
			cache = filepath.Join(filepath.Dir(executable), "manifest-tools")
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	evidence, err := manifests.CheckCandidate(ctx, cache, manifests.AcquireNative, manifests.ExecuteNative)
	if len(evidence.States) > 0 {
		if raw, encodeErr := json.Marshal(evidence, json.Deterministic(true)); encodeErr == nil {
			fmt.Fprintf(stderr, "partial offline measurements %s\n", raw)
		}
	}
	if err != nil {
		if err == manifests.ErrIncomplete {
			fmt.Fprintln(stderr, err)
		} else {
			fmt.Fprintln(stderr, "manifest verification incomplete", err)
		}
		return 1
	}
	fmt.Fprintln(stderr, "manifest verification incomplete: full gate unavailable")
	return 1
}
