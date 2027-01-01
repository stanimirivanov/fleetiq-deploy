package release

import (
	"context"
	"encoding/json/v2"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"time"

	"github.com/stanimirivanov/deployment-primitives/recovery"
)

// Use the native request and exact reviewed bytes. Attempt, send and
// replacement are distinct identities, none can stand in for the others.
type migrationRequest struct {
	Format      string    `json:"format"`
	ID          string    `json:"id"`
	Candidate   string    `json:"candidate"`
	Commit      string    `json:"candidateCommit"`
	Environment string    `json:"environment"`
	Cluster     string    `json:"clusterUid"`
	Current     *string   `json:"expectedCurrent"`
	Created     time.Time `json:"created"`
	Expires     time.Time `json:"expires"`
}

type storage struct {
	Cluster  string `json:"cluster"`
	Database string `json:"database"`
	DataPVC  string `json:"dataPVC"`
	WALPVC   string `json:"walPVC"`
}

type effectID struct {
	storage
	Request       string `json:"request"`
	RequestDigest string `json:"requestDigest"`
	Candidate     string `json:"candidate"`
	Principal     string `json:"principal"`
	Intent        string `json:"intent"`
	Attempt       string `json:"attempt"`
	Send          string `json:"send"`
	Revision      string `json:"revision"`
	Migration     string `json:"migration"`
	Checksum      string `json:"checksum"`
}

func (id effectID) binding() recovery.Binding {
	return recovery.Binding{RequestDigest: id.RequestDigest, Target: id.Database, Writer: id.Principal, UID: id.Migration, Attempt: id.Attempt}
}

type migrationIntent struct {
	Format          string   `json:"format"`
	Review          string   `json:"review"`
	Original        effectID `json:"original"`
	Schema          string   `json:"schema"`
	ReviewedVersion string   `json:"reviewedVersion"`
}

type migrationPlan struct {
	migrationIntent
	prefix    []phase
	inventory map[string]string
	request   migrationRequest
}

type ledgerEntry struct {
	Version  string `json:"version"`
	Checksum string `json:"checksum"`
	Success  *bool  `json:"success"`
}

type migrationObservations struct {
	Format       string  `json:"format"`
	IntentDigest string  `json:"intentDigest"`
	Storage      storage `json:"storage"`
	Ledger       struct {
		Database string        `json:"database"`
		Schema   string        `json:"schema"`
		Status   string        `json:"status"`
		Rows     []ledgerEntry `json:"rows"`
	} `json:"ledger"`
	Transaction *struct {
		Original  effectID `json:"original"`
		Atomic    bool     `json:"atomic"`
		Committed *bool    `json:"committed"`
	} `json:"transaction"`
	Acknowledgement    *effectID `json:"acknowledgement"`
	PreviouslyVerified bool      `json:"previouslyVerified"`
	Progress           *struct {
		Original  effectID `json:"original"`
		Version   string   `json:"version"`
		Active    *bool    `json:"active"`
		Completed []phase  `json:"completed"`
		Pending   string   `json:"pending"`
	} `json:"progress"`
	Takeover *struct {
		Original         effectID  `json:"original"`
		Replacement      string    `json:"replacement"`
		Approved         bool      `json:"approved"`
		ValidUntil       time.Time `json:"validUntil"`
		Exclusive        bool      `json:"exclusive"`
		Fenced           bool      `json:"fenced"`
		Workflows        bool      `json:"workflowsAccounted"`
		Jobs             bool      `json:"jobsAccounted"`
		Pods             bool      `json:"podsAccounted"`
		Sessions         bool      `json:"sessionsAccounted"`
		Prepared         bool      `json:"preparedAccounted"`
		DatabaseClosed   bool      `json:"databaseClosed"`
		LaunchClosed     bool      `json:"launchClosed"`
		ActivationClosed bool      `json:"activationClosed"`
	} `json:"takeover"`
}

var identifier = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,95}$`)

func (v verifiedCandidate) plan(b bundle, pin string) (migrationPlan, error) {
	var p migrationPlan
	raw := b.read("intent.json", 64<<10)
	if digest(raw) != pin || json.Unmarshal(raw, &p.migrationIntent, json.RejectUnknownMembers(true)) != nil || p.Format != "fleetiq-migration-intent.v1" || p.Review != v.pin {
		return p, refused
	}
	id, c := p.Original, v.candidate
	request := b.read("request.json", 64<<10)
	if digest(request) != id.RequestDigest || !contract("request", request, &p.request) {
		return p, refused
	}
	r := p.request
	if r.ID != id.Request || r.Candidate != id.Candidate || r.Candidate != v.review.Candidate || r.Commit != v.review.Commit ||
		r.Environment != c.Environment || r.Cluster != c.Cluster || r.Cluster != id.Cluster || !reflect.DeepEqual(r.Current, c.Current) ||
		r.Created.Before(c.Policy.Created) || !r.Created.Before(r.Expires) || r.Expires.After(c.Policy.Expires) {
		return p, refused
	}
	for _, value := range []string{id.Principal, id.Intent, id.Attempt, id.Send, id.Database, id.DataPVC, id.WALPVC, p.Schema} {
		if !identifier.MatchString(value) {
			return p, refused
		}
	}
	if id.DataPVC == id.WALPVC || id.Send == id.Attempt {
		return p, refused
	}
	index := slices.IndexFunc(c.Phases, func(x phase) bool { return x.Name == "migration" })
	if index < 0 || c.Phases[index].Commit != id.Revision {
		return p, refused
	}
	p.prefix = c.Phases[:index]
	// The release verifier checked the schema, producer and order. The
	// database additionally requires positive, distinct signed bigints.
	p.inventory = make(map[string]string, len(v.release.Migrations))
	for _, record := range v.release.Migrations {
		entry := record.(map[string]any)
		key := entry["version"].(string)
		number, err := strconv.ParseInt(key, 10, 64)
		if err != nil || number <= 0 || strconv.FormatInt(number, 10) != key {
			return p, refused
		}
		p.inventory[key] = entry["checksum"].(string)
	}
	if id.Checksum == "" || p.inventory[id.Migration] != id.Checksum {
		return p, refused
	}
	return p, nil
}

// Migration compares a pinned offline snapshot. A true second result
// means that the report contains a conditional proposal, never a write.
func Migration(ctx context.Context, mode, dir, reviewPin, intentPin, observationsPin string) ([]byte, bool, error) {
	if mode != "attended" && mode != "unattended" {
		return nil, false, refused
	}
	var proposed bool
	raw, err := verify(ctx, dir, reviewPin, func(b bundle, v verifiedCandidate) ([]byte, error) {
		p, err := v.plan(b, intentPin)
		if err != nil {
			return nil, err
		}
		var o migrationObservations
		observations := b.read("observations.json", 2<<20)
		if digest(observations) != observationsPin || json.Unmarshal(observations, &o, json.RejectUnknownMembers(true)) != nil ||
			o.Format != "fleetiq-migration-observations.v1" || o.IntentDigest != intentPin {
			return nil, refused
		}
		now := time.Now()
		if ctx.Err() != nil || !v.review.accepts(v.candidate, v.release, now) {
			return nil, refused
		}
		result, err := p.assess(o, now)
		if err != nil {
			return nil, err
		}
		result.Mode = mode
		result.Profile = v.review.Profile
		result.IntentDigest = intentPin
		result.ObservationsDigest = observationsPin
		result.Review = reviewPin
		proposed = result.Proposal != nil
		return json.Marshal(result, json.Deterministic(true))
	})
	return raw, proposed && err == nil, err
}
