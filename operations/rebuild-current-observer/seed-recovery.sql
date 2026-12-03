-- Opt-in synthetic fixture for a separately authorized disposable target.
-- Provision both tenants through the authenticated administration API first.
\set ON_ERROR_STOP on
BEGIN;
\ir recovery-target.sql
SELECT pg_advisory_xact_lock(120, 1);

DO $$
DECLARE fixture_tenant text;
        observation record;
BEGIN
  FOREACH fixture_tenant IN ARRAY current_setting('fleetiq.recovery_tenants')::text[] LOOP
    -- Provisioning supplies the normal tenant administrator and audit evidence.
    PERFORM FROM metadata.tenants t JOIN identity.tenant_provisionings p USING (tenant_id)
    WHERE t.tenant_id = fixture_tenant AND p.provisioning_id = fixture_tenant AND t.is_active
    FOR UPDATE OF t;
    IF NOT FOUND
        OR EXISTS (SELECT FROM identity.tenant_access_changes WHERE tenant_id = fixture_tenant)
        OR EXISTS (SELECT FROM identity.tenant_lifecycle_changes WHERE tenant_id = fixture_tenant)
        OR EXISTS (SELECT FROM metadata.property_definitions WHERE tenant_id = fixture_tenant)
        OR EXISTS (SELECT FROM metadata.asset_type_definitions WHERE tenant_id = fixture_tenant)
        OR EXISTS (SELECT FROM metadata.assets WHERE tenant_id = fixture_tenant)
        OR EXISTS (SELECT FROM metadata.signal_bindings WHERE tenant_id = fixture_tenant)
        OR EXISTS (SELECT FROM ingestion.accepted_messages WHERE tenant_id = fixture_tenant)
        OR EXISTS (SELECT FROM projection.tenant_heads WHERE tenant_id = fixture_tenant)
    THEN RAISE EXCEPTION 'Recovery requires an active, provisioned and unused synthetic tenant: %', fixture_tenant; END IF;

    INSERT INTO metadata.property_definitions (tenant_id, property_id, version, display_name, value_kind, canonical_unit)
    VALUES (fixture_tenant, 'electrical.voltage', 1, 'Voltage', 'integer', 'volt');
    INSERT INTO metadata.asset_type_definitions (tenant_id, type_id, version, display_name, property_count)
    VALUES (fixture_tenant, 'equipment', 1, 'Equipment', 1);
    INSERT INTO metadata.asset_type_properties (tenant_id, type_id, type_version, property_id, property_version, property_ordinal)
    VALUES (fixture_tenant, 'equipment', 1, 'electrical.voltage', 1, 1);
    INSERT INTO metadata.assets (tenant_id, asset_id, type_id, type_version, display_name)
    VALUES (fixture_tenant, 'device', 'equipment', 1, 'Synthetic device'),
           (fixture_tenant, 'asset', 'equipment', 1, 'Synthetic asset');
    INSERT INTO metadata.communication_devices (tenant_id, device_asset_id)
    VALUES (fixture_tenant, 'device');
    INSERT INTO metadata.device_endpoints (tenant_id, device_asset_id, endpoint_id, endpoint_kind_id, display_name, endpoint_ordinal)
    VALUES (fixture_tenant, 'device', 'main', 'can', 'Synthetic CAN', 1);
    INSERT INTO metadata.signal_bindings (tenant_id, binding_id, latest_revision)
    VALUES (fixture_tenant, 'voltage', 1);
    INSERT INTO metadata.signal_binding_revisions (tenant_id, binding_id, revision, recorded_at_ms,
        source_device_asset_id, source_endpoint_id, source_signal_id, target_asset_id, target_property_id,
        target_property_version, effective_start_ms)
    VALUES (fixture_tenant, 'voltage', 1, 100, 'device', 'main', 'voltage', 'asset', 'electrical.voltage', 1, 0);

    FOR observation IN
      SELECT * FROM (VALUES ('old', 1000, 111), ('new', 2000, 222)) AS sample(message, event_ms, volts)
    LOOP
      INSERT INTO ingestion.accepted_messages (tenant_id, message_id, device_asset_id, protocol_package_id,
          protocol_package_version, received_at_ms, payload)
      VALUES (fixture_tenant, observation.message, 'device', 'vendor.fixture', '1', observation.event_ms, 'synthetic'::bytea);
      INSERT INTO ingestion.decoded_message_results (tenant_id, message_id, protocol_package_id,
          protocol_package_version, observation_count)
      VALUES (fixture_tenant, observation.message, 'vendor.fixture', '1', 1);
      INSERT INTO ingestion.decoded_observations (tenant_id, message_id, protocol_package_id,
          protocol_package_version, output_index, endpoint_id, signal_id, device_recorded_at_ms,
          value_kind, value_integer, source_unit, quality)
      VALUES (fixture_tenant, observation.message, 'vendor.fixture', '1', 0, 'main', 'voltage', observation.event_ms, 'integer', observation.volts, 'volt', 'good');
    END LOOP;
  END LOOP;
END $$;
COMMIT;
