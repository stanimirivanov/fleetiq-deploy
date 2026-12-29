package restart

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/stanimirivanov/deployment-primitives/durable"
	"github.com/stanimirivanov/deployment-primitives/lock"
	"github.com/stanimirivanov/fleetiq-deploy/local"
)

const (
	upIntent = "up-intent"
	recipe   = "applied-compose.json"
	upResult = "up-result"
)

var upPending = errors.New("up unresolved: preserve the instance and recipe, observe with --recover and the original digest, investigate partial state without replay")
var upRefused = errors.New("up refused: check init, OIDC, build, local images, project vacancy, original target and retained down evidence")

type startup struct {
	builder
	instanceLock, localLock *lock.Handle
}
type startupPlan struct {
	Previous string `json:",omitzero"`
	selection
	Target                   dockerIdentity
	Build, PostgresID, Token string
	Recipe                   []byte
}

func withStartup(ctx context.Context, action, root, dir, name, mode, token string, out io.Writer) error {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Minute)
	defer cancel()
	var locks []*lock.Handle
	for _, path := range []string{root, root + "/.local", dir} {
		h, e := lock.Acquire(ctx, lock.Scope{Directory: path})
		if e != nil {
			return upRefused
		}
		defer h.Close()
		locks = append(locks, h)
	}
	s, e := openSite(root, dir, name)
	if e != nil {
		return upRefused
	}
	defer s.close()
	git, e := os.Open("/usr/bin/git")
	if e != nil {
		return upRefused
	}
	defer git.Close()
	u := startup{builder{s, sourceGit{git}}, locks[2], locks[1]}
	if action == "bootstrap" {
		return u.bootstrap(ctx, mode, token, out)
	}
	if !u.historyFor(action == "up" && mode != "--recover") {
		return upRefused
	}
	if action == "trust" && u.cycle > 0 {
		return trustRefused
	}
	if action == archivePrepare {
		return u.prepareArchive(ctx, mode, token, out)
	}
	if archiveAction(action) {
		return u.runArchiveWorker(ctx, action, mode, token, out)
	}
	if IsOverlay(action) {
		return u.runOverlay(ctx, action, mode, token, out)
	}
	if action == "down" {
		return u.down(ctx, mode, token, out)
	}
	if action == "trust" {
		return u.trust(ctx, mode, token, out)
	}
	return u.start(ctx, mode, token, out)
}

// The init receipt retains a second proof over only the immutable inputs.
// The original full proof remains necessary for recovery of unconfigured init.
func (u startup) initialized(target dockerIdentity) bool {
	if !u.owned(target) {
		return false
	}
	info, e := os.Lstat(u.dir + "/oidc-client-secret")
	return e == nil && info.Mode().Perm() == 0644
}
func (u startup) owned(target dockerIdentity) bool {
	root, e := directoryID(u.root)
	template, err := local.LocalBase().ReadFile("config.example.json")
	if e != nil || err != nil || u.parents(false) != nil {
		return false
	}
	_, plan, e := u.initIdentity(target, root, template)
	if e != nil {
		return false
	}
	receipt, err := durable.Read(u.instanceLock, initReceipt, 128)
	if err != nil || len(receipt) != 128 || !digest.Match(receipt[:64]) {
		return false
	}
	proof, e := fileProof(u.dir, plan+string(receipt[:64]), "owner.json", "database-password")
	if e != nil || !bytes.Equal(proof, receipt[64:]) {
		return false
	}
	info, e := os.Lstat(u.dir + "/database-password")
	return e == nil && info.Mode().Perm() == 0644
}

func (u startup) selectBase(ctx context.Context) (startupPlan, error) {
	var p startupPlan
	b, e := u.plan(ctx)
	if e != nil || !u.initialized(b.Target) || u.recoverBuild(ctx, u.localLock, b, io.Discard) != nil {
		return p, upRefused
	}
	p.Target, p.Build = b.Target, b.token()
	p.Previous = u.previous
	if !u.continuity(b.Target) {
		return p, upRefused
	}
	p.selection, e = u.inputs()
	if u.operatorConfig.OIDC.Authority != "" && p.Config.OIDC != u.operatorConfig.OIDC {
		return p, upRefused
	}
	if e != nil || p.Owner.Context != p.Target.Context || p.Owner.Daemon != p.Target.Daemon {
		return p, upRefused
	}
	var pg []object
	if !decode([]byte(u.dock(ctx, "--host", p.Target.Host, "image", "inspect", p.Lock.Images.Postgres)), &pg) || len(pg) != 1 || !imageID.MatchString(pg[0].ID) {
		return p, upRefused
	}
	p.PostgresID = pg[0].ID
	if u.cycle > 0 && (u.postgresID != p.PostgresID || u.images != p.Images || u.history.build != p.Build) {
		return p, upRefused
	}
	p.Applied, e = u.model(ctx, p.selection, p.Target.Host)
	if e != nil {
		return p, upRefused
	}
	p.Recipe, e = json.Marshal(p.Applied, json.Deterministic(true))
	if e != nil {
		return p, upRefused
	}
	data, e := json.Marshal(p, json.Deterministic(true))
	if e != nil || ctx.Err() != nil {
		return p, upRefused
	}
	p.Token = sum(data)
	return p, nil
}

