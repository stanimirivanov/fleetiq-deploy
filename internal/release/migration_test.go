package release_test

import (
	"bytes"
	"encoding/json/v2"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stanimirivanov/fleetiq-deploy/internal/verifytest"
)

// Independent native records for one lost reply. Only the reviewed candidate
// bundle is shared with the existing installed release tests.
type migrationCase struct {
	*fixture
	request, intent, observations        obj
	reviewPin, intentPin, observationPin string
}

func migrationFixture(dir, profile string, upgrade bool) *migrationCase {
	f := create(dir, profile, encode(packageReceipt()))
	phases := f.candidate["phases"].([]obj)
	policy := f.candidate["policy"].(obj)
	if profile == "normal" {
		phases = append([]obj{{"name": "migration", "commit": strings.Repeat("1", 40), "tree": strings.Repeat("2", 40)}}, phases...)
		policy["migration"] = "forward-only"
		policy["backup"] = "required"
	}
	var previous any
	prefix := []obj{}
	if upgrade {
		previous = sum([]byte("previous"))
		prefix = []obj{{"name": "maintenance", "commit": strings.Repeat("3", 40), "tree": strings.Repeat("4", 40)}}
		phases = append(prefix, phases...)
		f.review["Current"] = previous
		f.review["TargetState"] = "ready"
		f.candidate["expectedCurrent"] = previous
		policy["mode"] = "upgrade"
	}
	f.candidate["phases"] = phases
	f.review["Phases"] = phases
	pin := f.seal()
	now := time.Now().UTC().Truncate(time.Second)
	r := obj{"format": "fleetiq-release-request.v1", "id": "request-a", "candidate": f.review["Candidate"], "candidateCommit": strings.Repeat("f", 40), "environment": "local", "clusterUid": "cluster-1", "expectedCurrent": previous, "created": now, "expires": now.Add(20 * time.Minute)}
	rd := f.write("request.json", encode(r))
	// Independent values, never aliases of the protected intent.
	identity := func() obj {
		return obj{"request": "request-a", "requestDigest": rd, "candidate": f.review["Candidate"], "principal": "principal-a", "intent": "intent-a", "attempt": "attempt-a", "send": "send-a", "revision": strings.Repeat("1", 40), "cluster": "cluster-1", "database": "db-a", "dataPVC": "data-a", "walPVC": "wal-a", "migration": "1", "checksum": strings.Repeat("a", 96)}
	}
	intent := obj{"format": "fleetiq-migration-intent.v1", "review": pin, "original": identity(), "schema": "schema-2", "reviewedVersion": "rv-7"}
	t := obj{"format": "fleetiq-migration-observations.v1", "intentDigest": sum(encode(intent)),
		"storage":     obj{"cluster": "cluster-1", "database": "db-a", "dataPVC": "data-a", "walPVC": "wal-a"},
		"ledger":      obj{"database": "db-a", "schema": "schema-2", "status": "observed", "rows": []obj{{"version": "1", "checksum": strings.Repeat("a", 96), "success": true}}},
		"transaction": obj{"original": identity(), "atomic": true, "committed": true},
		"progress":    obj{"original": identity(), "active": true, "version": "rv-7", "completed": prefix, "pending": "migration"},
		"takeover": obj{"original": identity(), "replacement": "attempt-b", "approved": true, "validUntil": now.Add(10 * time.Minute),
			"exclusive": true, "fenced": true, "workflowsAccounted": true, "jobsAccounted": true, "podsAccounted": true, "sessionsAccounted": true,
			"preparedAccounted": true, "databaseClosed": true, "launchClosed": true, "activationClosed": true}}
	m := &migrationCase{fixture: f, request: r, intent: intent, observations: t, reviewPin: pin}
	m.sealEvidence()
	return m
}

func (m *migrationCase) sealEvidence() {
	m.intentPin = m.write("intent.json", encode(m.intent))
	m.observations["intentDigest"] = m.intentPin
	m.observationPin = m.write("observations.json", encode(m.observations))
}

func installMigration(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "fleetiq-deploy")
	cmd := exec.Command("go", "build", "-trimpath", "-buildvcs=false", "-o", bin, "../../cmd/fleetiq-deploy")
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatal(err, string(b))
	}
	return bin
}

