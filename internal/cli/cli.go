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

Verify reviewed manifests offline. No activation is performed.
`

// Run emits the complete offline receipt only after verification and cleanup.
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
	if err != nil {
		fmt.Fprintln(stderr, "manifest verification incomplete", err)
		return 1
	}
	receipt, err := evidence.Receipt()
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	raw, err := json.Marshal(receipt, json.Deterministic(true))
	if err != nil {
		fmt.Fprintln(stderr, "manifest receipt encoding failed")
		return 1
	}
	if n, err := stdout.Write(append(raw, '\n')); err != nil || n != len(raw)+1 {
		fmt.Fprintln(stderr, "manifest receipt write failed")
		return 1
	}
	return 0
}
