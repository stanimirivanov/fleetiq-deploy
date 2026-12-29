package restart

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"syscall"

	"github.com/stanimirivanov/deployment-primitives/durable"
)

const (
	routerFile       = "alertmanager.yml"
	analyticsJournal = "analytics-state.json"
	overlayFile      = "analytics/compose.yaml"
)

var overlayRefused = errors.New("overlay refused, check applied base, private overlay selection, project membership and original approval")
var overlayPending = errors.New("overlay unresolved, preserve records and observe with --recover and the original approval, investigate partial state without replay")

type overlayPlan struct {
	Action, Startup, Base, Previous string
	Selection                       overlaySelection
	Before                          membership
	Combined                        bool `json:",omitzero"`
}

func (p overlayPlan) token() string { b, _ := json.Marshal(p); return sum(b) }

type overlayRecord struct {
	Plan     overlayPlan
	Complete bool
	After    membership
}

func (u startup) saveOverlay(r overlayRecord) error {
	data, e := json.Marshal(r)
	if e != nil {
		return e
	}
	return durable.ReplaceLocked(u.instanceLock, u.overlayScope.group.journal, append([]byte(sum(data)), data...))
}

func (s *site) overlay(ctx context.Context, group overlayGroup, args ...string) ([]byte, error) {
	var files []string
	for _, file := range group.files {
		files = append(files, "--file", filepath.Join(s.root, "local", file))
	}
	return s.base(ctx, append(files, args...)...)
}

// The mounted file belongs to the operator. Even a preview must not read it.
func (s *site) routerIdentity() string {
	return s.mountedIdentity(routerFile, 65536)
}
func (s *site) mountedIdentity(name string, limit int64) string {
	info, e := os.Lstat(filepath.Join(s.dir, name))
	if e != nil || !info.Mode().IsRegular() || info.Size() == 0 || info.Size() > limit || info.Mode().Perm()&0022 != 0 {
		return ""
	}
	st := info.Sys().(*syscall.Stat_t)
	if st.Nlink != 1 || st.Uid != uint32(os.Geteuid()) || !routerReadable(st.Uid, st.Gid, info.Mode()) {
		return ""
	}
	return sum([]byte(fmt.Sprint(st.Dev, "/", st.Ino, "/", st.Ctim, "/", st.Size)))
}

func (s *site) overlayHashes(ctx context.Context, group overlayGroup) ([]string, error) {
	result := make([]string, len(group.services))
	for _, file := range group.files {
		if _, e := s.reviewed(file); e != nil {
			return result, e
		}
	}
	raw, e := s.overlay(ctx, group, "config", "--hash", "*")
	fields := strings.Fields(string(raw))
	if e != nil || len(fields) != 2*(3+len(result)) {
		return result, overlayRefused
	}
	for j := 0; j < len(fields); j += 2 {
		if i := slices.Index(group.services, fields[j]); i >= 0 {
			result[i] = fields[j+1]
		}
	}
	for _, v := range result {
		if !digest.MatchString(v) {
			return result, overlayRefused
		}
	}
	return result, nil
}

