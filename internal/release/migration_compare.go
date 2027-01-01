package release

import (
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/stanimirivanov/deployment-primitives/recovery"
)

type proposal struct {
	Request string `json:"request"`
	Intent  string `json:"intent"`
	Attempt string `json:"attempt"`
	Phase   string `json:"phase"`
	Version string `json:"version"`
}

type migrationReport struct {
	Format             string    `json:"format"`
	Mode               string    `json:"mode"`
	Profile            string    `json:"profile"`
	Original           effectID  `json:"original"`
	State              string    `json:"state"`
	Reasons            []string  `json:"reasons"`
	Authority          string    `json:"authority"`
	Next               string    `json:"nextRead"`
	Recommendation     string    `json:"recommendation"`
	Proposal           *proposal `json:"proposal"`
	Prohibited         []string  `json:"prohibited"`
	Review             string    `json:"review"`
	IntentDigest       string    `json:"intentDigest"`
	ObservationsDigest string    `json:"observationsDigest"`
	References         []string  `json:"references"`
}

// Missing progress or authority blocks continuation without erasing a
// verified commit. Any foreign identity still takes precedence.
type findings struct {
	reasons        map[string]bool
	conflict       bool
	attributionGap bool
}

func (d *findings) check(name, want, got string) {
	if strings.TrimSpace(got) == "" {
		d.reasons["missing."+name] = true
	} else if got != want {
		d.changed(name)
	}
}
func (d *findings) changed(name string) {
	d.reasons["changed."+name] = true
	d.conflict = true
}
func (d *findings) target(scope string, want, got storage) {
	d.check(scope+".cluster", want.Cluster, got.Cluster)
	d.check(scope+".database", want.Database, got.Database)
	d.check(scope+".data-pvc", want.DataPVC, got.DataPVC)
	d.check(scope+".wal-pvc", want.WALPVC, got.WALPVC)
}

func (d *findings) original(scope string, want, got effectID) {
	d.target(scope, want.storage, got.storage)
	d.check(scope+".request", want.Request, got.Request)
	d.check(scope+".request-digest", want.RequestDigest, got.RequestDigest)
	d.check(scope+".candidate", want.Candidate, got.Candidate)
	d.check(scope+".revision", want.Revision, got.Revision)
	d.check(scope+".principal", want.Principal, got.Principal)
	d.check(scope+".intent", want.Intent, got.Intent)
	d.check(scope+".attempt", want.Attempt, got.Attempt)
	d.check(scope+".send", want.Send, got.Send)
	d.check(scope+".migration", want.Migration, got.Migration)
	d.check(scope+".checksum", want.Checksum, got.Checksum)
}

func (p migrationPlan) ledger(d *findings, o migrationObservations) {
	l := o.Ledger
	seen := map[string]bool{}
	for _, row := range l.Rows {
		// A failed row is a contradiction even without its version.
		if row.Success == nil {
			d.reasons["missing.ledger.success"] = true
		} else if !*row.Success {
			d.changed("ledger.success")
		}
		if row.Checksum == "" {
			d.reasons["missing.ledger.checksum"] = true
		}
		if row.Version == "" {
			d.reasons["missing.ledger.version"] = true
			continue
		}
		if seen[row.Version] {
			d.changed("ledger.duplicate")
		}
		seen[row.Version] = true
		checksum, ok := p.inventory[row.Version]
		if !ok {
			d.changed("ledger.version")
		} else {
			d.check("ledger.checksum", checksum, row.Checksum)
		}
	}
	for key := range p.inventory {
		if !seen[key] {
			d.reasons["missing.ledger.row"] = true
		}
	}
}

