package restart

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"unicode"

	"github.com/stanimirivanov/deployment-primitives/durable"
)

const (
	bootstrapInput  = "bootstrap.json"
	bootstrapIntent = "bootstrap-intent"
	bootstrapResult = "bootstrap-result"
)

var bootstrapRefused = errors.New("bootstrap refused, check private identity, applied base, OIDC, HTTPS and lifecycle records")
var bootstrapPending = errors.New("bootstrap unresolved, preserve records and investigate without replay")

type operator struct {
	Actor     string `json:"actorId"`
	Authority string `json:"authority"`
	Subject   string `json:"subject"`
}

// Only one cycle may have dispatched. A partial pair fences all subsequent
// lifecycle actions, even if the private operator input has since been removed.
func (u startup) readOperator() bool {
	intent, e := durable.Read(u.instanceLock, u.file(bootstrapIntent), 192)
	result, err := durable.Read(u.instanceLock, u.file(bootstrapResult), 64)
	if errors.Is(e, os.ErrNotExist) && errors.Is(err, os.ErrNotExist) {
		return true
	}
	if e != nil || err != nil || u.operator != "" || len(intent) != 192 || string(result) != sum(intent) {
		return false
	}
	start, e := durable.Read(u.instanceLock, u.file(upIntent), 64)
	if e != nil || string(start) != string(intent[:64]) || !digest.Match(intent[64:128]) || !digest.Match(intent[128:]) {
		return false
	}
	u.operator = string(intent[64:128])
	u.originalApproval = string(intent[128:])
	return true
}

type bootstrapPlan struct {
	operator
	target, identity, approval, start string
}

func (u startup) planBootstrap(ctx context.Context) (bootstrapPlan, error) {
	var p bootstrapPlan
	a, e := u.appliedBase(ctx, forDown)
	if e != nil || !u.initialized(a.Plan.Target) || !u.continuity(a.Plan.Target) {
		return p, bootstrapRefused
	}
	data, e := durable.Read(u.instanceLock, bootstrapInput, 16<<10)
	if e != nil || json.Unmarshal(data, &p.operator, json.RejectUnknownMembers(true)) != nil || p.Authority != a.Plan.Config.OIDC.Authority {
		return p, bootstrapRefused
	}
	for _, v := range []string{p.Actor, p.Authority, p.Subject} {
		if strings.TrimSpace(v) == "" || strings.IndexFunc(v, unicode.IsControl) >= 0 {
			return p, bootstrapRefused
		}
	}
	proof, e := json.Marshal([]any{a.Plan.Owner, a.Plan.Config.OIDC, p.operator})
	if e != nil {
		return p, bootstrapRefused
	}
	p.identity = sum(proof)
	if u.operator != "" && u.operator != p.identity {
		return p, bootstrapRefused
	}
	u.startupEvidence = &a
	s, e := u.observe(ctx)
	if e != nil || ctx.Err() != nil {
		return p, bootstrapRefused
	}
	p.target = s.Target
	p.start = a.Plan.Token
	p.approval = sum([]byte("bootstrap:" + p.start + s.token() + p.identity + sum(data)))
	return p, nil
}

func (u startup) bootstrap(ctx context.Context, mode, token string, out io.Writer) error {
	if !u.historyFor(false) {
		return bootstrapPending
	}
	p, e := u.planBootstrap(ctx)
	if e != nil {
		return e
	}
	// An observation approval must never become permission to submit if
	// both records disappear. Keep the original token valid for a lost
	// reply only while its full selection still matches.
	approval := p.approval
	if u.operator != "" {
		approval = sum([]byte("observe:" + u.originalApproval + p.approval))
	}
	if mode == "preview" {
		effect := "Run initial operator bootstrap once"
		if u.operator != "" {
			effect = "Observe recorded bootstrap without dispatch"
		}
		_, e = fmt.Fprintf(out, "%s on %s using private bootstrap.json\npreview %s\n", effect, p.target, approval)
		return e
	}
	if token != approval && !(token == u.originalApproval && token == p.approval) {
		return bootstrapRefused
	}
	if u.operator == "" {
		if mode != "--execute" {
			return bootstrapRefused
		}
		again, e := u.planBootstrap(ctx)
		if e != nil || again != p || ctx.Err() != nil {
			return bootstrapRefused
		}
		intent := []byte(p.start + p.identity + p.approval)
		if durable.CreateOnce(u.instanceLock, u.file(bootstrapIntent), intent) != nil {
			return bootstrapPending
		}
		u.submitting = true
		u.env = append(u.env, "FLEETIQ_BOOTSTRAP_ACTOR_ID="+p.Actor, "FLEETIQ_BOOTSTRAP_AUTHORITY_ID="+p.Authority, "FLEETIQ_BOOTSTRAP_EXTERNAL_SUBJECT="+p.Subject)
		reply, e := u.base(ctx, "run", "--rm", "--no-deps", "--pull", "never", "-T", "-e", "FLEETIQ_BOOTSTRAP_ACTOR_ID", "-e", "FLEETIQ_BOOTSTRAP_AUTHORITY_ID", "-e", "FLEETIQ_BOOTSTRAP_EXTERNAL_SUBJECT", "backend", "bootstrap-platform-operator")
		u.env = nil
		if e != nil || strings.TrimSuffix(string(reply), "\n") != "platform operator bootstrapped" {
			return bootstrapPending
		}
		after, e := u.planBootstrap(ctx)
		if e != nil || after != p || durable.CreateOnce(u.instanceLock, u.file(bootstrapResult), []byte(sum(intent))) != nil {
			return bootstrapPending
		}
	}
	_, e = fmt.Fprintln(out, "Recorded initial operator bootstrap reply for the same identity. Backend audit and login unverified.")
	return e
}
