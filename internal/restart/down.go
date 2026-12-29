package restart

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/stanimirivanov/deployment-primitives/durable"
)

const appliedState = "up-applied.json"
const downIntent = "down-intent"

var downRefused = errors.New("retained down refused, check completed startup evidence, original base ownership, overlays and pending actions")
var downPending = errors.New("down recorded, preserve the instance and observe with down --recover and the original digest without replay")

// Keep the preimages of both startup digests so broken current settings
// never participate in reconstructing the applied selection.
type appliedBase struct {
	Plan     startupPlan
	Original snapshot
}

func (u startup) verifyApplied(p startupPlan, s snapshot, create bool) bool {
	raw, e := json.Marshal(appliedBase{p, s}, json.Deterministic(true))
	if e != nil || len(raw) > 8<<20 {
		return false
	}
	prior, e := durable.Read(u.instanceLock, u.file(appliedState), 8<<20)
	if create && errors.Is(e, os.ErrNotExist) {
		return durable.CreateOnce(u.instanceLock, u.file(appliedState), raw) == nil
	}
	return e == nil && bytes.Equal(prior, raw)
}

type evidenceUse int

const (
	forRestart evidenceUse = iota
	forDown
	forDownRecovery
)

func (u startup) appliedBase(ctx context.Context, use evidenceUse) (appliedBase, error) {
	var a appliedBase
	raw, e := durable.Read(u.instanceLock, u.file(appliedState), 8<<20)
	if e != nil || json.Unmarshal(raw, &a, json.RejectUnknownMembers(true)) != nil {
		return a, downRefused
	}
	p := a.Plan
	token := p.Token
	p.Token = ""
	data, e := json.Marshal(p, json.Deterministic(true))
	if e != nil || sum(data) != token || p.Previous != u.previous {
		return a, downRefused
	}
	p.Token = token
	result, e := durable.Read(u.instanceLock, u.file(upResult), 128)
	if e != nil || string(result) != token+a.Original.token() {
		return a, downRefused
	}
	extra := []string{caFile, u.file(journal)}
	if use == forDownRecovery {
		extra = append(extra, u.file(downIntent), u.file(downResult))
	}
	if !u.state(p, true, extra...) {
		return a, downRefused
	}
	// Restart validates the journal in operate, including its pending recovery path.
	if raw, e := durable.Read(u.instanceLock, u.file(journal), 4096); use != forRestart && !errors.Is(e, os.ErrNotExist) {
		var r record
		if e != nil || json.Unmarshal(raw, &r, json.RejectUnknownMembers(true)) != nil || !r.Complete || !digest.MatchString(r.Before.Identity) {
			return a, downRefused
		}
	}
	target, e := u.dockerTarget(ctx, p.Owner.Context)
	if e != nil || target != p.Target || !u.owned(target) {
		return a, downRefused
	}
	var current owner
	body, _ := read(u.dir + "/owner.json")
	if json.Unmarshal(body, &current, json.RejectUnknownMembers(true)) != nil || current != p.Owner {
		return a, downRefused
	}
	if _, e := u.reviewed("compose.yaml"); e != nil {
		return a, downRefused
	}
	return a, nil
}

func volumeProof(r object) string {
	data, _ := json.Marshal([]string{r.Name, r.ID, r.CreatedAt, r.Mountpoint, r.Driver})
	return sum(data)
}

type removal struct {
	CA                                          string `json:",omitzero"`
	Startup, Original, Observed, Volumes, Owner string
	Target                                      dockerIdentity
}

func (u startup) exportDigest() (string, error) {
	data, e := durable.Read(u.instanceLock, caFile, 64<<10)
	if errors.Is(e, os.ErrNotExist) {
		return "", nil
	}
	return sum(data), e
}