func (p migrationPlan) compare(d *findings, o migrationObservations) (recovery.Comparison, error) {
	var facts []recovery.Evidence
	var refs []string
	add := func(kind recovery.EvidenceKind, ref string, binding recovery.Binding) {
		fact, err := recovery.NewEvidence(kind, ref, binding)
		if err != nil {
			d.reasons["invalid.evidence"] = true
		}
		facts = append(facts, fact)
		refs = append(refs, ref)
	}
	id := p.Original
	d.target("storage", id.storage, o.Storage)
	if o.Acknowledgement != nil {
		d.original("ack", id, *o.Acknowledgement)
		add(recovery.Acknowledgement, "ack", o.Acknowledgement.binding())
	}
	if o.PreviouslyVerified {
		add(recovery.PriorEffect, "prior", recovery.Binding{})
	}
	tx := o.Transaction
	if tx != nil {
		d.original("transaction", id, tx.Original)
		if !tx.Atomic {
			d.reasons["missing.transaction.atomic"] = true
		}
		if tx.Committed == nil {
			d.reasons["missing.transaction.outcome"] = true
		} else if !*tx.Committed {
			d.changed("transaction.outcome")
		}
	}
	// A gap in a supplied identity must be resolved before retrying an
	// interrupted read. An unavailable ledger alone is a read interruption.
	d.attributionGap = len(d.reasons) > 0
	d.check("ledger.database", id.Database, o.Ledger.Database)
	if o.Ledger.Status == "observed" || o.Ledger.Schema != "" {
		d.check("ledger.schema", p.Schema, o.Ledger.Schema)
	}
	if o.Ledger.Status == "observed" || len(o.Ledger.Rows) > 0 {
		p.ledger(d, o)
	}
	switch o.Ledger.Status {
	case "observed":
		if tx == nil {
			d.reasons["missing.transaction"] = true
			// A ledger observation is a real row, but it does not identify
			// the transaction owner, request or attempt.
			add(recovery.PartialObservation, "ledger", recovery.Binding{Target: o.Ledger.Database})
		}
	case "absent":
		add(recovery.ConfirmedAbsence, "ledger", recovery.Binding{})
		if len(o.Ledger.Rows) > 0 {
			d.changed("ledger.absence")
		}
		if tx != nil && tx.Atomic && tx.Committed != nil && *tx.Committed && tx.Original == id {
			add(recovery.PriorEffect, "transaction-history", recovery.Binding{})
		}
	case "", "interrupted":
		add(recovery.InterruptedRead, "ledger", recovery.Binding{})
	default:
		return recovery.Comparison{}, refused
	}
	if tx != nil {
		kind := recovery.PartialObservation
		if o.Ledger.Status == "observed" && len(d.reasons) == 0 {
			kind = recovery.VerifiedObservation
		}
		add(kind, "transaction", tx.Original.binding())
	}
	result := recovery.CompareEvidence(id.binding(), facts...)
	slices.Sort(refs)
	// Accept a positive decision only for the complete, unchanged proof set.
	if result.Original != id.binding() || !slices.Equal(refs, result.References) ||
		result.State == recovery.Matching && (result.Next != recovery.ReadAuthority || len(result.Reasons) > 0 || tx == nil || tx.Original != id || o.Ledger.Status != "observed" || len(d.reasons) != 0) {
		return recovery.Comparison{}, refused
	}
	for _, reason := range result.Reasons {
		d.reasons[string(reason)] = true
	}
	if result.State == recovery.Conflicting {
		d.conflict = true
	}
	if result.State == recovery.Missing && (o.Storage != id.storage || o.Ledger.Database != id.Database) {
		result.State = recovery.Inconclusive
	}
	return result, nil
}

func (p migrationPlan) progress(d *findings, o migrationObservations) {
	v := o.Progress
	if !identifier.MatchString(p.ReviewedVersion) {
		d.reasons["missing.version"] = true
	}
	if v == nil {
		d.reasons["missing.progress"] = true
		return
	}
	d.original("progress", p.Original, v.Original)
	if !identifier.MatchString(v.Version) {
		d.reasons["missing.version"] = true
	} else if identifier.MatchString(p.ReviewedVersion) && v.Version != p.ReviewedVersion {
		d.reasons["stale.version"] = true
	}
	if v.Active == nil {
		d.reasons["missing.active"] = true
	} else if !*v.Active {
		d.reasons["terminal"] = true
	}
	if v.Completed == nil || !slices.Equal(v.Completed, p.prefix) {
		d.reasons["phase.prefix"] = true
	}
	if v.Pending != "migration" {
		d.reasons["phase.pending"] = true
	}
}

