package manifests

import (
	"context"
	"errors"
	"path/filepath"
	"runtime"

	manifestdata "github.com/stanimirivanov/fleetiq-deploy"
	manifestlock "github.com/stanimirivanov/fleetiq-deploy/tools/manifests"
)

const AggregateInputBytes int64 = 1 << 30

var ErrIncomplete = errors.New("manifest verification incomplete")

type InputSet interface {
	VerifiedInputs
	Close() error
}

// AcquireInputs is the D1 adapter boundary. The root is an explicitly selected
// local cache and the entries come from the embedded reviewed declaration.
type AcquireInputs func(context.Context, string, []Input, int64) (InputSet, error)

type PreviewMeasurement struct {
	PreviewState
	Resources int `json:"resources"`
	Schemas   int `json:"schemas"`
}

// CandidateEvidence records only the ported offline sensors. It cannot be used
// as the complete manifest-gate receipt while product checks remain pending.
type CandidateEvidence struct {
	Tools             map[string]string    `json:"tools"`
	FixtureSchemas    map[string]int       `json:"fixtureSchemas"`
	ProjectionSchemas map[string]int       `json:"projectionSchemas"`
	NetworkSchemas    int                  `json:"networkSchemas"`
	ArgoSchemas       int                  `json:"argoSchemas"`
	ScopedSchemas     []int                `json:"scopedSchemas"`
	WorkflowSchemas   int                  `json:"workflowSchemas"`
	OperationSchemas  int                  `json:"operationSchemas"`
	DemoData          map[string]int       `json:"demoData"`
	Workers           map[string]int       `json:"minimalDemoWorkers"`
	Kubernetes        string               `json:"kubernetes"`
	Bootstrap         BootstrapReceipt     `json:"bootstrap"`
	States            []PreviewMeasurement `json:"states"`
	Activation        string               `json:"activation"`
}

// CheckCandidate runs the available Go qualification path. Missing shared
// adapters and missing owner-policy coverage are hard failures. The same call
// graph will own the full gate once all of its checks have been ported.
func CheckCandidate(ctx context.Context, cache string, acquire AcquireInputs, execute Executor) (evidence CandidateEvidence, err error) {
	lock, err := ParseLock([]byte(manifestlock.Reviewed()))
	if err != nil {
		return evidence, err
	}
	entries, err := lock.Inputs(runtime.GOOS, runtime.GOARCH)
	if err != nil {
		return evidence, err
	}
	if acquire == nil || execute == nil {
		return evidence, errors.Join(ErrIncomplete, errors.New("shared input and process integration pending"))
	}
	if !filepath.IsAbs(cache) || filepath.Clean(cache) != cache {
		return evidence, errors.New("an absolute local manifest cache is required")
	}
	set, err := acquire(ctx, cache, entries, AggregateInputBytes)
	if err != nil || set == nil {
		return evidence, errors.New("reviewed manifest input set unavailable")
	}
	defer func() {
		if set.Close() != nil {
			evidence = CandidateEvidence{}
			err = errors.Join(err, errors.New("verified input cleanup failed"))
		}
	}()
	tools, err := OpenToolset(ctx, lock, set, execute)
	if err != nil {
		return evidence, err
	}
	defer func() {
		if tools.Close() != nil {
			evidence = CandidateEvidence{}
			err = errors.Join(err, errors.New("manifest tool cleanup failed"))
		}
	}()
	renderer := NewRenderer(tools, manifestdata.Reviewed(), lock.KubernetesVersion())
	bootstrap, err := renderer.CheckBootstrap(ctx)
	if err != nil {
		return evidence, err
	}
	result := CandidateEvidence{Kubernetes: lock.KubernetesVersion(), Bootstrap: bootstrap, Activation: "not-performed"}
	result.Tools = map[string]string{}
	for name, tool := range lock.declaration.Tools {
		result.Tools[name] = tool.Version
	}
	qualifiedEdge, err := readQualifiedEdge(manifestdata.Reviewed())
	if err != nil {
		return evidence, err
	}
	for _, state := range PreviewStates() {
		resources, err := renderer.RenderPreview(ctx, state)
		if err != nil {
			return evidence, err
		}
		count, err := renderer.ValidateSchemas(ctx, resources)
		if err != nil {
			return evidence, err
		}
		if err := BasePreviewPolicy(resources, state, qualifiedEdge); err != nil {
			return evidence, err
		}
		result.States = append(result.States, PreviewMeasurement{PreviewState: state, Resources: len(resources), Schemas: count})
	}
	if err := renderer.checkSpecialists(ctx, &result); err != nil {
		return evidence, err
	}
	return result, ErrIncomplete
}
