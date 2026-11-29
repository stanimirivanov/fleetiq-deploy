package fleetiq.minimal_demo.semantics

claim_lease_ms := 30000

phases := {
	"semantic-selected",
	"semantic-stopped",
	"history-completed",
	"projection-blocked",
	"projection-stopped",
	"projected",
	"no-binding-before",
	"no-binding-after",
	"newly-bound-projected",
	"ambiguous-before",
	"ambiguous-after",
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
	every sample in samples {
		valid_sample(sample)
		sample.databaseOid == samples.projected.databaseOid
	}
	fixture_sources := {
		samples.projected.source,
		samples["no-binding-before"].source,
		samples["ambiguous-before"].source,
		samples["newly-bound-projected"].source,
	}
	count(fixture_sources) == 4
}

valid_sample(sample) if {
	is_number(sample.databaseOid)
	sample.databaseOid > 0
	regex.match("^[a-f0-9]{64}$", sample.source)
	regex.match("^[a-f0-9]{64}$", sample.expectation)
	regex.match("^[a-f0-9]{64}$", sample.sourceSignal)
	sample.bindingCandidateCount in {0, 1, 2}
	sample.semanticSessions in {0, 1, 2, 3, 4}
	sample.projectionSessions in {0, 1, 2}
	sample.semanticLockWaiters in {0, 1}
	sample.projectionLockWaiters in {0, 1}
	sample.semanticLockWaiters <= sample.semanticSessions
	sample.projectionLockWaiters <= sample.projectionSessions
	sample.tenantActive == true
	sample.policyVersion == 1
	sample.eventTimeBasis in {"device_recorded", "received_at"}
	is_number(sample.knownAtMs)
	is_number(sample.sampledAtMs)
	sample.knownAtMs <= sample.sampledAtMs
	is_number(sample.semanticGeneration)
	sample.semanticGeneration >= 1
	sample.semanticGeneration <= 3
	is_number(sample.semanticLeaseUntilMs)
	claim_started_at(sample) >= sample.knownAtMs
	sample.sampledAtMs >= claim_started_at(sample)
}

deny_inventory contains "Eleven exact installed samples on one active target are required" if not valid_inputs

deny_selection contains "The semantic stop did not retain the committed selection and its original lease" if {
	valid_inputs
	not selection_survived
}

deny_history contains "Semantic recovery did not append the original attributed change after lease expiry and correction" if {
	valid_inputs
	not history_committed
}

deny_projection contains "Projection interruption and exact current winner progress were not established independently" if {
	valid_inputs
	not projection_completed
}

deny_no_binding contains "The source without a binding did not retain its unresolved outcome across later commissioning" if {
	valid_inputs
	not no_binding_retained
}

deny_ambiguous contains "The ambiguous source did not retain its unresolved outcome" if {
	valid_inputs
	not ambiguity_retained
}

same_source(a, b) if {
	a.source == b.source
	a.sourceSignal == b.sourceSignal
	a.expectation == b.expectation
	a.eventTimeBasis == b.eventTimeBasis
	a.knownAtMs == b.knownAtMs
	b.sampledAtMs > a.sampledAtMs
}

semantic_state(sample) := object.filter(sample, [
	"semanticStatus", "semanticReason", "semanticGeneration", "semanticLeaseUntilMs",
	"selected", "bindingRevision", "historyCount", "attributed", "changeFingerprint",
])

projection_head(sample) := object.filter(sample, [
	"projectionGeneration", "projectionRevision", "projectionProcessedCount",
])

claim_started_at(sample) := sample.semanticLeaseUntilMs - claim_lease_ms

no_attribution(sample) if {
	sample.historyCount == 0
	sample.attributed == false
	sample.changeFingerprint == null
	sample.projectionPending == false
	sample.currentMatches == false
}

expected_binding_applies(sample) if {
	sample.expectedBindingSourceSignal == sample.sourceSignal
	sample.expectedBindingEffective == true
}

selected(sample) if {
	expected_binding_applies(sample)
	sample.bindingCandidateCount == 1
	sample.selected == true
	regex.match("^[1-9][0-9]*$", sample.bindingRevision)
	sample.semanticReason == null
}

selection_survived if {
	before := samples["semantic-selected"]
	stopped := samples["semantic-stopped"]
	same_source(before, stopped)
	before.semanticSessions > 0
	before.semanticLockWaiters == 1
	before.projectionSessions == 0
	stopped.semanticSessions == 0
	stopped.projectionSessions == 0
	selected(before)
	before.semanticStatus == "pending"
	before.semanticGeneration == 1
	before.semanticLeaseUntilMs > before.sampledAtMs
	no_attribution(before)
	no_attribution(stopped)
	semantic_state(before) == semantic_state(stopped)
}

