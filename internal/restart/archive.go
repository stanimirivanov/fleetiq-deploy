package restart

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/stanimirivanov/deployment-primitives/durable"
)

const (
	archivePrepare = "archive-prepare"
	archiveFile    = "archive.json"
	accessFile     = "archive-access-key"
	secretFile     = "archive-secret-key"
	archiveJournal = "archive-state.json"
	archiveRecipe  = "archive/compose.yaml"
)

var archiveGroup = overlayGroup{archiveJournal, []string{archiveRecipe}, []string{archiveService}, []string{"archive-egress"}}
var bucketName = regexp.MustCompile("^[a-z0-9][a-z0-9-]{1,61}[a-z0-9]$")
var regionName = regexp.MustCompile("^[a-zA-Z0-9-]{1,64}$")

type archiveConfig struct {
	Tenant   string `json:"tenantId"`
	Endpoint string `json:"endpoint"`
	Bucket   string `json:"bucket"`
	Region   string `json:"region"`
}

func (c archiveConfig) valid() bool {
	v, e := url.Parse(c.Endpoint)
	return e == nil && v.Scheme == "https" && v.Hostname() != "" && v.User == nil &&
		validIssuerPort(v) && (v.EscapedPath() == "" || v.EscapedPath() == "/") &&
		len(c.Endpoint) <= 2048 && !strings.ContainsAny(c.Endpoint, "?#") &&
		!strings.ContainsFunc(c.Endpoint, func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) }) &&
		id.MatchString(c.Tenant) && bucketName.MatchString(c.Bucket) && regionName.MatchString(c.Region)
}

type archiveInspection struct {
	storage               []string
	tenant                string
	applied               bool
	hash, worker, backend string
}

// Render the reviewed overlay even on preview. No secret bytes are read.
func (s *site) archiveHashes(ctx context.Context, base map[string]string) error {
	a := s.archive
	raw, e := s.overlay(ctx, archiveGroup, "config", "--hash", "*")
	fields := strings.Fields(string(raw))
	if e != nil || len(fields) != 8 {
		return refused
	}
	h := map[string]string{}
	for i := 0; i < len(fields); i += 2 {
		if !digest.MatchString(fields[i+1]) {
			return refused
		}
		h[fields[i]] = fields[i+1]
	}
	a.hash, a.worker = h["backend"], h["archive-worker"]
	if a.hash == "" || a.worker == "" || a.hash == base["backend"] || h["postgres"] != base["postgres"] || h["edge"] != base["edge"] {
		return refused
	}
	return nil
}

type archivePlan struct {
	Startup, Selection, BackendHash, WorkerHash string
	Before                                      snapshot
}

func (p archivePlan) token() string { raw, _ := json.Marshal(p); return sum(raw) }

type archiveRecord struct {
	Plan    archivePlan
	Backend string
	Start   time.Time
	Worker  *workerRecord `json:",omitzero"`
}