func (m *migrationCase) read(t *testing.T, bin, mode string, code int) obj {
	t.Helper()
	cmd := exec.Command(bin, "verify", "migration", mode, m.dir, m.reviewPin, m.intentPin, m.observationPin)
	cmd.Dir = t.TempDir()
	cmd.Env = []string{"PATH="}
	var diag bytes.Buffer
	cmd.Stderr = &diag
	raw, err := cmd.Output()
	if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != code {
		t.Fatalf("want exit %d: %v %s %s", code, err, diag.String(), raw)
	}
	if code == 1 {
		if len(raw) != 0 || diag.String() != "migration evidence incomplete\n" {
			t.Fatal("unbounded refusal", string(raw), diag.String())
		}
		return nil
	}
	var result obj
	if diag.Len() != 0 || json.Unmarshal(raw, &result) != nil {
		t.Fatal("bad report", diag.String(), string(raw))
	}
	return result
}

func TestInstalledMigration(t *testing.T) {
	bin := installMigration(t)
	for _, profile := range []string{"normal", "scoped-database"} {
		for _, upgrade := range []bool{false, true} {
			m := migrationFixture(t.TempDir(), profile, upgrade)
			for _, mode := range []string{"attended", "unattended"} {
				got := m.read(t, bin, mode, 0)
				if got["state"] != "matching" || got["authority"] != "current" || got["mode"] != mode || got["profile"] != profile ||
					got["recommendation"] != "propose-completion" || got["nextRead"] != "recheck-request-phase-ledger-fence" ||
					got["review"] != m.reviewPin || got["intentDigest"] != m.intentPin || got["observationsDigest"] != m.observationPin ||
					string(encode(got["reasons"])) != "[]" || !bytes.Equal(encode(got["original"]), encode(m.intent["original"])) ||
					string(encode(got["references"])) != `["intent","ledger","progress","request","review","storage","takeover","transaction"]` ||
					string(encode(got["prohibited"])) != `["job","transaction","migration","progress","phase","ref","activation","publication"]` ||
					string(encode(got["proposal"])) != `{"attempt":"attempt-a","intent":"intent-a","phase":"migration","request":"request-a","version":"rv-7"}` {
					t.Fatalf("unqualified outcome: %s", encode(got))
				}
				m.observations["acknowledgement"] = m.observations["transaction"].(obj)["original"]
				m.sealEvidence()
				withAck := m.read(t, bin, mode, 0)
				if !slices.Contains(withAck["references"].([]any), any("ack")) || !bytes.Equal(encode(withAck["proposal"]), encode(got["proposal"])) {
					t.Fatal("acknowledgement changed proposal", withAck)
				}
				delete(m.observations, "acknowledgement")
				m.sealEvidence()
			}
		}
	}
}

