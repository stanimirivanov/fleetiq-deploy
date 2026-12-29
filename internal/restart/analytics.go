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
	return durable.ReplaceLocked(u.instanceLock, groupFor(r.Plan.Action).journal, append([]byte(sum(data)), data...))
}

func (s *site) overlay(ctx context.Context, file string, args ...string) ([]byte, error) {
	return s.base(ctx, append([]string{"--file", filepath.Join(s.root, "local", file)}, args...)...)
}

// The mounted file belongs to the operator. Even a preview must not read it.
func (s *site) routerIdentity() string {
	info, e := os.Lstat(filepath.Join(s.dir, routerFile))
	if e != nil || !info.Mode().IsRegular() || info.Size() == 0 || info.Size() > 65536 || info.Mode().Perm()&0022 != 0 {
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
	if _, e := s.reviewed(group.file); e != nil {
		return result, e
	}
	raw, e := s.overlay(ctx, group.file, "config", "--hash", "*")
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

func (u startup) inspectOverlay(ctx context.Context, action string, applied bool, selection overlaySelection) (overlayPlan, string, error) {
	var p overlayPlan
	group := groupFor(action)
	scope := &overlayInspection{group: group, membership: emptyMembership(len(group.services)), applied: applied, overlaySelection: selection}
	u.overlayScope = scope
	a, e := u.appliedBase(ctx, forDown)
	if e != nil || a.Original.Resources[0] == "" {
		return p, "", overlayRefused
	}
	scope.base = a.Original.Resources
	p.Action, p.Startup = action, a.Plan.Token
	target := a.Plan.Target
	var snap snapshot
	if strings.HasSuffix(action, "-up") {
		if !applied && !u.freeOverlayNames(ctx, target.Host, group) {
			return p, "", overlayRefused
		}
		u.startupEvidence = &a
		snap, e = u.observe(ctx)
		if e != nil || !u.continuity(target) {
			return p, "", overlayRefused
		}
		if group.pipeline {
			p.Selection, e = u.pipelineSelection(ctx, a.Plan)
			if e != nil {
				return p, "", overlayRefused
			}
		} else {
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
			hashes, e := u.overlayHashes(ctx, group)
			if e != nil {
				return p, "", e
			}
			p.Selection = overlaySelection{Router: ref, RouterID: images[0].ID, Backend: a.Plan.Images.Backend, File: u.routerIdentity(), Hashes: hashes}
			if p.Selection.File == "" {
				return p, "", overlayRefused
			}
		}
		if applied && !reflect.DeepEqual(p.Selection, selection) || scope.unready {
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
	group := groupFor(action)
	raw, e := durable.Read(u.instanceLock, group.journal, 16384)
	applied := !errors.Is(e, os.ErrNotExist)
	if applied {
		if e != nil || len(raw) <= 64 || string(raw[:64]) != sum(raw[64:]) || json.Unmarshal(raw[64:], &r, json.RejectUnknownMembers(true)) != nil {
			return overlayPending
		}
	} else {
		state, e := classifyLifecycle(u.dir)
		if e != nil || state.full || strings.HasSuffix(action, "-stop") {
			return overlayRefused
		}
	}
	if mode == "--recover" {
		if !applied || r.Plan.Action != action || r.Plan.token() != token {
			return overlayRefused
		}
		return u.finishOverlay(ctx, r, out)
	}
	if applied && !r.Complete {
		return overlayPending
	}
	p, host, e := u.inspectOverlay(ctx, action, applied, r.Plan.Selection)
	if e != nil || applied && (p.Startup != r.Plan.Startup || !sameMembers(p.Before, r.After)) {
		return overlayRefused
	}
	p.Previous = sum(raw)
	up := strings.HasSuffix(action, "-up")
	observe := applied && !slices.Contains(p.Before.Running, !up)
	effect := action
	if observe {
		effect = "observe " + action
	}
	if mode == "preview" {
		_, e = fmt.Fprintf(out, "%s %s on fleetiq-dev-%s target=%s base=%s retain database and certificates\npreview %s\n", effect, group.description(p.Selection), u.name, sum([]byte(host)), p.Base, p.token())
		return e
	}
	if p.token() != token {
		return overlayRefused
	}
	if observe {
		_, e = fmt.Fprintln(out, "Observed requested overlay state without dispatch")
		return e
	}
	again, _, e := u.inspectOverlay(ctx, action, applied, r.Plan.Selection)
	again.Previous = p.Previous
	if e != nil || !reflect.DeepEqual(again, p) || ctx.Err() != nil {
		return overlayRefused
	}
	r = overlayRecord{Plan: p}
	if u.saveOverlay(r) != nil {
		return overlayPending
	}
	if up {
		args := []string{"up", "--detach", "--wait", "--wait-timeout", "180", "--no-deps", "--no-build", "--pull", "never", "--no-recreate"}
		_, e = u.overlay(ctx, group.file, append(args, group.services...)...)
	} else {
		_, e = u.call(ctx, u.docker, nil, append([]string{"--host", host, "stop"}, p.Before.IDs[:]...)...)
	}
	if e != nil {
		return overlayPending
	}
	return u.finishOverlay(ctx, r, out)
}

func sameMembers(a, b membership) bool { return slices.Equal(a.IDs, b.IDs) && a.Networks == b.Networks }

func (u startup) finishOverlay(ctx context.Context, r overlayRecord, out io.Writer) error {
	p := r.Plan
	after, _, e := u.inspectOverlay(ctx, p.Action, true, p.Selection)
	m := after.Before
	up := strings.HasSuffix(p.Action, "-up")
	if e != nil || after.Startup != p.Startup || after.Base != p.Base || slices.Contains(m.Running, !up) || len(p.Before.IDs) > 0 && p.Before.IDs[0] != "" && !sameMembers(m, p.Before) {
		return overlayPending
	}
	if r.Complete {
		if !reflect.DeepEqual(r.After, m) {
			return overlayPending
		}
	} else {
		if len(p.Before.Starts) != len(p.Before.Running) || len(p.Before.Starts) != len(m.Starts) {
			return overlayPending
		}
		for i := range m.Starts {
			t := p.Before.Starts[i]
			if !up || p.Before.Running[i] {
				if !m.Starts[i].Equal(t) {
					return overlayPending
				}
			} else if !m.Starts[i].After(t) {
				return overlayPending
			}
		}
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

type overlayGroup struct {
	pipeline           bool
	journal, file      string
	services, networks []string
	roles              [][]string
}

func groupFor(action string) overlayGroup {
	if strings.HasPrefix(action, "pipeline-") {
		return overlayGroup{true, pipelineJournal, "pipeline/compose.yaml", []string{"projection-worker", "replay-worker", "semantic-worker", "tcp-ingestion"}, []string{"device-ingress"}, [][]string{{"database"}, {"database"}, {"database"}, {"database", "device-ingress"}}}
	}
	return overlayGroup{false, analyticsJournal, overlayFile, analyticsServices, []string{"notifications", "receiver-egress"}, [][]string{{"database"}, {"database", "notifications"}, {"notifications", "receiver-egress"}}}
}
func (g overlayGroup) description(sel overlaySelection) string {
	text := strings.Join(g.services, " ")
	if g.pipeline {
		text += " 127.0.0.1:" + sel.Port + " registered identifiers do not authenticate devices"
	}
	return text
}
func (s *site) routerEnv(router string) {
	s.env = append(s.env, "FLEETIQ_ALERTMANAGER_IMAGE="+router, "FLEETIQ_ALERTMANAGER_CONFIG_FILE="+filepath.Join(s.dir, routerFile))
}