func (u startup) inspectArchive(ctx context.Context, applied bool, worker *archiveRecord) (archivePlan, string, error) {
	var p archivePlan
	// SDK locks exclude other writers. Archive keys also require private traversal.
	info, err := os.Lstat(u.dir)
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0700 {
		return p, "", overlayRefused
	}
	u.overlayScope = &overlayInspection{group: archiveGroup}
	a, e := u.appliedBase(ctx, forDown)
	if e != nil || a.Original.Resources[1] == "" || !u.initialized(a.Plan.Target) ||
		!u.continuity(a.Plan.Target) || worker == nil && !u.freeOverlayNames(ctx, a.Plan.Target.Host, archiveGroup) {
		return p, "", overlayRefused
	}
	if _, e = u.reviewed(archiveRecipe); e != nil {
		return p, "", overlayRefused
	}
	raw, e := durable.Read(u.instanceLock, archiveFile, 4096)
	var c archiveConfig
	access, secret := u.mountedIdentity(accessFile, 4096), u.mountedIdentity(secretFile, 4096)
	if e != nil || json.Unmarshal(raw, &c, json.RejectUnknownMembers(true)) != nil || !c.valid() || access == "" || secret == "" {
		return p, "", overlayRefused
	}
	u.startupEvidence = &a
	if worker != nil {
		scope := u.overlayScope
		scope.applied = true
		scope.base = a.Original.Resources
		scope.base[1] = worker.Backend
		scope.Backend = a.Plan.Images.Backend
		scope.Hashes = []string{worker.Plan.WorkerHash}
		scope.membership = emptyMembership(1)
	}
	u.archive = &archiveInspection{tenant: c.Tenant, applied: applied, storage: []string{
		"FLEETIQ_ARCHIVE_ENDPOINT=" + c.Endpoint,
		"FLEETIQ_ARCHIVE_BUCKET=" + c.Bucket,
		"FLEETIQ_ARCHIVE_REGION=" + c.Region,
	}}
	snap, e := u.observe(ctx)
	if e != nil || ctx.Err() != nil {
		return p, "", overlayRefused
	}
	p = archivePlan{a.Plan.Token, sum([]byte(sum(raw) + access + secret + u.operator + u.originalApproval)), u.archive.hash, u.archive.worker, snap}
	return p, u.archive.backend, nil
}

func (u startup) saveArchive(r archiveRecord) error {
	b, e := json.Marshal(r)
	if e != nil {
		return e
	}
	return durable.ReplaceLocked(u.instanceLock, archiveJournal, append([]byte(sum(b)), b...))
}

func (u startup) prepareArchive(ctx context.Context, mode, token string, out io.Writer) error {
	var r archiveRecord
	data, e := durable.Read(u.instanceLock, archiveJournal, 16384)
	if !errors.Is(e, os.ErrNotExist) {
		if e != nil || len(data) <= 64 || string(data[:64]) != sum(data[64:]) || json.Unmarshal(data[64:], &r, json.RejectUnknownMembers(true)) != nil {
			return overlayPending
		}
		if r.Worker != nil || mode != "--recover" || token != r.Plan.token() {
			return overlayPending
		}
	} else {
		if mode == "--recover" {
			return overlayRefused
		}
		p, _, e := u.inspectArchive(ctx, false, nil)
		if e != nil {
			return e
		}
		if mode == "preview" {
			_, e = fmt.Fprintf(out, "Recreate backend only with private archive mounts on %s selection=%s retain database and certificates, no worker\npreview %s\n", p.Before.Target, p.Selection, p.token())
			return e
		}
		if token != p.token() {
			return overlayRefused
		}
		again, _, e := u.inspectArchive(ctx, false, nil)
		if e != nil || again != p || ctx.Err() != nil {
			return overlayRefused
		}
		r.Plan = p
		if u.saveArchive(r) != nil {
			return overlayPending
		}
		if _, e = u.overlay(ctx, archiveGroup, "up", "--detach", "--wait", "--wait-timeout", "180", "--no-deps", "--no-build", "--pull", "never", "--force-recreate", "backend"); e != nil {
			return overlayPending
		}
	}
	if u.checkPrepared(ctx, &r, false) != nil {
		return overlayPending
	}
	_, e = fmt.Fprintln(out, "Observed archive backend and trusted HTTPS. Worker and storage unverified.")
	return e
}

func (u startup) checkPrepared(ctx context.Context, r *archiveRecord, withWorker bool) error {
	var worker *archiveRecord
	if withWorker {
		worker = r
	}
	after, backend, e := u.inspectArchive(ctx, true, worker)
	start := after.Before.Starts[1]
	after.Before.Starts[1] = r.Plan.Before.Starts[1]
	if e != nil || after.token() != r.Plan.token() || !start.After(r.Plan.Before.Starts[1]) || backend == "" {
		return overlayPending
	}
	if r.Backend == "" {
		r.Backend, r.Start = backend, start
		if u.saveArchive(*r) != nil {
			return overlayPending
		}
	} else if r.Backend != backend || !r.Start.Equal(start) {
		return overlayPending
	}
	return nil
}