func (u startup) removal(ctx context.Context) (removal, error) {
	a, e := u.appliedBase(ctx, forDown)
	if e != nil {
		return removal{}, e
	}
	p := a.Plan
	s, e := u.inspectBase(ctx, p.selection, p.PostgresID, stopping)
	if e != nil || s.Identity != a.Original.Identity || s.Target != a.Original.Target {
		return removal{}, downRefused
	}
	ca, err := u.exportDigest()
	if err != nil {
		return removal{}, downRefused
	}
	return removal{ca, p.Token, a.Original.token(), s.token(), s.Volumes, p.Owner.ID, p.Target}, nil
}

func (u startup) down(ctx context.Context, mode, token string, out io.Writer) error {
	if mode != "--recover" {
		if _, err := os.Lstat(u.dir + "/" + u.file(downIntent)); !errors.Is(err, os.ErrNotExist) {
			return downPending
		}
		r, e := u.removal(ctx)
		if e != nil {
			return e
		}
		raw, e := json.Marshal(r)
		if e != nil {
			return downRefused
		}
		if mode == "preview" {
			_, e = fmt.Fprintf(out, "Remove fleetiq-dev-%s owner %s on %s %q daemon %s postgres backend edge and both base networks using applied startup %s\nRetain database and certificates volumes\npreview %s\n", u.name, r.Owner, r.Target.Context, r.Target.Host, r.Target.Daemon, r.Startup, sum(raw))
			return e
		}
		if token != sum(raw) {
			return downRefused
		}
		again, e := u.removal(ctx)
		if e != nil || again != r || ctx.Err() != nil {
			return downRefused
		}
		if durable.CreateOnce(u.instanceLock, u.file(downIntent), raw) != nil {
			return downPending
		}
		if _, e = u.base(ctx, "down"); e != nil {
			return downPending
		}
	}
	a, e := u.appliedBase(ctx, forDownRecovery)
	if e != nil {
		return downPending
	}
	raw, e := durable.Read(u.instanceLock, u.file(downIntent), 4096)
	var r removal
	if e != nil || sum(raw) != token || json.Unmarshal(raw, &r, json.RejectUnknownMembers(true)) != nil || r.Startup != a.Plan.Token || r.Original != a.Original.token() || !u.retained(ctx, a.Plan, r.Volumes) || ctx.Err() != nil {
		return downPending
	}
	ca, err := u.exportDigest()
	if err != nil || a.Original.Volumes != "" && ca != r.CA || !u.finishDown() {
		return downPending
	}
	_, e = fmt.Fprintln(out, "observed base removal with database and certificates volumes retained", token)
	return e
}

// Empty output proves absence only when the Docker command succeeded.
func (u startup) retained(ctx context.Context, p startupPlan, proof string) bool {
	project := "fleetiq-dev-" + u.name
	filter := "label=" + prefix + "project=" + project
	list := func(args ...string) ([]string, error) {
		b, e := u.call(ctx, u.docker, nil, append([]string{"--host", p.Target.Host}, args...)...)
		return strings.Fields(string(b)), e
	}
	empty := func(args ...string) bool { names, e := list(args...); return e == nil && len(names) == 0 }
	if !empty("ps", "--all", "--quiet", "--no-trunc", "--filter", filter) || !empty("network", "ls", "--filter", filter, "--format", "{{.Name}}") {
		return false
	}
	names, e := list("volume", "ls", "--filter", filter, "--format", "{{.Name}}")
	slices.Sort(names)
	if e != nil || !slices.Equal(names, []string{project + "_certificates", project + "_database"}) {
		return false
	}
	var observed string
	for _, name := range names {
		var objects []object
		if !decode([]byte(u.dock(ctx, "--host", p.Target.Host, "volume", "inspect", name)), &objects) || len(objects) != 1 {
			return false
		}
		v := objects[0]
		if v.Name != name || !v.Labels.owned(project, p.Owner.ID) || v.Labels[prefix+"volume"] != strings.TrimPrefix(name, project+"_") || !empty("ps", "--all", "--quiet", "--no-trunc", "--filter", "volume="+name) {
			return false
		}
		observed += volumeProof(v)
	}
	return observed == proof
}
