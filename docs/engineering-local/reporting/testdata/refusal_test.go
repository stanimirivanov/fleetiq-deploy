package reporting_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stanimirivanov/fleetiq-deploy/internal/manifests"
)

// Use the first real expected refusal as the distinguishing invocation.
// Reissue it canceled. No negative fixture may earn credit for that result.
func TestH4(t *testing.T) {
	for _, fault := range []bool{true, false} {
		name := "restored"
		if fault {
			name = "canceled"
		}
		t.Run(name, func(t *testing.T) {
			refusals := 0
			injected := false
			run := func(ctx context.Context, call manifests.Invocation) ([]byte, error) {
				b, err := manifests.ExecuteNative(ctx, call)
				if err != nil && err.Error() == "native fixture refused" {
					refusals++
					if fault && !injected {
						canceled, cancel := context.WithCancel(ctx)
						cancel()
						out, stop := manifests.ExecuteNative(canceled, call)
						if out != nil || !errors.Is(stop, context.Canceled) {
							t.Fatal("cancellation unconfirmed")
						}
						injected = true
						t.Log("withheld refusal from", filepath.Base(call.Program))
						return out, stop
					}
				}
				return b, err
			}
			e, err := manifests.CheckCandidate(t.Context(), os.Getenv("FLEETIQ_MANIFEST_TOOLS"), manifests.AcquireNative, run)
			receipt, issue := e.Receipt()
			if fault && os.Getenv("H4_INJECT") == "1" {
				// Fault in the observer input only. Never publish a receipt.
				receipt = manifests.Document{"activation": "not-performed"}
			}
			if refusals == 0 {
				t.Fatal("no expected refusal observed")
			}
			t.Logf("expected refusals observed=%d", refusals)
			if fault {
				if !injected || err == nil || !errors.Is(issue, manifests.ErrIncomplete) || receipt != nil || len(e.States) != 0 {
					t.Fatal("incomplete decision or premature receipt")
				}
			} else if err != nil || issue != nil || receipt == nil || len(e.States) != 9 {
				t.Fatal("restoration did not complete")
			}
		})
	}
}