func (u startup) state(p startupPlan, recovery bool, additional ...string) bool {
	entries, e := limitedEntries(u.dir, maxEntries)
	if e != nil {
		return false
	}
	expected := map[string]bool{"owner.json": true, "database-password": true, "config.json": true, "oidc-client-secret": true, initReceipt: true}
	expected[bootstrapInput] = true
	expected[routerFile] = true
	expected[pipelineFile] = true
	expected[archiveFile], expected[accessFile], expected[secretFile] = true, true, true
	if u.overlayScope != nil {
		expected[u.overlayScope.group.journal] = true
	}
	if u.operator != "" || u.submitting {
		expected[u.file(bootstrapIntent)] = true
	}
	if u.operator != "" {
		expected[u.file(bootstrapResult)] = true
	}
	for name := range u.archived {
		expected[name] = true
	}
	if u.cycle > 0 {
		expected[caFile] = true
	}
	if recovery {
		for name, want := range map[string][]byte{upIntent: []byte(p.Token), recipe: p.Recipe} {
			actual, e := durable.Read(u.instanceLock, u.file(name), 2<<20)
			if e != nil || !bytes.Equal(actual, want) {
				return false
			}
			expected[u.file(name)] = true
		}
		expected[u.file(upResult)] = true
		expected[u.file(appliedState)] = true
	}
	for _, name := range additional {
		expected[name] = true
	}
	for _, entry := range entries {
		if !expected[entry.Name()] {
			return false
		}
	}
	return true
}

func (u startup) start(ctx context.Context, mode, token string, out io.Writer) error {
	recoverOnly := mode == "--recover"
	p, e := u.selectBase(ctx)
	if e != nil || mode != "preview" && p.Token != token || !u.state(p, recoverOnly) {
		return upRefused
	}
	if !recoverOnly {
		if !u.vacant(ctx, p) {
			return upRefused
		}
		if mode == "preview" {
			if u.cycle > 0 {
				if _, e = fmt.Fprintf(out, "Reuse retained database and certificates after down %s with CA %s and verify HTTPS\n", u.previous, u.caHash); e != nil {
					return e
				}
			}
			_, e = fmt.Fprintf(out, "Create fleetiq-dev-%s owner %s on %s %q daemon %s\npostgres %s %s backend %s edge %s\napplication and internal database networks, database and certificates volumes, edge 127.0.0.1:%d OIDC issuer %q client %q authority %q\nSave applied recipe and wait for Docker health without pull, build or CA trust\npreview %s\n", u.name, p.Owner.ID, p.Target.Context, p.Target.Host, p.Target.Daemon, p.Lock.Images.Postgres, p.PostgresID, p.Images.Backend, p.Images.Edge, p.Config.Port, p.Config.OIDC.Issuer, p.Config.OIDC.Client, p.Config.OIDC.Authority, p.Token)
			return e
		}
		if durable.CreateOnce(u.instanceLock, u.file(upIntent), []byte(token)) != nil || durable.CreateOnce(u.instanceLock, u.file(recipe), p.Recipe) != nil {
			return upPending
		}
		again, e := u.selectBase(ctx)
		if e != nil || again.Token != token || !u.state(p, true) || !u.vacant(ctx, p) || ctx.Err() != nil {
			return upPending
		}
		if _, e = u.base(ctx, "up", "--detach", "--wait", "--wait-timeout", "180", "--no-build", "--pull", "never", "--no-recreate", "postgres", "backend", "edge"); e != nil {
			return upPending
		}
	}
	snap, e := u.inspectBase(ctx, p.selection, p.PostgresID, running)
	if e != nil || !u.accept(ctx, p, snap) {
		return upPending
	}
	again, e := u.selectBase(ctx)
	if e != nil || again.Token != token || !u.state(p, true) {
		return upPending
	}
	result := []byte(token + snap.token())
	previous, e := durable.Read(u.instanceLock, u.file(upResult), 128)
	if errors.Is(e, os.ErrNotExist) {
		if !u.verifyApplied(p, snap, true) {
			return upPending
		}
		e = durable.CreateOnce(u.instanceLock, u.file(upResult), result)
	} else if !bytes.Equal(previous, result) || !u.verifyApplied(p, snap, false) {
		return upPending
	}
	if e != nil {
		return upPending
	}
	if u.cycle > 0 {
		_, e = fmt.Fprintln(out, "observed healthy retained base and verified HTTPS", snap.Target, token)
		return e
	}
	_, e = fmt.Fprintln(out, "observed healthy base containers", snap.Target, token, "CA export and HTTPS verification pending")
	return e
}
