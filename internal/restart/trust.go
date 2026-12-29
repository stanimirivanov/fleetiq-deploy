package restart

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/stanimirivanov/deployment-primitives/durable"
)

const caFile = "root-ca.crt"

var trustRefused = errors.New("CA export refused, check completed first up, original edge, HTTPS readiness and export destination")
var trustPending = errors.New("CA export uncertain, preserve state and observe with --recover and the original digest")

// docker cp to stdout yields a tar stream. Never extract paths or persist
// archive metadata. Require the complete trailer even at a clean member EOF.
func certificateBytes(raw []byte) ([]byte, error) {
	r := bytes.NewReader(raw)
	tr := tar.NewReader(r)
	h, e := tr.Next()
	if e != nil || h.Name != "root.crt" || h.Typeflag != tar.TypeReg || h.Linkname != "" || h.Size <= 0 || h.Size > 64<<10 {
		return nil, trustRefused
	}
	data, e := io.ReadAll(tr)
	if e != nil || int64(len(data)) != h.Size || len(raw)%512 != 0 || r.Len() < 1024 || len(bytes.Trim(raw[len(raw)-r.Len():], "\x00")) != 0 {
		return nil, trustRefused
	}
	return data, nil
}

type exportPlan struct {
	target, fingerprint, token string
	ca                         []byte
}

func (u startup) exportPlan(ctx context.Context, recovery bool) (exportPlan, error) {
	var plan exportPlan
	p, e := u.selectBase(ctx)
	if e != nil {
		return plan, trustRefused
	}
	var extra []string
	if recovery {
		extra = []string{caFile}
	}
	if !u.state(p, true, extra...) {
		return plan, trustRefused
	}
	result, e := durable.Read(u.instanceLock, upResult, 128)
	if e != nil {
		return plan, upPending
	}
	snap, e := u.inspectBase(ctx, p.selection, p.PostgresID, running)
	if e != nil || string(result) != p.Token+snap.token() {
		return plan, trustRefused
	}
	raw, e := u.call(ctx, u.docker, nil, "--host", p.Target.Host, "cp", snap.edgeID+":/data/caddy/pki/authorities/local/root.crt", "-")
	if e != nil {
		return plan, trustRefused
	}
	ca, e := certificateBytes(raw)
	if e != nil {
		return plan, trustRefused
	}
	cert, e := publicCA(ca)
	if e != nil || !u.ready(ctx, fmt.Sprint(p.Config.Port), ca) || ctx.Err() != nil {
		return plan, trustRefused
	}
	plan.ca = ca
	plan.fingerprint = sum(cert.Raw)
	plan.token = sum([]byte("trust:" + string(result) + plan.fingerprint))
	plan.target = fmt.Sprintf("%s owner %s context %s host %q daemon %s edge %s https://localhost:%d", snap.Target, p.Owner.ID, p.Target.Context, p.Target.Host, p.Target.Daemon, snap.edgeID, p.Config.Port)
	return plan, nil
}

func (u startup) trust(ctx context.Context, mode, token string, out io.Writer) error {
	plan, e := u.exportPlan(ctx, mode == "--recover")
	if e != nil {
		return e
	}
	switch mode {
	case "preview":
		_, e = fmt.Fprintf(out, "Verify %s\nExport public CA to %q SHA256 %s without importing trust\npreview %s\n", plan.target, u.dir+"/"+caFile, plan.fingerprint, plan.token)
		return e
	case "--execute":
		if token != plan.token {
			return trustRefused
		}
		again, e := u.exportPlan(ctx, false)
		if e != nil || again.token != token || ctx.Err() != nil {
			return trustRefused
		}
		if durable.CreateOnce(u.instanceLock, caFile, plan.ca) != nil {
			return trustPending
		}
	case "--recover":
		if token != plan.token {
			return trustRefused
		}
	default:
		return ErrUsage
	}
	data, e := durable.Read(u.instanceLock, caFile, int64(len(plan.ca)))
	if e != nil || !bytes.Equal(data, plan.ca) {
		if mode == "--recover" {
			return trustRefused
		}
		return trustPending
	}
	_, e = fmt.Fprintf(out, "Observed %s with public CA SHA256 %s and verified HTTPS readiness. Host trust unchanged.\n", caFile, plan.fingerprint)
	return e
}
