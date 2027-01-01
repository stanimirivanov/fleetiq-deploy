// Package release checks retained observations. It has no publication or live adapters.
package release

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"syscall"
	"time"

	schema "github.com/santhosh-tekuri/jsonschema/v6"
	data "github.com/stanimirivanov/fleetiq-deploy"
)

var refused = errors.New("invalid or incomplete selection")

func digest(b []byte) string { return fmt.Sprintf("sha256:%x", sha256.Sum256(b)) }

type bundle struct {
	root *os.Root
	ctx  context.Context
}

func (b bundle) open(name string, max int64) (*os.File, error) {
	if b.ctx.Err() != nil {
		return nil, refused
	}
	// Root.OpenFile resolves internal symlinks. Check the directory entry and
	// bind the opened descriptor to the same ordinary file.
	before, err := b.root.Lstat(name)
	if err != nil || !before.Mode().IsRegular() {
		return nil, refused
	}
	f, e := b.root.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if e != nil {
		return nil, refused
	}
	s, e := f.Stat()
	if e != nil || !os.SameFile(before, s) || !s.Mode().IsRegular() || s.Size() <= 0 || s.Size() > max {
		f.Close()
		return nil, refused
	}
	return f, nil
}

func (b bundle) read(name string, max int64) []byte {
	f, e := b.open(name, max)
	if e != nil {
		return nil
	}
	raw, e := io.ReadAll(io.LimitReader(f, max+1))
	if f.Close() != nil || e != nil || int64(len(raw)) > max {
		return nil
	}
	return raw
}

func contract(name string, raw []byte, dst any) bool {
	const base = "https://fleetiq.invalid/releases/"
	c := schema.NewCompiler()
	c.UseLoader(schema.SchemeURLLoader{})
	for _, n := range []string{"common", name} {
		file, e := data.Release().ReadFile("contracts/releases/" + n + ".json")
		var doc any
		if e != nil || json.Unmarshal(file, &doc) != nil || c.AddResource(base+n+".json", doc) != nil {
			return false
		}
	}
	s, e := c.Compile(base + name + ".json")
	var v any
	return e == nil &&
		json.Unmarshal(raw, &v) == nil &&
		s.Validate(v) == nil &&
		json.Unmarshal(raw, dst, json.RejectUnknownMembers(true)) == nil
}

type source struct {
	Repository string `json:"repository"`
	Revision   string `json:"revision"`
}
type phase struct {
	Name   string `json:"name"`
	Commit string `json:"commit"`
	Tree   string `json:"tree"`
}
type candidate struct {
	Format      string  `json:"format"`
	Release     string  `json:"release"`
	ID          string  `json:"releaseId"`
	Environment string  `json:"environment"`
	Cluster     string  `json:"clusterUid"`
	Current     *string `json:"expectedCurrent"`
	Phases      []phase `json:"phases"`
	Policy      struct {
		Mode      string    `json:"mode"`
		Execution string    `json:"execution"`
		Migration string    `json:"migration"`
		Backup    string    `json:"backup"`
		Created   time.Time `json:"created"`
		Expires   time.Time `json:"expires"`
	} `json:"policy"`
}
type selection struct {
	Reference   string `json:"reference"`
	Source      source `json:"source"`
	Publication struct {
		Run      int64  `json:"run"`
		Attempt  int64  `json:"attempt"`
		Artifact string `json:"artifactDigest"`
		Record   string `json:"recordDigest"`
	} `json:"publication"`
}
type input struct {
	Source source `json:"source"`
	Digest string `json:"digest"`
}
type release struct {
	Format     string               `json:"format"`
	ID         string               `json:"id"`
	Package    selection            `json:"package"`
	Images     map[string]selection `json:"images"`
	Inputs     map[string]*input    `json:"inputs"`
	Migrations []any                `json:"migrations"`
}

// Review is a separately pinned projection of the reviewer and receiver observations.
// Its digest must be obtained independently of the untrusted bundle.
type review struct {
	Product, Profile, Candidate, Commit, Cluster, TargetState string
	Current                                                   jsontext.Value
	Clean, Reviewed                                           bool
	MaxLifetimeSeconds                                        int64
	Observed, ValidUntil                                      time.Time
	Phases                                                    []phase
	Before, After                                             protection
	Files                                                     map[string]string
	Runs                                                      map[string]run
	HelmTypes                                                 jsontext.Value
}

var sha = regexp.MustCompile("^[0-9a-f]{40}$")

