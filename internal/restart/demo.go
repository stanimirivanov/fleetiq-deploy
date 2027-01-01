package restart

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/stanimirivanov/deployment-primitives/bounded"
	"github.com/stanimirivanov/deployment-primitives/lock"
	"github.com/stanimirivanov/fleetiq-deploy/local"
)

var demoRefused = errors.New("demo-init preflight refused; check private component, recovered local build, reviewed local simulator and input files, demo identity, Caddyfile, Compose files and effective model, vacant names, Docker target and preview")

// This digest authorizes no writes.
func demoPreflight(ctx context.Context, args []string, out io.Writer) error {
	if (len(args) != 2 && len(args) != 4) || !instance.MatchString(args[0]) || !filepath.IsAbs(args[1]) ||
		len(args) == 4 && (args[2] != "--check" || !digest.MatchString(args[3])) {
		return ErrUsage
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	root, e := os.Getwd()
	if e != nil || os.Geteuid() == 0 {
		return demoRefused
	}
	h, e := lock.Acquire(ctx, lock.Scope{Directory: root})
	if e != nil {
		return demoRefused
	}
	defer h.Close()
	localLock, e := lock.Acquire(ctx, lock.Scope{Directory: filepath.Join(root, ".local")})
	if e != nil {
		return demoRefused
	}
	defer localLock.Close()
	s, e := openSite(root, filepath.Join(root, ".local", "instances", args[0]), args[0])
	if e != nil {
		return demoRefused
	}
	defer s.close()
	parents, e := s.vacantDemo()
	if e != nil {
		return demoRefused
	}
	component, e := demoComponent(root, args[1])
	if e != nil {
		return demoRefused
	}
	template, e := local.LocalBase().ReadFile("config.example.json")
	if e != nil {
		return demoRefused
	}
	d, base, e := s.initPlan(ctx, template)
	if e != nil {
		return demoRefused
	}
	ref, id, lockHash, e := s.simulator(ctx, d.Host)
	if e != nil {
		return demoRefused
	}
	git, e := os.Open("/usr/bin/git")
	if e != nil {
		return demoRefused
	}
	defer git.Close()
	build := builder{s, sourceGit{git}}
	plan, e := build.plan(ctx)
	if e != nil || plan.Target != d {
		return demoRefused
	}
	im, result, e := build.recoveredInventory(ctx, localLock, plan)
	if e != nil {
		return demoRefused
	}
	inputs, e := s.demoFiles()
	if e != nil {
		return demoRefused
	}
	if s.verifyDemoModel(ctx, inputs, ref) != nil {
		return demoRefused
	}
	configHash, identitiesHash, e := inputs.simulator.reviewedHashes()
	if e != nil {
		return demoRefused
	}
	identityHash, edgeHash := sum(inputs.identity), sum(inputs.edge)
	compose := [3]string{sum(inputs.base), sum(inputs.pipeline), sum(inputs.demo)}
	b, e := json.Marshal([]any{"demo-inputs-v6", base, parents, component, lockHash, id, result, identityHash, edgeHash, compose, demoModelSHA, configHash, identitiesHash})
	token := sum(b)
	if e != nil || len(args) == 4 && args[3] != token {
		return demoRefused
	}
	_, e = fmt.Fprintf(out, "read-only demo-init preflight project fleetiq-dev-%s context %s host %q daemon %s simulator %s id %s backend %s edge %s packaging %s issuer %s browser %s callback %s identity %s caddy %s compose-base %s compose-pipeline %s compose-demo %s model %s simulator-config %s simulator-identities %s --check %s\n", s.name, d.Context, d.Host, sum([]byte(d.Daemon)), ref, id, im.Backend, im.Edge, im.Packaging, demoIssuer, demoBrowser, demoCallback, identityHash, edgeHash, compose[0], compose[1], compose[2], demoModelSHA, configHash, identitiesHash, token)
	return e
}

func (s *site) vacantDemo() ([3]string, error) {
	var ids [3]string
	for i, leaf := range []string{"", "instances", "demo-identities"} {
		path := filepath.Join(s.root, ".local", leaf)
		info, e := os.Lstat(path)
		if errors.Is(e, os.ErrNotExist) {
			continue
		}
		if e != nil || i > 0 && info.Mode() != os.ModeDir|0700 {
			return ids, demoRefused
		}
		ids[i], e = directoryID(path)
		if e != nil {
			return ids, demoRefused
		}
		if i > 0 {
			if _, e = os.Lstat(filepath.Join(path, s.name)); !errors.Is(e, os.ErrNotExist) {
				return ids, demoRefused
			}
		}
	}
	return ids, nil
}

func demoComponent(root, path string) (string, error) {
	real, e := filepath.EvalSymlinks(path)
	if e != nil || real != path || strings.HasPrefix(real, root+"/") {
		return "", demoRefused
	}
	before, e := os.Lstat(path)
	if e != nil || before.Mode() != 0600 {
		return "", demoRefused
	}
	f, e := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if e != nil {
		return "", demoRefused
	}
	defer f.Close()
	info, e := f.Stat()
	if e != nil || info.Mode() != 0600 || !os.SameFile(info, before) {
		return "", demoRefused
	}
	st := info.Sys().(*syscall.Stat_t)
	if st.Uid != uint32(os.Geteuid()) || st.Nlink != 1 {
		return "", demoRefused
	}
	data, e := bounded.Read(f, 8<<20)
	if e != nil || !bytes.HasPrefix(data, []byte("\x00asm\x0d\x00\x01\x00")) {
		return "", demoRefused
	}
	return fmt.Sprintf("%s/%d/%d/%s", sum([]byte(path)), st.Dev, st.Ino, sum(data)), nil
}
func (s *site) simulator(ctx context.Context, host string) (ref, id, lockHash string, err error) {
	raw, e := s.reviewed("artifacts.lock.json")
	var pins struct {
		Simulator struct{ Repository, Commit, SourceSHA256, Image string }
	}
	if e != nil || !decode(raw, &pins) {
		return "", "", "", demoRefused
	}
	pin := pins.Simulator
	manifest, ok := strings.CutPrefix(pin.Image, "ghcr.io/stanimirivanov/fleetiq-simulator@")
	if pin.Repository != "https://github.com/stanimirivanov/fleetiq-simulator" || !digest.MatchString(pin.SourceSHA256) || !sourceCommit.MatchString(pin.Commit) ||
		!ok || !imageID.MatchString(manifest) {
		return "", "", "", demoRefused
	}
	data, e := s.call(ctx, s.docker, nil, "--host", host, "image", "inspect", pin.Image)
	var images []struct {
		ID               string `json:"Id"`
		RepoDigests      []string
		Os, Architecture string
		Config           struct {
			User       string
			Entrypoint []string
			Labels     map[string]string
		}
	}
	if e != nil || json.Unmarshal(data, &images) != nil || len(images) != 1 {
		return "", "", "", demoRefused
	}
	im := images[0]
	labels := im.Config.Labels
	if !imageID.MatchString(im.ID) || !slices.Contains(im.RepoDigests, pin.Image) || im.Os != "linux" || im.Architecture != "amd64" ||
		im.Config.User != "65532:65532" || !slices.Equal(im.Config.Entrypoint, []string{"/usr/local/bin/node", "/app/dist/cli.js"}) ||
		labels["org.opencontainers.image.source"] != pin.Repository || labels["org.opencontainers.image.revision"] != pin.Commit ||
		labels["com.fleetiq.source.sha256"] != pin.SourceSHA256 || ctx.Err() != nil {
		return "", "", "", demoRefused
	}
	return pin.Image, im.ID, sum(raw), nil
}

const (
	demoIssuer   = "https://issuer.fleetiq.test:59443"
	demoBrowser  = "https://fleet.fleetiq.test:58443"
	demoCallback = demoBrowser + "/api/v1/auth/callback"
)

// The sole reviewed v1 document has one canonical encoding. Match it even
// when rebuilding the CLI, so embedding a new topology cannot authorize it.
func (s *site) demoTopology() (identity, edge []byte, err error) {
	const document = "schemaVersion: 1\nissuer: " + demoIssuer + "\nbrowser: " + demoBrowser + "\ncallback: " + demoCallback + "\n"
	identity, err = s.reviewed("demo/identity.yaml")
	if err != nil || string(identity) != document {
		return nil, nil, demoRefused
	}
	edge, err = s.reviewed("Caddyfile")
	if err != nil {
		return nil, nil, demoRefused
	}
	for _, edit := range [][2]string{
		{"https://localhost:8443", "https://fleet.fleetiq.test:8443"},
		{"tls internal", "tls /run/secrets/demo_tls_cert /run/secrets/demo_tls_key"},
	} {
		from := []byte(edit[0])
		if bytes.Count(edge, from) != 1 {
			return nil, nil, demoRefused
		}
		edge = bytes.Replace(edge, from, []byte(edit[1]), 1)
	}
	return identity, edge, nil
}

// Keep the reviewed bytes together in Compose merge order. A future creator
// must repeat this selection under both locks before its first write.
type demoFiles struct {
	identity, edge       []byte
	base, pipeline, demo []byte
	simulator            simulatorFiles
}

func (s *site) demoFiles() (demoFiles, error) {
	var files demoFiles
	var err error
	files.identity, files.edge, err = s.demoTopology()
	if err != nil {
		return demoFiles{}, err
	}
	files.base, err = s.reviewed("compose.yaml")
	if err != nil {
		return demoFiles{}, err
	}
	files.pipeline, err = s.reviewed("pipeline/compose.yaml")
	if err != nil {
		return demoFiles{}, err
	}
	files.demo, err = s.reviewed("demo/compose.yaml")
	if err != nil {
		return demoFiles{}, err
	}
	files.simulator = offlineSimulatorFiles()
	return files, nil
}
