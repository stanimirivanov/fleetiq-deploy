package restart

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"time"

	"github.com/stanimirivanov/deployment-primitives/durable"
	"github.com/stanimirivanov/deployment-primitives/lock"
	"github.com/stanimirivanov/deployment-primitives/process"
)

var initStage = regexp.MustCompile(`^\.init-[0-9]+$`)
var buildRefused = errors.New("build refused: check reviewed sources, packaging, Docker selection, restart state and vacant inventory")

type buildPlan struct {
	Sources   sourceReceipt
	Packaging string
	Target    dockerIdentity
	Inputs    struct {
		Images struct{ Rust, Runtime, Node, Edge string }
		Tools  struct{ PNPM string }
	}
}

func (p buildPlan) token() string {
	b, e := json.Marshal(p)
	if e != nil {
		return ""
	}
	return sum(b)
}

type builder struct {
	*site
	git sourceGit
}

func (b builder) plan(ctx context.Context) (buildPlan, error) {
	var p buildPlan
	selection, e := b.git.inspect(ctx, b.root)
	if e != nil {
		return p, buildRefused
	}
	p.Sources, e = b.git.observeSources(ctx, selection)
	if e != nil {
		return p, buildRefused
	}
	p.Packaging, e = b.packaging(&p.Inputs)
	if e != nil {
		return p, buildRefused
	}
	p.Target, e = b.dockerTarget(ctx, "")
	if e != nil || p.token() == "" {
		return p, buildRefused
	}
	return p, nil
}

func build(ctx context.Context, args []string, out io.Writer) error {
	if len(args) != 0 && (len(args) != 2 || (args[0] != "--execute" && args[0] != "--recover") || !digest.MatchString(args[1])) {
		return ErrUsage
	}
	ctx, cancel := context.WithTimeout(ctx, 150*time.Minute)
	defer cancel()
	root, e := os.Getwd()
	if e != nil {
		return buildRefused
	}
	checkout, e := lock.Acquire(ctx, lock.Scope{Directory: root})
	if e != nil {
		return buildRefused
	}
	defer checkout.Close()
	dir := root + "/.local"
	h, e := lock.Acquire(ctx, lock.Scope{Directory: dir})
	if e != nil {
		return buildRefused
	}
	defer h.Close()
	git, e := os.Open("/usr/bin/git")
	if e != nil {
		return buildRefused
	}
	defer git.Close()
	s, e := openDocker(root, dir, "")
	if e != nil {
		return buildRefused
	}
	defer s.docker.Close()
	if s.parents(false) != nil {
		return buildRefused
	}
	instances := dir + "/instances"
	entries, e := limitedEntries(instances, 128)
	if e != nil && !os.IsNotExist(e) {
		return buildRefused
	}
	for _, entry := range entries {
		// An interrupted init can leave private staging beside a valid instance.
		// Lock it and fence restart records without adopting its contents.
		info, err := entry.Info()
		if err != nil || !info.IsDir() || info.Mode().Perm() != 0700 || (!instance.MatchString(entry.Name()) && !initStage.MatchString(entry.Name())) {
			return buildRefused
		}
		if _, e := directoryID(instances + "/" + entry.Name()); e != nil {
			return buildRefused
		}
		l, e := lock.Acquire(ctx, lock.Scope{Directory: instances + "/" + entry.Name()})
		if e != nil {
			return buildRefused
		}
		defer l.Close()
		state, err := classifyLifecycle(instances + "/" + entry.Name())
		if err != nil || state.startup || state.restart {
			return buildRefused
		}
	}
	b := builder{s, sourceGit{git}}
	p, e := b.plan(ctx)
	if e != nil {
		return buildRefused
	}
	if len(args) > 0 && args[1] != p.token() {
		return buildRefused
	}
	if len(args) > 0 && args[0] == "--recover" {
		return b.recoverBuild(ctx, h, p, out)
	}
	if !b.vacant() {
		return buildRefused
	}
	if len(args) > 0 {
		return b.execute(ctx, h, p, out)
	}
	_, e = fmt.Fprintf(out, "Load untagged backend and edge on %s %q daemon %s and create %q\nSources %s %s\nBases %v pnpm %s\nPackaging %s\npreview %s\n", p.Target.Context, p.Target.Host, p.Target.Daemon, dir+"/images.json", p.Sources.Plan.Pins[0].Commit, p.Sources.Plan.Pins[1].Commit, p.Inputs.Images, p.Inputs.Tools.PNPM, p.Packaging, p.token())
	return e
}

const (
	intentFile    = "build-intent"
	resultFile    = "build-result"
	inventoryFile = "images.json"
)

var buildInterrupted = errors.New("build incomplete: preserve .local and local images, observe with --recover and original digest, investigate partial state without replay")

func (b builder) vacant() bool {
	for _, file := range []string{intentFile, resultFile, inventoryFile} {
		if _, e := os.Lstat(b.dir + "/" + file); !os.IsNotExist(e) {
			return false
		}
	}
	return true
}

func (b builder) unchanged(ctx context.Context, p buildPlan) bool {
	current, e := b.plan(ctx)
	return e == nil && current == p && ctx.Err() == nil
}