func (r review) accepts(c candidate, rel release, now time.Time) bool {
	p := c.Policy
	var current *string
	if len(r.Current) == 0 || json.Unmarshal(r.Current, &current) != nil {
		return false
	}
	if r.Product != "fleetiq" ||
		!r.Clean ||
		!r.Reviewed ||
		!sha.MatchString(r.Commit) ||
		c.Environment != "local" ||
		c.Cluster != r.Cluster ||
		c.ID != rel.ID ||
		!reflect.DeepEqual(current, c.Current) ||
		!reflect.DeepEqual(r.Phases, c.Phases) {
		return false
	}
	if r.MaxLifetimeSeconds <= 0 ||
		r.MaxLifetimeSeconds > 9223372036 ||
		p.Created.After(r.Observed) ||
		r.Observed.After(now) ||
		!now.Before(r.ValidUntil) ||
		r.ValidUntil.After(p.Expires) ||
		p.Expires.Sub(p.Created) > time.Duration(r.MaxLifetimeSeconds)*time.Second {
		return false
	}
	order := map[string]int{"maintenance": 1, "migration": 2, "activation": 3, "recovery": 4}
	seen := map[string]bool{}
	last := 0
	for _, ph := range c.Phases {
		if order[ph.Name] <= last || seen[ph.Commit] {
			return false
		}
		last = order[ph.Name]
		seen[ph.Name] = true
		seen[ph.Commit] = true
		if ph.Name == "activation" && (ph.Commit != r.Before.Revision || ph.Tree != r.Before.Tree) {
			return false
		}
	}
	if !seen["activation"] {
		return false
	}
	if p.Mode == "install" {
		if c.Current != nil || r.TargetState != "empty" {
			return false
		}
	} else if c.Current == nil || r.TargetState != "ready" || !seen["maintenance"] {
		return false
	}
	forward := p.Migration == "forward-only"
	if forward != seen["migration"] || forward != (p.Backup == "required") {
		return false
	}
	switch r.Profile {
	case "normal":
		return p.Execution == "guided" && rel.Inputs["workflowTemplate"] == nil
	case "scoped-database":
		return p.Execution == "workflow" && rel.Inputs["workflowTemplate"] != nil && forward && len(rel.Migrations) > 0
	}
	return false
}

func Verify(ctx context.Context, dir, pin string) ([]byte, error) {
	return verify(ctx, dir, pin, candidateReport)
}

type verifiedCandidate struct {
	review     review
	candidate  candidate
	release    release
	graph, pin string
}

// Keep the verified selection and its directory together until readback.
// In particular, never reopen the candidate by name for migration recovery.
func verify(ctx context.Context, dir, pin string, read func(bundle, verifiedCandidate) ([]byte, error)) ([]byte, error) {
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil || resolved != dir {
		return nil, refused
	}
	before, err := os.Lstat(dir)
	if err != nil || !before.IsDir() {
		return nil, refused
	}
	root, e := os.OpenRoot(dir)
	if e != nil {
		return nil, refused
	}
	defer root.Close()
	opened, err := root.Stat(".")
	if err != nil || !os.SameFile(before, opened) {
		return nil, refused
	}
	b := bundle{root, ctx}
	raw := b.read("review.json", 2<<20)
	var r review
	if digest(raw) != pin || json.Unmarshal(raw, &r, json.RejectUnknownMembers(true)) != nil {
		return nil, refused
	}
	cb := b.read("candidate.json", 1<<20)
	rb := b.read("release.json", 2<<20)
	var c candidate
	var rel release
	if digest(cb) != r.Candidate ||
		!contract("candidate", cb, &c) ||
		digest(rb) != c.Release ||
		!contract("release-bom", rb, &rel) ||
		!r.accepts(c, rel, time.Now()) {
		return nil, refused
	}
	for name, in := range rel.Inputs {
		if in != nil {
			raw := b.read(name, 16<<20)
			if name == "workflowTemplate" {
				expected, err := data.Reviewed().ReadFile("operations/workload-database/base/workflow.yaml")
				if err != nil || in.Source != rel.Package.Source || !bytes.Equal(raw, expected) {
					return nil, refused
				}
			}
			if len(raw) == 0 || digest(raw) != in.Digest {
				return nil, refused
			}
		}
	}
	graph, ok := b.sources(r)
	if !ok {
		return nil, errors.New("protected source evidence")
	}
	for role, s := range map[string]selection{"backend": rel.Images["backend"], "ux": rel.Images["ux"], "package": rel.Package} {
		if !b.publication(role, s, r, rel.Migrations) {
			return nil, errors.New(role + " publication evidence")
		}
	}
	if ctx.Err() != nil || !r.accepts(c, rel, time.Now()) {
		return nil, refused
	}
	return read(b, verifiedCandidate{r, c, rel, graph, pin})
}

func candidateReport(_ bundle, selection verifiedCandidate) ([]byte, error) {
	r, c, rel, graph, pin := selection.review, selection.candidate, selection.release, selection.graph, selection.pin
	return json.Marshal(map[string]any{"format": "fleetiq-candidate-readback.v1",
		"profile":       r.Profile,
		"review":        pin,
		"candidate":     r.Candidate,
		"commit":        r.Commit,
		"release":       c.Release,
		"releaseId":     c.ID,
		"phases":        c.Phases,
		"graphDigest":   graph,
		"ref":           r.Before.Ref,
		"package":       rel.Package.Reference,
		"backend":       rel.Images["backend"].Reference,
		"ux":            rel.Images["ux"].Reference,
		"expires":       r.ValidUntil,
		"outcome":       "offline-verified",
		"activation":    "not-performed",
		"liveAdmission": "not-performed",
		"publication":   "not-performed"}, json.Deterministic(true))
}