func (p migrationPlan) authority(d *findings, o migrationObservations, now time.Time) bool {
	a := o.Takeover
	if a == nil {
		d.reasons["missing.takeover"] = true
		return false
	}
	d.original("takeover", p.Original, a.Original)
	current := a.Original == p.Original
	for name, ok := range map[string]bool{
		"request-current": !now.Before(p.request.Created) && now.Before(p.request.Expires),
		"approval":        a.Approved && now.Before(a.ValidUntil),
		"replacement":     identifier.MatchString(a.Replacement) && a.Replacement != p.Original.Attempt && a.Replacement != p.Original.Send,
		"exclusive":       a.Exclusive, "fence": a.Fenced,
		"workflows": a.Workflows, "jobs": a.Jobs, "pods": a.Pods, "sessions": a.Sessions, "prepared": a.Prepared,
		"database-closed": a.DatabaseClosed, "launch-closed": a.LaunchClosed, "activation-closed": a.ActivationClosed,
	} {
		if !ok {
			d.reasons["missing."+name] = true
			current = false
		}
	}
	return current
}

func (p migrationPlan) assess(o migrationObservations, now time.Time) (migrationReport, error) {
	d := findings{reasons: map[string]bool{}}
	comparison, err := p.compare(&d, o)
	if err != nil {
		return migrationReport{}, err
	}
	p.progress(&d, o)
	current := p.authority(&d, o, now)
	r := migrationReport{Format: "fleetiq-migration-readback.v1", Original: p.Original,
		State: "inconclusive", Reasons: slices.Sorted(maps.Keys(d.reasons)), Authority: "held",
		Recommendation: "hold", References: append(comparison.References, "intent", "request", "review", "storage"),
		Prohibited: []string{"job", "transaction", "migration", "progress", "phase", "ref", "activation", "publication"}}
	if o.Progress != nil {
		r.References = append(r.References, "progress")
	}
	if o.Takeover != nil {
		r.References = append(r.References, "takeover")
	}
	if o.Ledger.Status == "observed" && o.Transaction != nil {
		r.References = append(r.References, "ledger")
	}
	slices.Sort(r.References)
	switch {
	case d.conflict:
		r.State = "conflicting"
		r.Next = "compare-ledger"
		for reason := range d.reasons {
			if strings.HasPrefix(reason, "changed.progress.") || strings.HasPrefix(reason, "changed.takeover.") {
				r.Next = "compare-protected-request"
			}
		}
	case comparison.State == recovery.Inconclusive:
		r.Next = "read-transaction-attribution"
		if !d.attributionGap && (d.reasons["interrupted"] || comparison.Next == recovery.ReadObservation) {
			r.Next = "repeat-ledger-read"
		}
	case comparison.State == recovery.Missing:
		r.State = "missing"
		r.Next = "read-commit-history"
	case comparison.State == recovery.Matching:
		r.State = "matching"
		switch {
		case d.reasons["terminal"]:
			r.Next = "compare-protected-request"
		case d.reasons["missing.progress"] || d.reasons["missing.version"] || d.reasons["stale.version"] || d.reasons["missing.active"]:
			r.Next = "read-protected-progress"
		case d.reasons["phase.prefix"] || d.reasons["phase.pending"] || o.Progress.Original != p.Original:
			r.Next = "compare-protected-request"
		case !current:
			r.Next = "verify-takeover"
		case len(r.Reasons) == 0:
			r.Authority = "current"
			r.Next = "recheck-request-phase-ledger-fence"
			r.Recommendation = "propose-completion"
			r.Proposal = &proposal{p.Original.Request, p.Original.Intent, p.Original.Attempt, "migration", p.ReviewedVersion}
		default:
			return migrationReport{}, refused
		}
	default:
		return migrationReport{}, refused
	}
	return r, nil
}