func (b builder) execute(ctx context.Context, h *lock.Handle, p buildPlan, out io.Writer) error {
	if !b.unchanged(ctx, p) || !b.vacant() {
		return buildRefused
	}
	if durable.CreateOnce(h, intentFile, []byte(p.token())) != nil {
		return buildInterrupted
	}
	im := inventory{Packaging: p.Packaging}
	for i, dst := range []*string{&im.Backend, &im.Edge} {
		if !b.unchanged(ctx, p) {
			return buildInterrupted
		}
		ref, e := b.loadImage(ctx, p, i)
		if e != nil || !b.inspectImage(ctx, p, i, ref) {
			return buildInterrupted
		}
		*dst = ref
	}
	data, e := json.Marshal(im)
	if e != nil || !b.observePair(ctx, p, im) || durable.CreateOnce(h, resultFile, []byte(buildResult(p, data))) != nil || durable.CreateOnce(h, inventoryFile, data) != nil {
		return buildInterrupted
	}
	_, e = fmt.Fprintln(out, "built reviewed images", im.Backend, im.Edge, p.token())
	return e
}

func buildResult(p buildPlan, data []byte) string { return sum(append([]byte(p.token()), data...)) }

func (b builder) recoverBuild(ctx context.Context, h *lock.Handle, p buildPlan, out io.Writer) error {
	im, _, e := b.recoveredInventory(ctx, h, p)
	if e != nil {
		return e
	}
	_, e = fmt.Fprintln(out, "recovered reviewed images", im.Backend, im.Edge, p.token())
	return e
}

// Return the verified result digest alongside the pair so callers can bind
// the exact inventory bytes without reopening the file.
func (b builder) recoveredInventory(ctx context.Context, h *lock.Handle, p buildPlan) (inventory, string, error) {
	intent, e := durable.Read(h, intentFile, 64)
	if e != nil || string(intent) != p.token() {
		return inventory{}, "", buildInterrupted
	}
	result, e := durable.Read(h, resultFile, 64)
	if e != nil {
		return inventory{}, "", buildInterrupted
	}
	data, e := durable.Read(h, inventoryFile, 1024)
	var im inventory
	if e != nil || string(result) != buildResult(p, data) || json.Unmarshal(data, &im, json.RejectUnknownMembers(true)) != nil || !b.observePair(ctx, p, im) {
		return inventory{}, "", buildInterrupted
	}
	return im, string(result), nil
}

func (b builder) observePair(ctx context.Context, p buildPlan, im inventory) bool {
	return im.Packaging == p.Packaging && im.Backend != im.Edge && b.inspectImage(ctx, p, 0, im.Backend) && b.inspectImage(ctx, p, 1, im.Edge) && b.unchanged(ctx, p)
}

func (b builder) inspectImage(ctx context.Context, p buildPlan, i int, ref string) bool {
	if !imageID.MatchString(ref) {
		return false
	}
	var images []object
	raw := b.dock(ctx, "--host", p.Target.Host, "image", "inspect", ref)
	pin := p.Sources.Plan.Pins[i]
	return decode([]byte(raw), &images) && len(images) == 1 && images[0].reviewedImage(ref, source(pin), p.Packaging)
}

// Use an empty Docker configuration per build. Never forward the source
// environment, registry credentials, selected builder or caller proxy settings.
func (b builder) loadImage(ctx context.Context, p buildPlan, i int) (string, error) {
	home, e := os.MkdirTemp(b.dir, ".build-")
	if e != nil {
		return "", e
	}
	metadata := home + "/metadata.json"
	pin := p.Sources.Plan.Pins[i]
	images := p.Inputs.Images
	role := []string{"backend", "edge"}[i]
	args := []string{b.docker.Name(), "--host", p.Target.Host, "buildx", "build", "--builder", "default", "--load", "--quiet", "--metadata-file", metadata, "--file", "local/images/" + role + ".Dockerfile"}
	if i == 0 {
		args = append(args, "--build-arg", "RUST_IMAGE="+images.Rust, "--build-arg", "RUNTIME_IMAGE="+images.Runtime)
	} else {
		args = append(args, "--build-arg", "NODE_IMAGE="+images.Node, "--build-arg", "EDGE_IMAGE="+images.Edge, "--build-arg", "PNPM_VERSION="+p.Inputs.Tools.PNPM)
	}
	args = append(args, "--label", "org.opencontainers.image.revision="+pin.Commit, "--label", "org.opencontainers.image.source="+pin.Repository, "--label", "com.fleetiq.deploy.packaging="+p.Packaging, ".local/sources/"+roles[i])
	env := []string{"PATH=/usr/bin:/bin", "HOME=" + home, "DOCKER_CONFIG=" + home + "/.docker", "DOCKER_HOST=" + p.Target.Host, "BUILDX_GIT_INFO=false"}
	spec := process.Spec{Executable: b.docker, MaxStdout: 1 << 20, MaxStderr: 4 << 20, Timeout: time.Hour, Cleanup: 2 * time.Second}
	_, e = process.Run(ctx, spec.WithInvocation(args, b.root, env, nil))
	data, _ := read(metadata)
	var m struct {
		ID string `json:"containerimage.config.digest"`
	}
	if os.RemoveAll(home) != nil || e != nil || json.Unmarshal(data, &m) != nil || !imageID.MatchString(m.ID) {
		return "", buildInterrupted
	}
	return m.ID, nil
}
