package restart

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/stanimirivanov/deployment-primitives/durable"
)

const archiveService = "archive-worker"

func archiveAction(action string) bool {
	return action == "archive-up" || action == "archive-stop" || action == "archive-restart"
}

func (a *archiveInspection) workerMatches(r object) bool {
	c := r.Config
	if c.User != "10001:10001" || !slices.Equal(c.Cmd, []string{archiveService}) || !slices.Equal(c.Entrypoint, []string{"/bin/bash", "/opt/fleetiq/backend-entrypoint.sh"}) {
		return false
	}
	expected := slices.Clone(a.storage)
	expected = append(expected, "FLEETIQ_ARCHIVE_TENANT_ID="+a.tenant)
	for _, v := range c.Env {
		if strings.HasPrefix(v, "DATABASE_URL=") {
			return false
		}
		if strings.HasPrefix(v, "FLEETIQ_") {
			i := slices.Index(expected, v)
			if i < 0 {
				return false
			}
			expected = slices.Delete(expected, i, i+1)
		}
	}
	return len(expected) == 0
}

type workerState struct {
	ID, Egress string
	Start      time.Time
	Running    bool
}

type workerPlan struct {
	Action, Previous string
	Before           workerState
}

func (p workerPlan) token() string { b, _ := json.Marshal(p); return sum(b) }

type workerRecord struct {
	Plan  workerPlan
	After workerState
}

func (u startup) observeWorker(ctx context.Context, r *archiveRecord, present bool) (workerState, error) {
	if err := u.checkPrepared(ctx, r, present); err != nil {
		return workerState{}, err
	}
	if !present {
		return workerState{}, nil
	}
	m := u.overlayScope.membership
	// An existing worker cannot establish first creation by this preparation.
	if !m.Starts[0].After(r.Start) {
		return workerState{}, overlayRefused
	}
	for _, id := range []string{m.IDs[0], m.Networks[0]} {
		if u.used[id] || slices.Contains(u.startupEvidence.Original.Resources[:], id) || id == r.Backend {
			return workerState{}, overlayRefused
		}
	}
	return workerState{m.IDs[0], m.Networks[0], m.Starts[0], m.Running[0]}, nil
}

func (u startup) runArchiveWorker(ctx context.Context, action, mode, token string, out io.Writer) error {
	var r archiveRecord
	data, e := durable.Read(u.instanceLock, archiveJournal, 16384)
	if e != nil || len(data) <= 64 || string(data[:64]) != sum(data[64:]) || json.Unmarshal(data[64:], &r, json.RejectUnknownMembers(true)) != nil || !digest.MatchString(r.Backend) || r.Start.IsZero() {
		return overlayRefused
	}
	w := r.Worker
	if mode == "--recover" {
		if w == nil || w.Plan.Action != action || w.Plan.token() != token {
			return overlayRefused
		}
		return u.finishWorker(ctx, &r, out)
	}
	var before workerState
	if w != nil {
		if w.After.ID == "" {
			return overlayPending
		}
		before = w.After
	} else if action != "archive-up" {
		return overlayRefused
	}
	check := func() bool {
		actual, err := u.observeWorker(ctx, &r, w != nil)
		return err == nil && actual == before && ctx.Err() == nil
	}
	if !check() {
		return overlayRefused
	}
	p := workerPlan{action, sum(data), before}
	observe := action != "archive-restart" && before.Running == (action == "archive-up")
	if mode == "preview" {
		effect := action
		if observe {
			effect = "observe " + action
		}
		_, e = fmt.Fprintf(out, "%s archive-worker only on %s selection=%s retain backend, database, certificates and archive data\npreview %s\n", effect, r.Plan.Before.Target, r.Plan.Selection, p.token())
		return e
	}
	if token != p.token() {
		return overlayRefused
	}
	if observe {
		_, e = fmt.Fprintln(out, "Observed requested archive worker state without dispatch")
		return e
	}
	if !check() {
		return overlayRefused
	}
	r.Worker = &workerRecord{Plan: p}
	if u.saveArchive(r) != nil {
		return overlayPending
	}
	switch action {
	case "archive-up":
		_, e = u.overlay(ctx, archiveGroup, "up", "--detach", "--wait", "--wait-timeout", "180", "--no-deps", "--no-build", "--pull", "never", "--no-recreate", archiveService)
	case "archive-stop", "archive-restart":
		_, e = u.call(ctx, u.docker, nil, "--host", u.startupEvidence.Plan.Target.Host, strings.TrimPrefix(action, "archive-"), before.ID)
	}
	if e != nil {
		return overlayPending
	}
	return u.finishWorker(ctx, &r, out)
}

func (u startup) finishWorker(ctx context.Context, r *archiveRecord, out io.Writer) error {
	w := r.Worker
	b := w.Plan.Before
	m, e := u.observeWorker(ctx, r, true)
	if e != nil || b.ID != "" && (m.ID != b.ID || m.Egress != b.Egress) || m.Running != (w.Plan.Action != "archive-stop") {
		return overlayPending
	}
	if m.Running && !m.Start.After(b.Start) || !m.Running && !m.Start.Equal(b.Start) {
		return overlayPending
	}
	if w.After.ID == "" {
		w.After = m
		if u.saveArchive(*r) != nil {
			return overlayPending
		}
	} else if w.After != m {
		return overlayPending
	}
	_, e = fmt.Fprintln(out, "Observed", w.Plan.Action, "with unchanged prepared backend. Storage and processing unverified.")
	return e
}
