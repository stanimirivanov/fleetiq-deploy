package fleetiq.minimal_demo.replay

claim_lease_ms := 30000

phases := {
	"expected",
	"accepted",
	"ingest-stopped",
	"replay-claimed",
	"replay-stopped",
	"completed",
	"foreign-before",
	"foreign-after",
}

phase_name(path) := name if {
	parts := split(path, "/")
	file := parts[count(parts) - 1]
	endswith(file, ".json")
	name := trim_suffix(file, ".json")
}

samples := {phase_name(sample.path): sample.contents |
	some sample in input
	is_object(sample.contents)
}

valid_inputs if {
	is_array(input)
	count(input) == count(phases)
	object.keys(samples) == phases
	regex.match("^[a-f0-9]{64}$", samples.expected.executionSha)
}

deny_inventory contains "Expected producer fingerprint and seven named installed replay samples are required" if not valid_inputs

deny_ingest contains "The accepted turn changed across ingestion interruption" if {
	valid_inputs
	not retained_ingestion
}

deny_replay contains "The first replay claim or second interruption did not preserve the expected lease and turn" if {
	valid_inputs
	not retained_replay
}

deny_completion contains "Replay did not complete the exact checkpoint after the interrupted lease expired" if {
	valid_inputs
	not completed_replay
}

deny_isolation contains "An eligible incompatible replay turn was not proven untouched" if {
	valid_inputs
	not incompatible_untouched
}

same_turn(a, b) if {
	a.databaseOid == b.databaseOid
	a.turn == b.turn
	a.sequence == b.sequence
	a.fingerprint == b.fingerprint
}

pending(sample) if {
	sample.accepted == true
	sample.status == "pending"
	sample.decoded == false
	sample.checkpoint == sample.sequence - 1
}

replay_state(sample) := object.filter(sample, ["generation", "attempts", "leaseUntilMs", "checkpoint", "status", "decoded"])

claimed_at(sample) := sample.leaseUntilMs - claim_lease_ms

retained_ingestion if {
	accepted := samples.accepted
	stopped := samples["ingest-stopped"]
	accepted.fingerprint == samples.expected.executionSha
	same_turn(accepted, stopped)
	pending(accepted)
	accepted.policyOne == true
	accepted.paused == false
	accepted.generation > 0
	accepted.attempts == 1
	accepted.leaseUntilMs > accepted.sampledAtMs
	pending(stopped)
	replay_state(stopped) == replay_state(accepted)
	stopped.sampledAtMs >= accepted.sampledAtMs
}

retained_replay if {
	accepted := samples.accepted
	ingest := samples["ingest-stopped"]
	claimed := samples["replay-claimed"]
	stopped := samples["replay-stopped"]
	same_turn(accepted, claimed)
	same_turn(accepted, stopped)
	pending(claimed)
	claimed.generation == ingest.generation + 1
	claimed.attempts == ingest.attempts + 1
	claimed_at(claimed) >= ingest.leaseUntilMs
	claimed.sampledAtMs >= claimed_at(claimed)
	claimed.sampledAtMs >= ingest.sampledAtMs
	claimed.leaseUntilMs > claimed.sampledAtMs
	pending(stopped)
	replay_state(stopped) == replay_state(claimed)
	stopped.sampledAtMs >= claimed.sampledAtMs
}

completed_replay if {
	completed := samples.completed
	stopped := samples["replay-stopped"]
	same_turn(samples.accepted, completed)
	completed.accepted == true
	completed.status == "completed"
	completed.decoded == true
	completed.checkpoint == completed.sequence
	completed.generation == stopped.generation + 1
	completed.attempts == stopped.attempts + 1
	claimed_at(completed) >= stopped.leaseUntilMs
	completed.sampledAtMs >= claimed_at(completed)
	completed.sampledAtMs >= stopped.sampledAtMs
}

incompatible_untouched if {
	before := samples["foreign-before"]
	after := samples["foreign-after"]
	before.databaseOid == samples.accepted.databaseOid
	before.turn != samples.accepted.turn
	regex.match("^[a-f0-9]{64}$", before.fingerprint)
	before.fingerprint != samples.expected.executionSha
	pending(before)
	before.policyOne == true
	before.paused == false
	before.attempts < 3
	eligible_lease(before)
	before.sampledAtMs <= samples["replay-claimed"].sampledAtMs
	after.sampledAtMs >= samples.completed.sampledAtMs
	same_turn(before, after)
	pending(after)
	after.policyOne == true
	after.paused == false
	replay_state(before) == replay_state(after)
}

eligible_lease(sample) if sample.leaseUntilMs == null

eligible_lease(sample) if {
	is_number(sample.leaseUntilMs)
	sample.leaseUntilMs <= sample.sampledAtMs
}
