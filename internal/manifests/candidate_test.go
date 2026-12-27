package manifests_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stanimirivanov/fleetiq-deploy/internal/manifests"
)

func TestCandidateAcquiresWholeSetBeforeAnyNativeOperation(t *testing.T) {
	acquired, executed := false, false
	cache := t.TempDir()
	acquire := func(_ context.Context, path string, entries []manifests.Input, maximum int64) (manifests.InputSet, error) {
		acquired = true
		if path != cache || len(entries) != 24 || maximum != 1<<30 {
			t.Fatal("wrong manifest input selection")
		}
		return nil, errors.New("private diagnostic marker")
	}
	execute := func(context.Context, manifests.Invocation) ([]byte, error) { executed = true; return nil, nil }
	evidence, err := manifests.CheckCandidate(context.Background(), cache, acquire, execute)
	if err == nil || !acquired || executed || evidence.Kubernetes != "" || err.Error() != "reviewed manifest input set unavailable" {
		t.Fatalf("invalid input refusal: %v", err)
	}
}

func TestCandidateRequiresBothSharedAdapters(t *testing.T) {
	called := false
	acquire := func(context.Context, string, []manifests.Input, int64) (manifests.InputSet, error) {
		called = true
		return nil, nil
	}
	_, err := manifests.CheckCandidate(context.Background(), t.TempDir(), acquire, nil)
	if !errors.Is(err, manifests.ErrIncomplete) || called {
		t.Fatal("partial shared implementation was activated")
	}
}