// Apply one independent perturbation to the original observation set and
// restore the exact previous bytes and pin after each refusal.
func TestInstalledMigrationHolds(t *testing.T) {
	bin := installMigration(t)
	for _, mode := range []string{"attended", "unattended"} {
		m := migrationFixture(t.TempDir(), "scoped-database", true)
		control := m.read(t, bin, mode, 0)
		retained := encode(m.observations)
		for _, tc := range []struct {
			name, state, next, reason string
			change                    func(obj)
		}{
			{"db", "conflicting", "compare-ledger", "changed.storage.database", func(o obj) { o["storage"].(obj)["database"] = "db-b" }},
			{"data", "conflicting", "compare-ledger", "changed.storage.data-pvc", func(o obj) { o["storage"].(obj)["dataPVC"] = "data-b" }},
			{"wal", "conflicting", "compare-ledger", "changed.storage.wal-pvc", func(o obj) { o["storage"].(obj)["walPVC"] = "wal-b" }},
			{"cluster", "conflicting", "compare-ledger", "changed.storage.cluster", func(o obj) { o["storage"].(obj)["cluster"] = "cluster-b" }},
			{"schema-only", "inconclusive", "read-transaction-attribution", "missing.ledger.row", func(o obj) { delete(o, "transaction"); delete(o["ledger"].(obj), "rows") }},
			{"hidden-ledger", "inconclusive", "repeat-ledger-read", "interrupted", func(o obj) { delete(o, "ledger") }},
			{"send-as-replacement", "matching", "verify-takeover", "missing.replacement", func(o obj) {
				o["takeover"].(obj)["replacement"] = "send-a"
			}},
			{"interrupted-no-attempt", "inconclusive", "read-transaction-attribution", "missing.transaction.attempt", func(o obj) {
				o["ledger"].(obj)["status"] = "interrupted"
				delete(o["transaction"].(obj)["original"].(obj), "attempt")
			}},
			{"interrupted-no-intent", "inconclusive", "read-transaction-attribution", "missing.transaction.intent", func(o obj) {
				o["ledger"].(obj)["status"] = "interrupted"
				delete(o["transaction"].(obj)["original"].(obj), "intent")
			}},
			{"interrupted-foreign-schema", "conflicting", "compare-ledger", "changed.ledger.schema", func(o obj) {
				o["ledger"] = obj{"status": "interrupted", "schema": "other", "database": "db-a"}
			}},
			{"absent-foreign-schema", "conflicting", "compare-ledger", "changed.ledger.schema", func(o obj) {
				delete(o, "transaction")
				o["ledger"] = obj{"status": "absent", "schema": "other", "database": "db-a"}
			}},
			{"failed-unversioned", "conflicting", "compare-ledger", "changed.ledger.success", func(o obj) {
				o["ledger"].(obj)["rows"] = []obj{{"success": false}}
			}},
			{"interrupted", "inconclusive", "repeat-ledger-read", "interrupted", func(o obj) { o["ledger"].(obj)["status"] = "interrupted" }},
			{"absent", "missing", "read-commit-history", "absent", func(o obj) { delete(o, "transaction"); o["ledger"] = obj{"status": "absent", "database": "db-a"} }},
			{"disappeared", "conflicting", "compare-ledger", "changed.existence", func(o obj) {
				delete(o, "transaction")
				o["previouslyVerified"] = true
				o["ledger"] = obj{"status": "absent", "database": "db-a"}
			}},
			{"partial-transaction", "inconclusive", "read-transaction-attribution", "missing.transaction.atomic", func(o obj) { delete(o["transaction"].(obj), "atomic") }},
			{"reply-only", "inconclusive", "read-transaction-attribution", "missing.transaction", func(o obj) { o["acknowledgement"] = o["transaction"].(obj)["original"]; delete(o, "transaction") }},
			{"lost-intent", "inconclusive", "read-transaction-attribution", "missing.transaction.intent", func(o obj) { delete(o["transaction"].(obj)["original"].(obj), "intent") }},
			{"changed-ledger", "conflicting", "compare-ledger", "changed.ledger.checksum", func(o obj) { o["ledger"].(obj)["rows"].([]any)[0].(obj)["checksum"] = strings.Repeat("b", 96) }},
			{"duplicate", "conflicting", "compare-ledger", "changed.ledger.duplicate", func(o obj) { l := o["ledger"].(obj); rows := l["rows"].([]any); l["rows"] = append(rows, rows[0]) }},
			{"failed", "conflicting", "compare-ledger", "changed.ledger.success", func(o obj) { o["ledger"].(obj)["rows"].([]any)[0].(obj)["success"] = false }},
			{"foreign-attempt", "conflicting", "compare-ledger", "changed.transaction.attempt", func(o obj) { o["transaction"].(obj)["original"].(obj)["attempt"] = "attempt-b" }},
			{"foreign-with-gap", "conflicting", "compare-protected-request", "missing.version", func(o obj) { p := o["progress"].(obj); p["original"].(obj)["database"] = "db-b"; delete(p, "version") }},
			{"missing-progress", "matching", "read-protected-progress", "missing.progress", func(o obj) { delete(o, "progress") }},
			{"unconfirmed-active", "matching", "read-protected-progress", "missing.active", func(o obj) { delete(o["progress"].(obj), "active") }},
			{"stale-nonpending", "matching", "read-protected-progress", "stale.version", func(o obj) { p := o["progress"].(obj); p["version"] = "rv-8"; p["pending"] = "activation" }},
			{"terminal-stale", "matching", "compare-protected-request", "terminal", func(o obj) { p := o["progress"].(obj); p["active"] = false; p["version"] = "rv-8" }},
			{"wrong-prefix", "matching", "compare-protected-request", "phase.prefix", func(o obj) { o["progress"].(obj)["completed"].([]any)[0].(obj)["tree"] = strings.Repeat("9", 40) }},
			{"replacement-reuses-original", "matching", "verify-takeover", "missing.replacement", func(o obj) { o["takeover"].(obj)["replacement"] = "attempt-a" }},
			{"expired", "matching", "verify-takeover", "missing.approval", func(o obj) { o["takeover"].(obj)["validUntil"] = "2000-01-01T00:00:00Z" }},
			{"fence", "matching", "verify-takeover", "missing.fence", func(o obj) { delete(o["takeover"].(obj), "fenced") }},
			{"uncertain-prepared", "matching", "verify-takeover", "missing.prepared", func(o obj) { delete(o["takeover"].(obj), "preparedAccounted") }},
			{"database-open", "matching", "verify-takeover", "missing.database-closed", func(o obj) { o["takeover"].(obj)["databaseClosed"] = false }},
		} {
			t.Run(mode+"/"+tc.name, func(t *testing.T) {
				var changed obj
				must(json.Unmarshal(retained, &changed))
				tc.change(changed)
				m.observationPin = m.write("observations.json", encode(changed))
				got := m.read(t, bin, mode, 3)
				if got["state"] != tc.state || got["nextRead"] != tc.next || got["recommendation"] != "hold" || got["authority"] != "held" ||
					got["proposal"] != nil || !slices.Contains(got["reasons"].([]any), any(tc.reason)) ||
					!bytes.Equal(encode(got["original"]), encode(m.intent["original"])) || got["observationsDigest"] != m.observationPin || len(got["references"].([]any)) == 0 {
					t.Errorf("%s", encode(got))
				}
				m.observationPin = m.write("observations.json", retained)
				if restored := m.read(t, bin, mode, 0); !bytes.Equal(encode(restored), encode(control)) {
					t.Fatal("failed restoration")
				}
			})
		}
	}
}

