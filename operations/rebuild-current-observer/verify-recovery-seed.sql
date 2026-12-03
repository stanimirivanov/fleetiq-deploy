-- Read-only pre-fence check after the real semantic worker processes the fixture.
\set ON_ERROR_STOP on
BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY;
\ir recovery-target.sql

DO $$
DECLARE fixture_tenant text;
BEGIN
  FOREACH fixture_tenant IN ARRAY current_setting('fleetiq.recovery_tenants')::text[] LOOP
    IF NOT EXISTS (
      SELECT FROM projection.tenant_heads JOIN metadata.tenants USING (tenant_id)
      WHERE tenant_id = fixture_tenant AND is_active
        AND (generation, revision, processed_count) = (1, 0, 0)
    ) OR EXISTS (SELECT FROM projection.current_properties WHERE tenant_id = fixture_tenant)
      OR (SELECT count(*) FROM ingestion.accepted_messages WHERE tenant_id = fixture_tenant) <> 2
      OR (SELECT count(*) FROM history.semantic_work WHERE tenant_id = fixture_tenant) <> 2
      OR (SELECT count(*) FROM history.asset_property_changes WHERE tenant_id = fixture_tenant) <> 2
      OR (SELECT count(*) FROM projection.pending_changes WHERE tenant_id = fixture_tenant) <> 2
    THEN RAISE EXCEPTION 'Expected exactly two interpreted and still unprojected recovery inputs: %', fixture_tenant; END IF;

    IF (
      SELECT count(*)
      FROM (VALUES ('old', 1000, 111), ('new', 2000, 222)) AS sample(message, event_ms, volts)
      JOIN ingestion.accepted_messages a ON a.tenant_id = fixture_tenant AND a.message_id = sample.message
      JOIN ingestion.decoded_message_results r USING (tenant_id, message_id, protocol_package_id, protocol_package_version)
      JOIN ingestion.decoded_observations d USING (tenant_id, message_id, protocol_package_id, protocol_package_version)
      JOIN history.semantic_work w USING (tenant_id, message_id, protocol_package_id, protocol_package_version, output_index)
      JOIN history.asset_property_changes h USING (tenant_id, message_id, protocol_package_id, protocol_package_version,
                                                  output_index, binding_id, binding_revision, event_time_basis)
      JOIN projection.pending_changes q USING (tenant_id, message_id, protocol_package_id, protocol_package_version,
                                               output_index, binding_id, binding_revision, event_time_basis)
      JOIN metadata.signal_binding_revisions b ON (b.tenant_id, b.binding_id, b.revision) =
                                                (h.tenant_id, h.binding_id, h.binding_revision)
      WHERE (a.device_asset_id, a.protocol_package_id, a.protocol_package_version, a.received_at_ms, a.payload) =
            ('device', 'vendor.fixture', '1', sample.event_ms, 'synthetic'::bytea)
        AND r.observation_count = 1
        AND (d.output_index, d.endpoint_id, d.signal_id, d.device_recorded_at_ms, d.value_kind, d.value_integer,
             d.source_unit, d.quality) = (0, 'main', 'voltage', sample.event_ms, 'integer', sample.volts, 'volt', 'good')
        AND w.status = 'completed' AND w.policy_version = 1
        AND (h.binding_id, h.binding_revision, h.event_time_basis, h.event_at_ms,
             h.resolution_effective_at_ms, h.resolution_known_at_ms) =
            ('voltage', 1, 'device_recorded', sample.event_ms, sample.event_ms, w.known_at_ms)
        AND (b.source_device_asset_id, b.source_endpoint_id, b.source_signal_id, b.target_asset_id,
             b.target_property_id, b.target_property_version, b.recorded_at_ms, b.effective_start_ms) =
            ('device', 'main', 'voltage', 'asset', 'electrical.voltage', 1, 100, 0)
    ) <> 2 THEN RAISE EXCEPTION 'Recovery semantic provenance differs from the reviewed fixture: %', fixture_tenant; END IF;
  END LOOP;
END $$;
COMMIT;
\echo Recovery seed verified for both synthetic tenants
