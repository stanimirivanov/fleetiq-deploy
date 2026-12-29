// Package restart guards the installed local Compose lifecycle.
package restart

import (
	"context"
	"crypto/sha256"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/stanimirivanov/deployment-primitives/durable"
	"github.com/stanimirivanov/deployment-primitives/lock"
)

var (
	instance = regexp.MustCompile("^[a-z][a-z0-9-]{0,30}$")
	digest   = regexp.MustCompile("^[a-f0-9]{64}$")
	starting = errors.New("waiting for health")
	ErrUsage = errors.New("invalid local arguments")
	refused  = errors.New("base restart refused; check private inputs, reviewed images, Compose, target and healthy base ownership")
	pending  = errors.New("restart unresolved; preserve the instance and use --recover with the original preview digest")
)

const journal = "restart-state.json"

type snapshot struct {
	Volumes   string    `json:",omitzero"`
	Resources [5]string `json:",omitzero"`
	edgeID    string    // Already bound by Identity. Keep the serialized #233 snapshot unchanged.
	Identity  string
	Target    string
	Starts    [3]time.Time
}

type record struct {
	Before   snapshot
	Complete bool
}

func sum(b []byte) string        { return fmt.Sprintf("%x", sha256.Sum256(b)) }
func (s snapshot) token() string { b, _ := json.Marshal(s); return sum(b) }
func (s snapshot) recovered(before snapshot) bool {
	if s.Identity != before.Identity {
		return false
	}
	for i, t := range s.Starts {
		if !t.After(before.Starts[i]) {
			return false
		}
	}
	return true
}

type target interface {
	observe(context.Context) (snapshot, error)
	restart(context.Context) error
}

func Run(ctx context.Context, action string, args []string, out io.Writer) error {
	if action == "build" {
		return build(ctx, args, out)
	}
	if action == "sources" {
		return sources(ctx, args, out)
	}
	if (len(args) != 1 && len(args) != 3) || !instance.MatchString(args[0]) {
		return ErrUsage
	}
	mode, token := "preview", ""
	if len(args) == 3 {
		mode, token = args[1], args[2]
		if (mode != "--execute" && mode != "--recover") || !digest.MatchString(token) {
			return ErrUsage
		}
	}
	root, e := os.Getwd()
	if e != nil {
		return refused
	}
	dir := filepath.Join(root, ".local", "instances", args[0])
	if action == "init" {
		ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		site, e := openSite(root, dir, args[0])
		if e != nil {
			return initRefused
		}
		defer site.close()
		return site.initialize(ctx, mode, token, out)
	}
	if action == "up" || action == "trust" || action == "bootstrap" || action == "pipeline-up" || action == "pipeline-stop" || action == "analytics-up" || action == "analytics-stop" || action == "down" {
		return withStartup(ctx, action, root, dir, args[0], mode, token, out)
	}
	if action != "restart" {
		return ErrUsage
	}
	info, e := os.Lstat(dir)
	if e != nil || !info.IsDir() || info.Mode().Perm() != 0700 {
		return refused
	}
	ctx, cancel := context.WithTimeout(ctx, 6*time.Minute)
	defer cancel()
	h, e := lock.Acquire(ctx, lock.Scope{Directory: dir})
	if e != nil {
		return refused
	}
	defer h.Close()
	site, e := openSite(root, dir, args[0])
	if e != nil {
		return refused
	}
	defer site.close()
	u := startup{builder: builder{site: site}, instanceLock: h}
	if !u.historyFor(false) {
		return upPending
	}
	if _, err := os.Lstat(dir + "/" + site.file(downIntent)); !errors.Is(err, os.ErrNotExist) {
		return downPending
	}
	state, err := classifyLifecycle(dir)
	if err != nil {
		return refused
	}
	// Only the unnumbered restart journal is valid on both paths.
	if state.initialized || state.startup {
		a, err := u.appliedBase(ctx, forRestart)
		if err != nil {
			return upPending
		}
		site.startupEvidence = &a
	} else if state.full && !state.restart {
		// Creating the first legacy journal must not put recovery over the limit.
		return refused
	}
	return operate(ctx, h, site, site.file(journal), mode, token, out)
}

func operate(ctx context.Context, h *lock.Handle, t target, name, mode, token string, out io.Writer) error {
	var r record
	data, e := durable.Read(h, name, 4096)
	if e == nil {
		if json.Unmarshal(data, &r, json.RejectUnknownMembers(true)) != nil || !digest.MatchString(r.Before.Identity) {
			return pending
		}
		if !r.Complete && mode != "--recover" {
			return pending
		}
	} else if !errors.Is(e, os.ErrNotExist) {
		return pending
	}
	if mode == "--recover" {
		if e != nil || token != r.Before.token() {
			return pending
		}
	} else {
		before, e := t.observe(ctx)
		if e != nil {
			return refused
		}
		if mode == "preview" {
			_, e = fmt.Fprintf(out, "preview %s restart postgres backend edge --execute %s\n", before.Target, before.token())
			return e
		}
		if token != before.token() {
			return refused
		}
		// A refused recheck is known to have no effect. Fence only the submission.
		current, e := t.observe(ctx)
		if e != nil || current != before || ctx.Err() != nil {
			return refused
		}
		r = record{Before: before}
		if save(h, name, r) != nil || t.restart(ctx) != nil {
			return pending
		}
	}
	after, e := t.observe(ctx)
	for e == starting && mode == "--execute" {
		select {
		case <-ctx.Done():
			return pending
		case <-time.After(3 * time.Second):
			after, e = t.observe(ctx)
		}
	}
	if e != nil || !after.recovered(r.Before) {
		return pending
	}
	r.Complete = true
	if save(h, name, r) != nil {
		return pending
	}
	_, e = fmt.Fprintf(out, "observed restart %s healthy, database volume and CA retained\n", token)
	return e
}

func save(h *lock.Handle, name string, r record) error {
	data, e := json.Marshal(r)
	if e != nil {
		return e
	}
	return durable.ReplaceLocked(h, name, data)
}
