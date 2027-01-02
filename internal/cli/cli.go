// Package cli owns the installed FleetIQ deployment command grammar.
package cli

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/stanimirivanov/fleetiq-deploy/internal/manifests"
	"github.com/stanimirivanov/fleetiq-deploy/internal/release"
	"github.com/stanimirivanov/fleetiq-deploy/internal/restart"
)

const help = `Usage: fleetiq-deploy verify manifests [--tools-dir ABSOLUTE_PATH]
       fleetiq-deploy local demo-init INSTANCE ABSOLUTE_COMPONENT [--check SHA256]
       fleetiq-deploy local sources|build [--execute SHA256 | --recover SHA256]
       fleetiq-deploy local init|up|trust|bootstrap|archive-prepare|archive-up|archive-stop|archive-restart|pipeline-analytics-up|pipeline-up|pipeline-stop|analytics-up|analytics-stop|restart|down INSTANCE [--execute SHA256 | --recover SHA256]
       fleetiq-deploy verify candidate ABSOLUTE_DIRECTORY REVIEW_SHA256
       fleetiq-deploy verify migration attended|unattended ABSOLUTE_DIRECTORY REVIEW_SHA256 INTENT_SHA256 OBSERVATIONS_SHA256
       fleetiq-deploy verify oci-bundle REVISION ABSOLUTE_MANIFEST_RECEIPT
       fleetiq-deploy verify oci-result ABSOLUTE_DIRECTORY REVIEW_SHA256

Verification is offline. Local commands preview unless explicitly authorized.
`

// Run dispatches the installed commands.
func Run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	switch {
	case len(args) >= 2 && args[0] == "local" && (args[1] == "restart" || args[1] == "init" || args[1] == "demo-init" || args[1] == "sources" || args[1] == "build" || args[1] == "up" || args[1] == "trust" || args[1] == "bootstrap" || restart.IsOverlay(args[1]) || args[1] == "down"):
		err := restart.Run(ctx, args[1], args[2:], stdout)
		if errors.Is(err, restart.ErrUsage) {
			fmt.Fprint(stderr, help)
			return 2
		}
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		return 0
	case len(args) == 0 || len(args) == 1 && args[0] == "--help":
		fmt.Fprint(stdout, help)
		return 0
	case len(args) >= 2 && args[0] == "verify" && (args[1] == "oci-bundle" || args[1] == "oci-result"):
		return pilot(args, stdout, stderr)
	case len(args) >= 2 && args[0] == "verify" && args[1] == "migration":
		if len(args) == 3 && args[2] == "--help" {
			fmt.Fprint(stdout, help)
			return 0
		}
		if len(args) != 7 || (args[2] != "attended" && args[2] != "unattended") ||
			!filepath.IsAbs(args[3]) || filepath.Clean(args[3]) != args[3] {
			fmt.Fprint(stderr, help)
			return 2
		}
		ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
		defer cancel()
		raw, proposed, err := release.Migration(ctx, args[2], args[3], args[4], args[5], args[6])
		if err != nil {
			fmt.Fprintln(stderr, "migration evidence incomplete")
			return 1
		}
		if !writeReport(stdout, stderr, append(raw, '\n')) {
			return 1
		}
		if !proposed {
			return 3
		}
		return 0
	case len(args) >= 2 && args[0] == "verify" && args[1] == "candidate":
		if len(args) == 3 && args[2] == "--help" {
			fmt.Fprint(stdout, help)
			return 0
		}
		if len(args) != 4 || !filepath.IsAbs(args[2]) || filepath.Clean(args[2]) != args[2] {
			fmt.Fprint(stderr, help)
			return 2
		}
		ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
		defer cancel()
		raw, e := release.Verify(ctx, args[2], args[3])
		if e != nil {
			fmt.Fprintln(stderr, "candidate verification incomplete", e)
			return 1
		}
		if !writeReport(stdout, stderr, append(raw, '\n')) {
			return 1
		}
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
	if !writeReport(stdout, stderr, append(raw, '\n')) {
		return 1
	}
	return 0
}

// Deliver a single complete report. Retrying a prefix could corrupt the capture.
func writeReport(stdout, stderr io.Writer, report []byte) bool {
	if n, err := stdout.Write(report); err != nil || n != len(report) {
		fmt.Fprintln(stderr, "verification output failed: discard output and recapture from original evidence only")
		return false
	}
	return true
}
