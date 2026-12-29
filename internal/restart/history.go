package restart

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/stanimirivanov/deployment-primitives/durable"
)

const (
	downResult = "down-result"
	maxCycles  = 16
	// Five initialization files, CA, operator input and pair, all three selections and archive key files.
	// An applied overlay journal excludes both down records for that cycle.
	maxEntries = 14 + 7*maxCycles
)

func limitedEntries(dir string, limit int) ([]os.DirEntry, error) {
	f, e := os.Open(dir)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	entries, e := f.ReadDir(limit + 1)
	if len(entries) > limit {
		return nil, refused
	}
	if e == io.EOF {
		e = nil
	}
	return entries, e
}

type history struct {
	operator                     string
	originalApproval             string
	operatorConfig               config
	submitting                   bool
	cycle                        int
	previous, caHash, postgresID string
	archived                     map[string]bool
	used                         map[string]bool
	last                         removal
	images                       inventory
	build                        string
}

func cycleFile(n int, name string) string {
	if n == 0 {
		return name
	}
	return fmt.Sprintf("cycle-%02d-%s", n, name)
}
func (h history) file(name string) string { return cycleFile(h.cycle, name) }

// Seal all immutable records, including any completed restart and exported
// CA. A down intent alone cannot authorize reuse, even on a vacant engine.
func (u startup) seal() (string, error) {
	var proof strings.Builder
	proof.WriteString(u.previous)
	for _, key := range []string{upIntent, recipe, appliedState, upResult, journal, downIntent, caFile, bootstrapIntent, bootstrapResult} {
		name := u.file(key)
		if key == caFile {
			name = caFile
		}
		data, e := durable.Read(u.instanceLock, name, 8<<20)
		if errors.Is(e, os.ErrNotExist) && (key == journal || key == caFile || key == bootstrapIntent || key == bootstrapResult) {
			continue
		}
		if e != nil {
			return "", e
		}
		proof.WriteString(name + sum(data))
	}
	return sum([]byte(proof.String())), nil
}

func (u startup) finishDown() bool {
	seal, e := u.seal()
	if e != nil {
		return false
	}
	name := u.file(downResult)
	data, e := durable.Read(u.instanceLock, name, 64)
	if errors.Is(e, os.ErrNotExist) {
		return durable.CreateOnce(u.instanceLock, name, []byte(seal)) == nil
	}
	return e == nil && string(data) == seal
}

// Follow contiguous completed cycles only. state rejects any files outside
// that chain, including remnants of a later partial startup.
func (u startup) historyFor(advance bool) bool {
	u.history = history{archived: map[string]bool{}, used: map[string]bool{}}
	for {
		if !u.readOperator() {
			return false
		}
		_, next := os.Lstat(u.dir + "/" + cycleFile(u.cycle+1, upIntent))
		if errors.Is(next, os.ErrNotExist) {
			if !advance {
				return true
			}
			if _, e := os.Lstat(u.dir + "/" + u.file(downResult)); errors.Is(e, os.ErrNotExist) {
				return true
			}
		} else if next != nil {
			return false
		}
		if u.cycle+1 >= maxCycles || !u.advance() {
			return false
		}
	}
}

func (u startup) advance() bool {
	seal, e := u.seal()
	data, err := durable.Read(u.instanceLock, u.file(downResult), 64)
	if e != nil || err != nil || string(data) != seal {
		return false
	}
	var a appliedBase
	raw, e := durable.Read(u.instanceLock, u.file(appliedState), 8<<20)
	if e != nil || json.Unmarshal(raw, &a, json.RejectUnknownMembers(true)) != nil || a.Plan.Previous != u.previous {
		return false
	}
	var r removal
	raw, e = durable.Read(u.instanceLock, u.file(downIntent), 4096)
	if e != nil || json.Unmarshal(raw, &r, json.RejectUnknownMembers(true)) != nil || r.Target != a.Plan.Target || r.Owner != a.Plan.Owner.ID || r.Startup != a.Plan.Token || r.Original != a.Original.token() || r.Volumes != a.Original.Volumes || len(r.Volumes) != 128 {
		return false
	}
	for _, id := range a.Original.Resources {
		if !digest.MatchString(id) || u.used[id] {
			return false
		}
		u.used[id] = true
	}
	ca, e := durable.Read(u.instanceLock, caFile, 64<<10)
	if e != nil {
		return false
	}
	if _, e = publicCA(ca); e != nil || sum(ca) != r.CA {
		return false
	}
	for _, key := range []string{upIntent, recipe, appliedState, upResult, journal, downIntent, downResult, bootstrapIntent, bootstrapResult} {
		u.archived[u.file(key)] = true
	}
	if u.operator != "" {
		if u.operatorConfig.OIDC.Authority != "" && u.operatorConfig.OIDC != a.Plan.Config.OIDC {
			return false
		}
		u.operatorConfig = a.Plan.Config
	}
	u.previous, u.last, u.caHash = seal, r, sum(ca)
	u.postgresID = a.Plan.PostgresID
	u.images, u.build = a.Plan.Images, a.Plan.Build
	u.cycle++
	return true
}

func (u startup) continuity(target dockerIdentity) bool {
	if u.cycle == 0 {
		return true
	}
	ca, e := durable.Read(u.instanceLock, caFile, 64<<10)
	return e == nil && sum(ca) == u.caHash && target == u.last.Target
}

func (u startup) vacant(ctx context.Context, p startupPlan) bool {
	if u.cycle == 0 {
		return u.emptyProject(ctx, p.Target.Host)
	}
	return p.Owner.ID == u.last.Owner && u.retained(ctx, p, u.last.Volumes) && u.freeNames(ctx, p.Target.Host, true)
}

func (u startup) accept(ctx context.Context, p startupPlan, s snapshot) bool {
	if u.cycle == 0 {
		return true
	}
	if s.Volumes != u.last.Volumes {
		return false
	}
	seen := map[string]bool{}
	for _, id := range s.Resources {
		if u.used[id] || seen[id] {
			return false
		}
		seen[id] = true
	}
	ca, e := durable.Read(u.instanceLock, caFile, 64<<10)
	return e == nil && sum(ca) == u.caHash && u.ready(ctx, fmt.Sprint(p.Config.Port), ca)
}

// Classify names only while holding the instance lock. Reserve the entire
// cycle namespace, even when a missing intent stops history traversal.
// Legacy installations also have applied-compose.json and may have a CA.
type lifecycle struct {
	initialized, startup, restart, full bool
}

func classifyLifecycle(dir string) (lifecycle, error) {
	var state lifecycle
	entries, err := limitedEntries(dir, maxEntries)
	if err != nil {
		return state, err
	}
	state.full = len(entries) == maxEntries
	for _, entry := range entries {
		name := entry.Name()
		switch name {
		case initReceipt:
			state.initialized = true
		case journal:
			state.restart = true
		case archiveJournal, pipelineJournal, analyticsJournal, upIntent, upResult, appliedState, downIntent, downResult, bootstrapIntent, bootstrapResult:
			state.startup = true
		default:
			if strings.HasPrefix(name, "cycle-") {
				state.startup = true
			}
		}
	}
	return state, nil
}
