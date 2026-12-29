package restart

import (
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

	"github.com/stanimirivanov/deployment-primitives/durable"
)

const (
	routerFile       = "alertmanager.yml"
	analyticsJournal = "analytics-state.json"
	overlayFile      = "analytics/compose.yaml"
)

var analyticsRefused = errors.New("analytics refused, check applied base, private router selection, project membership and original approval")
var analyticsPending = errors.New("analytics unresolved, preserve records and observe with --recover and the original approval, investigate partial state without replay")

type analyticsPlan struct {
	Action, Startup, Base, Previous string
	Selection                       analyticsSelection
	Before                          membership
}

func (p analyticsPlan) token() string { b, _ := json.Marshal(p); return sum(b) }

type analyticsRecord struct {
	Plan     analyticsPlan
	Complete bool
	After    membership
}

func (u startup) saveAnalytics(r analyticsRecord) error {
	data, e := json.Marshal(r)
	if e != nil {
		return e
	}
	return durable.ReplaceLocked(u.instanceLock, analyticsJournal, append([]byte(sum(data)), data...))
}

func (s *site) overlay(ctx context.Context, args ...string) ([]byte, error) {
	return s.base(ctx, append([]string{"--file", filepath.Join(s.root, "local", overlayFile)}, args...)...)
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

func (s *site) overlayHashes(ctx context.Context, router string) ([3]string, error) {
	var result [3]string
	if _, e := s.reviewed(overlayFile); e != nil {
		return result, e
	}
	s.env = append(s.env, "FLEETIQ_ALERTMANAGER_IMAGE="+router, "FLEETIQ_ALERTMANAGER_CONFIG_FILE="+filepath.Join(s.dir, routerFile))
	raw, e := s.overlay(ctx, "config", "--hash", "*")
	fields := strings.Fields(string(raw))
	if e != nil || len(fields) != 12 {
		return result, analyticsRefused
	}
	for j := 0; j < len(fields); j += 2 {
		if i := slices.Index(analyticsServices[:], fields[j]); i >= 0 {
			result[i] = fields[j+1]
		}
	}
	for _, v := range result {
		if !digest.MatchString(v) {
			return result, analyticsRefused
		}
	}
	return result, nil
}

func (u startup) inspectAnalytics(ctx context.Context, action string, applied bool, selection analyticsSelection) (analyticsPlan, string, error) {
	var p analyticsPlan
	scope := &analyticsInspection{applied: applied, analyticsSelection: selection}
	u.analyticsScope = scope
	a, e := u.appliedBase(ctx, forDown)
	if e != nil || a.Original.Resources[0] == "" {
		return p, "", analyticsRefused
	}
	scope.base = a.Original.Resources
	p.Action, p.Startup = action, a.Plan.Token
	target := a.Plan.Target
	var snap snapshot
	if action == "analytics-up" {
		if !applied && !u.freeAnalyticsNames(ctx, target.Host) {
			return p, "", analyticsRefused
		}
		u.startupEvidence = &a
		snap, e = u.observe(ctx)
		if e != nil || !u.continuity(target) {
			return p, "", analyticsRefused
		}
		var pin struct{ Images struct{ Alertmanager string } }
		if _, e = u.packaging(&pin); e != nil {
			return p, "", analyticsRefused
		}
		ref := pin.Images.Alertmanager
		var images []object
		if !decode([]byte(u.dock(ctx, "--host", target.Host, "image", "inspect", ref)), &images) || len(images) != 1 || !imageID.MatchString(images[0].ID) {
			return p, "", analyticsRefused
		}
		hashes, e := u.overlayHashes(ctx, ref)
		if e != nil {
			return p, "", e
		}
		p.Selection = analyticsSelection{ref, images[0].ID, a.Plan.Images.Backend, u.routerIdentity(), hashes}
		if p.Selection.File == "" || applied && p.Selection != selection || scope.unready {
			return p, "", analyticsRefused
		}
	} else {
		// Like down, stop uses the applied environment even if current settings
		// or the router file are no longer usable.
		snap, e = u.inspectBase(ctx, a.Plan.selection, a.Plan.PostgresID, stopping)
		if e != nil || snap.Identity != a.Original.Identity {
			return p, "", analyticsRefused
		}
		p.Selection = selection
	}
	p.Base, p.Before = snap.token(), scope.membership
	if ctx.Err() != nil {
		return p, "", analyticsRefused
	}
	return p, target.Host, nil
}

func (u startup) analytics(ctx context.Context, action, mode, token string, out io.Writer) error {
	var r analyticsRecord
	raw, e := durable.Read(u.instanceLock, analyticsJournal, 16384)
	applied := !errors.Is(e, os.ErrNotExist)
	if applied {
		if e != nil || len(raw) <= 64 || string(raw[:64]) != sum(raw[64:]) || json.Unmarshal(raw[64:], &r, json.RejectUnknownMembers(true)) != nil {
			return analyticsPending
		}
	} else {
		state, e := classifyLifecycle(u.dir)
		if e != nil || state.full || action == "analytics-stop" {
			return analyticsRefused
		}
	}
	if mode == "--recover" {
		if !applied || r.Plan.Action != action || r.Plan.token() != token {
			return analyticsRefused
		}
		return u.finishAnalytics(ctx, r, out)
	}
	if applied && !r.Complete {
		return analyticsPending
	}
	p, host, e := u.inspectAnalytics(ctx, action, applied, r.Plan.Selection)
	if e != nil || applied && (p.Startup != r.Plan.Startup || !sameMembers(p.Before, r.After)) {
		return analyticsRefused
	}
	p.Previous = sum(raw)
	up := action == "analytics-up"
	observe := applied && p.Before.Running == [3]bool{up, up, up}
	effect := action
	if observe {
		effect = "observe " + action
	}
	if mode == "preview" {
		_, e = fmt.Fprintf(out, "%s analytics-worker notification-worker alertmanager on fleetiq-dev-%s target=%s base=%s retain database and certificates\npreview %s\n", effect, u.name, sum([]byte(host)), p.Base, p.token())
		return e
	}
	if p.token() != token {
		return analyticsRefused
	}
	if observe {
		_, e = fmt.Fprintln(out, "Observed requested analytics state without dispatch")
		return e
	}
	again, _, e := u.inspectAnalytics(ctx, action, applied, r.Plan.Selection)
	again.Previous = p.Previous
	if e != nil || again != p || ctx.Err() != nil {
		return analyticsRefused
	}
	r = analyticsRecord{Plan: p}
	if u.saveAnalytics(r) != nil {
		return analyticsPending
	}
	if up {
		_, e = u.overlay(ctx, "up", "--detach", "--wait", "--wait-timeout", "180", "--no-deps", "--no-build", "--pull", "never", "--no-recreate", analyticsServices[0], analyticsServices[1], analyticsServices[2])
	} else {
		_, e = u.call(ctx, u.docker, nil, append([]string{"--host", host, "stop"}, p.Before.IDs[:]...)...)
	}
	if e != nil {
		return analyticsPending
	}
	return u.finishAnalytics(ctx, r, out)
}

func sameMembers(a, b membership) bool { return a.IDs == b.IDs && a.Networks == b.Networks }

func (u startup) finishAnalytics(ctx context.Context, r analyticsRecord, out io.Writer) error {
	p := r.Plan
	after, _, e := u.inspectAnalytics(ctx, p.Action, true, p.Selection)
	m := after.Before
	up := p.Action == "analytics-up"
	if e != nil || after.Startup != p.Startup || after.Base != p.Base || m.Running != [3]bool{up, up, up} || p.Before.IDs[0] != "" && !sameMembers(m, p.Before) {
		return analyticsPending
	}
	if r.Complete {
		if r.After != m {
			return analyticsPending
		}
	} else {
		for i, t := range p.Before.Starts {
			if !up || p.Before.Running[i] {
				if !m.Starts[i].Equal(t) {
					return analyticsPending
				}
			} else if !m.Starts[i].After(t) {
				return analyticsPending
			}
		}
		r.After, r.Complete = m, true
		if u.saveAnalytics(r) != nil {
			return analyticsPending
		}
	}
	_, e = fmt.Fprintln(out, "Observed", p.Action, "with unchanged base. Queue progress and delivery unverified.")
	return e
}

// A project label query cannot exclude a foreign network with the Compose
// name. Check both name spaces before allowing first creation.
func (s *site) freeAnalyticsNames(ctx context.Context, host string) bool {
	project := "fleetiq-dev-" + s.name
	for _, args := range [][]string{{"network", "ls", "--format", "{{.Name}}"}, {"container", "ls", "--all", "--format", "{{.Names}}"}} {
		raw, e := s.call(ctx, s.docker, nil, append([]string{"--host", host}, args...)...)
		if e != nil {
			return false
		}
		for _, name := range strings.Fields(string(raw)) {
			if name == project+"_notifications" || name == project+"_receiver-egress" {
				return false
			}
			for _, service := range analyticsServices {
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
