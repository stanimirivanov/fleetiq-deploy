package verification

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"net/netip"
	"strings"
	"time"
)

// These are the two distinct wire formats produced by verify.mjs and
// ci-evidence.mjs. Never use a summary as proof of the revision.
type verifierRecord struct {
	Version  int       `json:"schemaVersion"`
	Group    string    `json:"group"`
	Head     string    `json:"head"`
	Before   string    `json:"sourceBefore"`
	After    string    `json:"sourceAfter"`
	Outcome  string    `json:"outcome"`
	Started  time.Time `json:"started"`
	Finished time.Time `json:"finished"`
	Checks   []struct {
		Name         string         `json:"name"`
		Outcome      string         `json:"outcome"`
		Measurements jsontext.Value `json:"measurements"`
	} `json:"checks"`
}

type jobSummary struct {
	Version      int       `json:"schemaVersion"`
	Group        string    `json:"group"`
	Status       string    `json:"jobStatus"`
	Verification string    `json:"verification"`
	Outcome      string    `json:"outcome"`
	Finished     time.Time `json:"finished"`
}

// The caller must independently associate both records with this run,
// attempt and job. The frozen summary itself cannot establish provenance.
func (j Job) corroborated() bool {
	var v verifierRecord
	var s jobSummary
	r := j.Report
	if json.Unmarshal([]byte(j.Summary), &s, json.RejectUnknownMembers(true)) != nil ||
		s.Version != 1 || s.Group != "ci-"+r.Group || s.Status != j.Status || s.Verification != "passed" || s.Outcome != "passed" {
		return false
	}
	if json.Unmarshal([]byte(j.Verifier), &v, json.RejectUnknownMembers(true)) != nil ||
		v.Version != r.SchemaVersion || v.Group != r.Group || v.Head != r.Head || v.Before != r.SourceBefore || v.After != r.SourceAfter ||
		v.Outcome != r.Outcome || len(v.Checks) != len(r.Checks) {
		return false
	}
	for i, c := range v.Checks {
		if (Check{c.Name, c.Outcome}) != r.Checks[i] {
			return false
		}
	}
	return v.validEvidence(s.Finished)
}

// PackageReceipt checks retained verifier evidence only. The receiver must
// independently establish the workflow attempt and artifact identity.
func PackageReceipt(raw []byte, head string, observed time.Time) bool {
	var v verifierRecord
	if json.Unmarshal(raw, &v, json.RejectUnknownMembers(true)) != nil {
		return false
	}
	r := Report{SchemaVersion: v.Version, Group: v.Group, Head: v.Head,
		SourceBefore: v.Before, SourceAfter: v.After, Outcome: v.Outcome}
	for _, c := range v.Checks {
		r.Checks = append(r.Checks, Check{c.Name, c.Outcome})
	}
	return r.Completed("packages", head) && v.validEvidence(observed)
}

func (v verifierRecord) validEvidence(observed time.Time) bool {
	if !v.Started.After(time.Time{}) || v.Finished.IsZero() || v.Finished.Before(v.Started) || observed.Before(v.Finished) {
		return false
	}
	for _, c := range v.Checks {
		switch c.Name {
		case "manifests":
			if c.Measurements.Compact() != nil || !bytes.Equal(c.Measurements, orderedQualification) {
				return false
			}
		case "oci-packages":
			if !packagePassed(c.Measurements) {
				return false
			}
		}
	}
	return true
}

// qualify.mjs records the owned loopback round trip. This verifies its
// reported invariants only. Never resolve a reference or open a registry.
type packageRecord struct {
	Charts        int    `json:"charts"`
	Reference     string `json:"package"`
	Qualification string `json:"qualificationDigest"`
	Artifacts     map[string]struct {
		Archive string `json:"archive"`
		OCI     string `json:"oci"`
	} `json:"artifacts"`
	Render     bool   `json:"renderCompared"`
	Missing    bool   `json:"missingRejected"`
	Overwrite  bool   `json:"overwriteRejected"`
	Retag      bool   `json:"retagObserved"`
	Preserved  bool   `json:"digestPreserved"`
	Activation string `json:"activation"`
}

func packagePassed(raw jsontext.Value) bool {
	var p packageRecord
	if json.Unmarshal(raw, &p, json.RejectUnknownMembers(true)) != nil ||
		p.Charts != 2 || len(p.Artifacts) != 3 || p.Qualification != "sha256:"+digest(orderedQualification) ||
		!p.Render || !p.Missing || !p.Overwrite || !p.Retag || !p.Preserved || p.Activation != "not-performed" {
		return false
	}
	seen := map[string]bool{}
	for _, role := range []string{"runtime", "data", "envelope"} {
		a := p.Artifacts[role]
		for _, id := range []string{a.OCI, a.Archive} {
			h, ok := strings.CutPrefix(id, "sha256:")
			if !ok || !fingerprint.MatchString(h) || seen[id] {
				return false
			}
			seen[id] = true
		}
	}
	host, ok := strings.CutSuffix(p.Reference, "/fleetiq-deploy/fleetiq-release@"+p.Artifacts["envelope"].OCI)
	addr, err := netip.ParseAddrPort(host)
	return ok && err == nil && addr.Port() != 0 && addr.Addr().String() == "127.0.0.1"
}