// Refuse substitutions even with freshly recomputed outer digests.
func TestMigrationBoundaries(t *testing.T) {
	bin := installMigration(t)
	for _, tc := range []struct {
		name   string
		change func(*migrationCase)
	}{
		{"altered-review", func(m *migrationCase) { m.reviewPin = m.observationPin }},
		{"intent-as-observations", func(m *migrationCase) { m.observationPin = m.intentPin }},
		{"substituted-request", func(m *migrationCase) {
			m.request["candidateCommit"] = strings.Repeat("3", 40)
			m.intent["original"].(obj)["requestDigest"] = m.write("request.json", encode(m.request))
			m.sealEvidence()
		}},
		{"wrong-phase-revision", func(m *migrationCase) {
			m.intent["original"].(obj)["revision"] = strings.Repeat("d", 40)
			m.sealEvidence()
		}},
		{"wrong-inventory", func(m *migrationCase) {
			m.intent["original"].(obj)["checksum"] = strings.Repeat("b", 96)
			m.sealEvidence()
		}},
		{"wrong-intent-link", func(m *migrationCase) {
			m.observations["intentDigest"] = m.reviewPin
			m.observationPin = m.write("observations.json", encode(m.observations))
		}},
		{"unknown-action", func(m *migrationCase) { m.observations["retry"] = true; m.sealEvidence() }},
		{"duplicate-key", func(m *migrationCase) {
			raw := encode(m.observations)
			m.observationPin = m.write("observations.json", append([]byte(`{"progress":null,`), raw[1:]...))
		}},
		{"unknown-status", func(m *migrationCase) { m.observations["ledger"].(obj)["status"] = "ready"; m.sealEvidence() }},
		{"symlink", func(m *migrationCase) {
			p := filepath.Join(m.dir, "intent.json")
			must(os.Rename(p, p+".link"))
			must(os.Symlink(p+".link", p))
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := migrationFixture(t.TempDir(), "scoped-database", false)
			tc.change(m)
			m.read(t, bin, "unattended", 1)
		})
	}
	m := migrationFixture(t.TempDir(), "normal", false)
	m.intent["reviewedVersion"] = ""
	m.sealEvidence()
	if got := m.read(t, bin, "attended", 3); got["nextRead"] != "read-protected-progress" || got["state"] != "matching" || got["proposal"] != nil {
		t.Fatal(got)
	}
	m.intent["reviewedVersion"] = "rv-7"
	m.sealEvidence()
	m.read(t, bin, "attended", 0)
}

func TestMigrationDelivery(t *testing.T) {
	bin := installMigration(t)
	m := migrationFixture(t.TempDir(), "normal", false)
	check := func(code int) {
		for _, mode := range []string{"attended", "unattended"} {
			verifytest.CheckDelivery(t, bin, code, "verify", "migration", mode, m.dir, m.reviewPin, m.intentPin, m.observationPin)
		}
	}
	check(0)
	delete(m.observations, "ledger")
	m.sealEvidence()
	check(3)
}