attributed(sample) if {
	selected(sample)
	sample.attributed == true
	sample.historyCount == 1
	regex.match("^[a-f0-9]{64}$", sample.changeFingerprint)
	sample.semanticStatus == "completed"
}

queued_for_projection(sample) if {
	sample.projectionPending == true
	sample.currentMatches == false
	sample.currentPresent == false
	regex.match("^[1-9][0-9]*$", sample.projectionGeneration)
	regex.match("^(0|[1-9][0-9]*)$", sample.projectionRevision)
	regex.match("^(0|[1-9][0-9]*)$", sample.projectionProcessedCount)
}

history_committed if {
	before := samples["semantic-selected"]
	stopped := samples["semantic-stopped"]
	history := samples["history-completed"]
	same_source(stopped, history)
	history.semanticSessions > 0
	history.semanticLockWaiters == 0
	history.projectionSessions == 0
	attributed(history)
	history.bindingRevision == before.bindingRevision
	history.semanticGeneration == stopped.semanticGeneration + 1
	claim_started_at(history) >= stopped.semanticLeaseUntilMs
	to_number(history.latestBindingRevision) > to_number(before.bindingRevision)
	history.latestBindingRecordedAtMs > stopped.sampledAtMs
	history.latestBindingRecordedAtMs <= claim_started_at(history)
	queued_for_projection(history)
}

projection_completed if {
	history := samples["history-completed"]
	blocked := samples["projection-blocked"]
	stopped := samples["projection-stopped"]
	projected := samples.projected
	same_source(history, blocked)
	same_source(blocked, stopped)
	same_source(stopped, projected)
	blocked.semanticSessions == 0
	blocked.projectionSessions > 0
	blocked.projectionLockWaiters == 1
	stopped.semanticSessions == 0
	stopped.projectionSessions == 0
	projected.semanticSessions == 0
	projected.projectionSessions > 0
	projected.projectionLockWaiters == 0
	attributed(blocked)
	attributed(stopped)
	attributed(projected)
	queued_for_projection(blocked)
	queued_for_projection(stopped)
	semantic_state(history) == semantic_state(blocked)
	semantic_state(blocked) == semantic_state(stopped)
	semantic_state(stopped) == semantic_state(projected)
	projection_head(history) == projection_head(blocked)
	projection_head(blocked) == projection_head(stopped)
	projected.projectionPending == false
	projected.currentMatches == true
	projected.currentPresent == true
	projected.projectionGeneration == stopped.projectionGeneration
	to_number(projected.projectionRevision) == to_number(stopped.projectionRevision) + 1
	to_number(projected.projectionProcessedCount) == to_number(stopped.projectionProcessedCount) + 1
}

unresolved_retained(before, after, reason) if {
	same_source(before, after)
	before.semanticStatus == "unresolved"
	before.semanticReason == reason
	before.selected == false
	before.bindingRevision == null
	no_attribution(before)
	no_attribution(after)
	semantic_state(before) == semantic_state(after)
}

no_binding_retained if {
	before := samples["no-binding-before"]
	after := samples["no-binding-after"]
	unresolved_retained(before, after, "no_binding")
	before.bindingCandidateCount == 0
	after.bindingCandidateCount == 0
	before.expectedBindingSourceSignal == null
	before.expectedBindingEffective == false
	before.latestBindingRevision == null
	before.latestBindingRecordedAtMs == null
	expected_binding_applies(after)
	regex.match("^[1-9][0-9]*$", after.latestBindingRevision)
	after.latestBindingRecordedAtMs > before.sampledAtMs
	control := samples["newly-bound-projected"]
	control.expectation == before.expectation
	control.sourceSignal == before.sourceSignal
	control.bindingRevision == after.latestBindingRevision
	control.latestBindingRevision == after.latestBindingRevision
	control.latestBindingRecordedAtMs == after.latestBindingRecordedAtMs
	control.knownAtMs >= after.latestBindingRecordedAtMs
	control.sampledAtMs < after.sampledAtMs
	attributed(control)
	control.projectionPending == false
	control.currentMatches == true
	control.currentPresent == true
}

ambiguity_retained if {
	before := samples["ambiguous-before"]
	after := samples["ambiguous-after"]
	unresolved_retained(before, after, "ambiguous")
	before.bindingCandidateCount == 2
	after.bindingCandidateCount == 2
	expected_binding_applies(before)
	expected_binding_applies(after)
	regex.match("^[1-9][0-9]*$", before.latestBindingRevision)
	before.latestBindingRecordedAtMs <= before.knownAtMs
}