func (u startup) inspectOverlay(ctx context.Context, action string, group, prior overlayGroup, applied bool, selection overlaySelection) (overlayPlan, string, error) {
	var p overlayPlan
	prior.journal = group.journal
	scope := &overlayInspection{group: prior, membership: emptyMembership(len(prior.services)), applied: applied, overlaySelection: selection}
	u.overlayScope = scope
	a, e := u.appliedBase(ctx, forDown)
	if e != nil || a.Original.Resources[0] == "" {
		return p, "", overlayRefused
	}
	scope.base = a.Original.Resources
	p.Action, p.Startup = action, a.Plan.Token
	p.Combined = group.combined()
	target := a.Plan.Target
	var snap snapshot
	if overlayActions[action].up {
		missing := group
		if applied && group.combined() && !prior.combined() {
			missing = analyticsGroup
			if slices.Contains(prior.services, routerService) {
				missing = pipelineGroup
			}
		}
		if (!applied || group.combined() != prior.combined()) && !u.freeOverlayNames(ctx, target.Host, missing) {
			return p, "", overlayRefused
		}
		u.startupEvidence = &a
		snap, e = u.observe(ctx)
		if e != nil || !u.continuity(target) {
			return p, "", overlayRefused
		}
		if slices.Contains(group.services, listenerService) {
			p.Selection, e = u.pipelineSelection(a.Plan)
			if e != nil {
				return p, "", overlayRefused
			}
		}
		if slices.Contains(group.services, routerService) {
			var pin struct{ Images struct{ Alertmanager string } }
			if _, e = u.packaging(&pin); e != nil {
				return p, "", overlayRefused
			}
			ref := pin.Images.Alertmanager
			var images []object
			if !decode([]byte(u.dock(ctx, "--host", target.Host, "image", "inspect", ref)), &images) || len(images) != 1 || !imageID.MatchString(images[0].ID) {
				return p, "", overlayRefused
			}
			u.routerEnv(ref)
			p.Selection.Router, p.Selection.RouterID, p.Selection.Backend, p.Selection.File = ref, images[0].ID, a.Plan.Images.Backend, u.routerIdentity()
			if p.Selection.File == "" {
				return p, "", overlayRefused
			}
		}
		p.Selection.Hashes, e = u.overlayHashes(ctx, group)
		if e != nil || applied && !reflect.DeepEqual(group.subset(p.Selection, prior), selection) || scope.unready {
			return p, "", overlayRefused
		}
	} else {
		// Like down, stop uses the applied environment even if current settings
		// or the router file are no longer usable.
		snap, e = u.inspectBase(ctx, a.Plan.selection, a.Plan.PostgresID, stopping)
		if e != nil || snap.Identity != a.Original.Identity {
			return p, "", overlayRefused
		}
		p.Selection = selection
	}
	p.Base, p.Before = snap.token(), scope.membership
	if ctx.Err() != nil {
		return p, "", overlayRefused
	}
	return p, target.Host, nil
}

func (u startup) runOverlay(ctx context.Context, action, mode, token string, out io.Writer) error {
	var r overlayRecord
	target := overlayActions[action].group
	group, prior := target, target
	var raw []byte
	applied := false
	for _, candidate := range []overlayGroup{pipelineGroup, analyticsGroup} {
		data, e := durable.Read(u.instanceLock, candidate.journal, 16384)
		if errors.Is(e, os.ErrNotExist) {
			continue
		}
		if applied || e != nil || len(data) <= 64 || string(data[:64]) != sum(data[64:]) || json.Unmarshal(data[64:], &r, json.RejectUnknownMembers(true)) != nil {
			return overlayPending
		}
		raw, applied, prior = data, true, candidate
		if r.Plan.Combined {
			prior = combinedGroup
			prior.journal = candidate.journal
			if action != combinedUp && overlayActions[action].up {
				return overlayRefused
			}
			group = prior
		} else if target.combined() {
			group.journal = candidate.journal
		} else if candidate.journal != target.journal {
			return overlayRefused
		}
	}
	if !applied {
		state, e := classifyLifecycle(u.dir)
		if e != nil || state.full || !overlayActions[action].up {
			return overlayRefused
		}
	}
	if mode == "--recover" {
		if !applied || r.Plan.Action != action || r.Plan.token() != token {
			return overlayRefused
		}
		return u.finishOverlay(ctx, group, r, out)
	}
	if applied && !r.Complete {
		return overlayPending
	}
	p, host, e := u.inspectOverlay(ctx, action, group, prior, applied, r.Plan.Selection)
	if e != nil || applied && (p.Startup != r.Plan.Startup || !sameMembers(p.Before, r.After)) {
		return overlayRefused
	}
	p.Previous = sum(raw)
	up := overlayActions[action].up
	p.Before = group.expand(prior, p.Before)
	observe := true
	var ids []string
	for _, i := range group.indices(target) {
		ids = append(ids, p.Before.IDs[i])
		observe = observe && p.Before.Running[i] == up
	}
	effect := action
	if observe {
		effect = "observe " + action
	}
	if mode == "preview" {
		_, e = fmt.Fprintf(out, "%s %s on fleetiq-dev-%s target=%s base=%s retain database and certificates\npreview %s\n", effect, target.description(p.Selection), u.name, sum([]byte(host)), p.Base, p.token())
		return e
	}
	if p.token() != token {
		return overlayRefused
	}
	if observe {
		_, e = fmt.Fprintln(out, "Observed requested overlay state without dispatch")
		return e
	}
	again, _, e := u.inspectOverlay(ctx, action, group, prior, applied, r.Plan.Selection)
	if e != nil {
		return overlayRefused
	}
	again.Before = group.expand(prior, again.Before)
	again.Previous = p.Previous
	if !reflect.DeepEqual(again, p) || ctx.Err() != nil {
		return overlayRefused
	}
	r = overlayRecord{Plan: p}
	if u.saveOverlay(r) != nil {
		return overlayPending
	}
	if up {
		args := []string{"up", "--detach", "--wait", "--wait-timeout", "180", "--no-deps", "--no-build", "--pull", "never", "--no-recreate"}
		_, e = u.overlay(ctx, group, append(args, group.services...)...)
	} else {
		_, e = u.call(ctx, u.docker, nil, append([]string{"--host", host, "stop"}, ids...)...)
	}
	if e != nil {
		return overlayPending
	}
	return u.finishOverlay(ctx, group, r, out)
}

func sameMembers(a, b membership) bool {
	return slices.Equal(a.IDs, b.IDs) && a.Networks == b.Networks && a.Device == b.Device
}

func (u startup) finishOverlay(ctx context.Context, group overlayGroup, r overlayRecord, out io.Writer) error {
	p := r.Plan
	after, _, e := u.inspectOverlay(ctx, p.Action, group, group, true, p.Selection)
	m, b := after.Before, p.Before
	up := overlayActions[p.Action].up
	if e != nil || after.Startup != p.Startup || after.Base != p.Base || len(b.IDs) != len(m.IDs) || len(b.Starts) != len(m.Starts) || len(b.Running) != len(m.Running) {
		return overlayPending
	}
	for i, id := range b.Networks {
		if id != "" && id != m.Networks[i] {
			return overlayPending
		}
	}
	if b.Device != "" && b.Device != m.Device {
		return overlayPending
	}
	for i, service := range group.services {
		if b.IDs[i] != "" && b.IDs[i] != m.IDs[i] {
			return overlayPending
		}
		want := b.Running[i]
		if slices.Contains(overlayActions[p.Action].group.services, service) {
			want = up
		}
		if m.Running[i] != want {
			return overlayPending
		}
		if want && !b.Running[i] {
			if !m.Starts[i].After(b.Starts[i]) {
				return overlayPending
			}
		} else if !m.Starts[i].Equal(b.Starts[i]) {
			return overlayPending
		}
	}
	if r.Complete {
		if !reflect.DeepEqual(r.After, m) {
			return overlayPending
		}
	} else {
		r.After, r.Complete = m, true
		if u.saveOverlay(r) != nil {
			return overlayPending
		}
	}
	_, e = fmt.Fprintln(out, "Observed", p.Action, "with unchanged base. Data processing and delivery unverified.")
	return e
}

// A project label query cannot exclude a foreign network with the Compose
// name. Check both name spaces before allowing first creation.
func (s *site) freeOverlayNames(ctx context.Context, host string, group overlayGroup) bool {
	project := "fleetiq-dev-" + s.name
	for _, args := range [][]string{{"network", "ls", "--format", "{{.Name}}"}, {"container", "ls", "--all", "--format", "{{.Names}}"}} {
		raw, e := s.call(ctx, s.docker, nil, append([]string{"--host", host}, args...)...)
		if e != nil {
			return false
		}
		for _, name := range strings.Fields(string(raw)) {
			if strings.HasPrefix(name, project+"_") && slices.Contains(group.networks, strings.TrimPrefix(name, project+"_")) {
				return false
			}
			for _, service := range group.services {
				if strings.HasPrefix(name, project+"-"+service+"-") {
					return false
				}
			}
		}
	}
	return true
}

// The reviewed router runs as 10001:10001. Unix uses only the first
// matching permission class, even if a later class grants read access.
func routerReadable(uid, gid uint32, mode os.FileMode) bool {
	switch {
	case uid == 10001:
		return mode&0400 != 0
	case gid == 10001:
		return mode&0040 != 0
	default:
		return mode&0004 != 0
	}
}

func (s *site) routerEnv(router string) {
	s.env = append(s.env, "FLEETIQ_ALERTMANAGER_IMAGE="+router, "FLEETIQ_ALERTMANAGER_CONFIG_FILE="+filepath.Join(s.dir, routerFile))
}
