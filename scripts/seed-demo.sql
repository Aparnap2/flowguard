-- Idempotent local demo seed for FlowGuard (Retail Fulfillment scenario).
-- Run manually against a local dev database only:
--   docker exec -i flowguard-db-1 psql -U flowguard -d flowguard < scripts/seed-demo.sql

DO $$
DECLARE
    v_contract_id uuid := '11111111-1111-1111-1111-111111111101';
    v_cv1_id      uuid := '11111111-1111-1111-1111-111111111201';
    v_run_pass_id uuid := '11111111-1111-1111-1111-111111111301';
    v_run_fail_id uuid := '11111111-1111-1111-1111-111111111302';

    v_evt_201     uuid := '22222222-2222-2222-2222-222222222201';
    v_evt_202     uuid := '22222222-2222-2222-2222-222222222202';
    v_evt_203     uuid := '22222222-2222-2222-2222-222222222203';
    v_evt_dlq     uuid := '22222222-2222-2222-2222-222222222204';

    v_op_201      uuid := '33333333-3333-3333-3333-333333333201';
    v_op_202      uuid := '33333333-3333-3333-3333-333333333202';
    v_op_203      uuid := '33333333-3333-3333-3333-333333333203';

    v_eff_courier uuid := '44444444-4444-4444-4444-444444444201';
    v_eff_video   uuid := '44444444-4444-4444-4444-444444444202';
    v_eff_billing uuid := '44444444-4444-4444-4444-444444444203';

    v_crun_202    uuid := '55555555-5555-5555-5555-555555555202';
    v_now         timestamptz := now();
BEGIN
    -- Contract & Test Lab
    INSERT INTO contracts (id, name, description, workflow_external_id, latest_version)
    VALUES (
        v_contract_id,
        'Retail Fulfillment Order Invariant',
        'Verifies order shape, courier AWB, packing video ref, and positive invoice total.',
        'yF6DceCAj3mzVRtq',
        1
    ) ON CONFLICT (id) DO NOTHING;

    INSERT INTO contract_versions (id, contract_id, version, rules, content_hash)
    VALUES (
        v_cv1_id,
        v_contract_id,
        1,
        '[{"id":"order-shape","kind":"schema","schema":{"type":"object","required":["order_id","courier_awb","packing_video_ref","invoice_total"]}},{"id":"positive-total","kind":"business_rule","conditions":[{"path":"invoice_total","op":"gt","value":0}]}]'::jsonb,
        'demo-sha256-retail-v1'
    ) ON CONFLICT (id) DO NOTHING;

    INSERT INTO contract_runs (id, contract_id, contract_version_id, passed, regression, input_sample, output_sample, summary, created_at)
    VALUES (
        v_run_pass_id, v_contract_id, v_cv1_id, true, false,
        '{"order_id":"ORD-201"}'::jsonb,
        '{"order_id":"ORD-201","courier_awb":"AWB-9001","packing_video_ref":"vid_201","invoice_total":150}'::jsonb,
        '2/2 rules passed',
        v_now - interval '25 minutes'
    ) ON CONFLICT (id) DO NOTHING;

    INSERT INTO contract_runs (id, contract_id, contract_version_id, passed, regression, regressed_from_run_id, input_sample, output_sample, summary, created_at)
    VALUES (
        v_run_fail_id, v_contract_id, v_cv1_id, false, true, v_run_pass_id,
        '{"order_id":"ORD-202"}'::jsonb,
        '{"order_id":"ORD-202","courier_awb":"AWB-9002","invoice_total":0}'::jsonb,
        '2/2 rules failed (regression detected)',
        v_now - interval '8 minutes'
    ) ON CONFLICT (id) DO NOTHING;

    -- Event Inbox (processed, retry_wait, dead_letter)
    INSERT INTO event_inbox (id, source, source_instance_id, source_event_id, event_type, workflow_external_id, execution_external_id, occurred_at, received_at, payload, status, attempts, max_attempts, processed_at)
    VALUES
        (v_evt_201, 'n8n', 'flowbench', 'exec-183', 'execution.succeeded', 'yF6DceCAj3mzVRtq', '183', v_now - interval '24 minutes', v_now - interval '24 minutes', '{"business_key":"ORD-201"}'::jsonb, 'processed', 1, 5, v_now - interval '23 minutes'),
        (v_evt_202, 'n8n', 'flowbench', 'exec-184', 'execution.succeeded', 'R3Pg6MhvJLwAklPD', '184', v_now - interval '10 minutes', v_now - interval '10 minutes', '{"business_key":"ORD-202"}'::jsonb, 'processed', 1, 5, v_now - interval '9 minutes'),
        (v_evt_203, 'n8n', 'flowbench', 'exec-181', 'execution.timeout', 'rchv01zH6keHFE1G', '181', v_now - interval '5 minutes', v_now - interval '5 minutes', '{"business_key":"ORD-203","error":"upstream timeout"}'::jsonb, 'retry_wait', 2, 5, NULL),
        (v_evt_dlq, 'n8n', 'flowbench', 'exec-bad-99', 'execution.failed', 'rchv01zH6keHFE1G', '99', v_now - interval '40 minutes', v_now - interval '40 minutes', '{"business_key":"ORD-199"}'::jsonb, 'dead_letter', 5, 5, NULL)
    ON CONFLICT (source, source_instance_id, source_event_id) DO NOTHING;

    UPDATE event_inbox SET last_error = 'malformed payload: missing customer_id' WHERE id = v_evt_dlq;

    -- Business Operations (verified, partially_completed, unknown)
    INSERT INTO business_operations (id, contract_id, operation_type, business_key, state, outcome_summary, version, correlation_id, opened_at, closed_at, updated_at)
    VALUES
        (v_op_201, v_contract_id, 'retail.fulfillment', 'ORD-201', 'verified', '3/3 external effects confirmed', 5, 'corr-ord-201', v_now - interval '24 minutes', v_now - interval '22 minutes', v_now - interval '22 minutes'),
        (v_op_202, v_contract_id, 'retail.fulfillment', 'ORD-202', 'partially_completed', 'courier confirmed; packing video unknown (timeout-after-commit); accounting invoice conflicts (total 99 vs 150)', 4, 'corr-ord-202', v_now - interval '10 minutes', NULL, v_now - interval '2 minutes'),
        (v_op_203, v_contract_id, 'retail.fulfillment', 'ORD-203', 'unknown', 'n8n execution 181 timed out; external state unconfirmed', 3, 'corr-ord-203', v_now - interval '5 minutes', NULL, v_now - interval '4 minutes')
    ON CONFLICT (operation_type, business_key) DO NOTHING;

    -- Correlated Events
    INSERT INTO operation_events (operation_id, event_inbox_id, workflow_external_id, execution_external_id, linked_at)
    VALUES
        (v_op_201, v_evt_201, 'yF6DceCAj3mzVRtq', '183', v_now - interval '24 minutes'),
        (v_op_202, v_evt_202, 'R3Pg6MhvJLwAklPD', '184', v_now - interval '10 minutes'),
        (v_op_203, v_evt_203, 'rchv01zH6keHFE1G', '181', v_now - interval '5 minutes')
    ON CONFLICT (operation_id, event_inbox_id) DO NOTHING;

    -- Checkpoints on ORD-202
    INSERT INTO operation_checkpoints (operation_id, name, status, external_ref, replay_safety, evidence, verified_at)
    VALUES
        (v_op_202, 'courier.book', 'completed', 'AWB-9002', 'unsafe', '{"provider":"courier","awb":"AWB-9002","http_status":201}'::jsonb, v_now - interval '9 minutes'),
        (v_op_202, 'packing_evidence.upload', 'unknown', 'vid_55', 'unknown', '{"error":"timeout_after_commit","note":"do not retry blindly"}'::jsonb, NULL),
        (v_op_202, 'accounting.reconcile', 'failed', 'inv_88', 'conditional', '{"expected_total":150,"observed_total":99}'::jsonb, NULL)
    ON CONFLICT (operation_id, name) DO NOTHING;

    -- Waterfall Transitions for ORD-202 (only insert if none exist yet)
    IF NOT EXISTS (SELECT 1 FROM operation_transitions WHERE operation_id = v_op_202) THEN
        INSERT INTO operation_transitions (operation_id, from_state, to_state, reason, actor, occurred_at) VALUES
            (v_op_202, '', 'received', 'inbound order event persisted', 'event-inbox', v_now - interval '10 minutes'),
            (v_op_202, 'received', 'validating', 'contract v1 attached', 'n8n-adapter', v_now - interval '9 minutes 50 seconds'),
            (v_op_202, 'validating', 'processing', 'n8n execution 184 started', 'n8n-adapter', v_now - interval '9 minutes 30 seconds'),
            (v_op_202, 'processing', 'verifying', 'n8n execution 184 succeeded; awaiting external verification', 'n8n-adapter', v_now - interval '7 minutes'),
            (v_op_202, 'verifying', 'partially_completed', 'courier confirmed, video unknown, accounting conflict', 'consistency-v1', v_now - interval '2 minutes');
    END IF;

    -- Happy path transitions for ORD-201 (verified)
    IF NOT EXISTS (SELECT 1 FROM operation_transitions WHERE operation_id = v_op_201) THEN
        INSERT INTO operation_transitions (operation_id, from_state, to_state, reason, actor, occurred_at) VALUES
            (v_op_201, '', 'received', 'inbound order event persisted', 'event-inbox', v_now - interval '24 minutes'),
            (v_op_201, 'received', 'validating', 'contract v1 attached', 'n8n-adapter', v_now - interval '23 minutes 50 seconds'),
            (v_op_201, 'validating', 'processing', 'n8n execution 183 started', 'n8n-adapter', v_now - interval '23 minutes 30 seconds'),
            (v_op_201, 'processing', 'verifying', 'n8n execution 183 succeeded; awaiting external verification', 'n8n-adapter', v_now - interval '22 minutes 30 seconds'),
            (v_op_201, 'verifying', 'verified', '3/3 external effects confirmed', 'consistency-v1', v_now - interval '22 minutes');
    END IF;

    -- Timeout path transitions for ORD-203 (unknown)
    IF NOT EXISTS (SELECT 1 FROM operation_transitions WHERE operation_id = v_op_203) THEN
        INSERT INTO operation_transitions (operation_id, from_state, to_state, reason, actor, occurred_at) VALUES
            (v_op_203, '', 'received', 'inbound order event persisted', 'event-inbox', v_now - interval '5 minutes'),
            (v_op_203, 'received', 'validating', 'contract v1 attached', 'n8n-adapter', v_now - interval '4 minutes 50 seconds'),
            (v_op_203, 'validating', 'processing', 'n8n execution 181 started', 'n8n-adapter', v_now - interval '4 minutes 40 seconds'),
            (v_op_203, 'processing', 'unknown', 'n8n execution 181 timed out; external state unconfirmed', 'n8n-adapter', v_now - interval '4 minutes');
    END IF;

    -- External Effects (M8) for ORD-202
    INSERT INTO external_effects (id, operation_id, checkpoint_name, provider, effect_type, idempotency_key, external_ref, expected_state, verification_status, last_verified_at)
    VALUES
        (v_eff_courier, v_op_202, 'courier.book', 'courier', 'shipment.create', 'ord-202:courier', 'AWB-9002', '{"status":"booked"}'::jsonb, 'confirmed', v_now - interval '3 minutes'),
        (v_eff_video, v_op_202, 'packing_evidence.upload', 'packing_evidence', 'video.upload', 'ord-202:video', 'vid_55', '{"uploaded":true}'::jsonb, 'unknown', v_now - interval '2 minutes'),
        (v_eff_billing, v_op_202, 'accounting.reconcile', 'accounting', 'invoice.create', 'ord-202:inv', 'inv_88', '{"status":"invoiced","total":150}'::jsonb, 'conflicting', v_now - interval '2 minutes')
    ON CONFLICT (provider, idempotency_key) DO NOTHING;

    -- Consistency Run & Open Discrepancies (M9) for ORD-202
    INSERT INTO consistency_runs (id, operation_id, status, evaluator_version, total_effects, confirmed_count, discrepancy_count, unknown_count, summary, evaluated_at)
    VALUES (
        v_crun_202, v_op_202, 'partially_consistent', 'consistency-v1', 3, 1, 2, 1,
        '1/3 confirmed, 1 inconsistent, 1 unknown (2 discrepancies)',
        v_now - interval '2 minutes'
    ) ON CONFLICT (id) DO NOTHING;

    INSERT INTO consistency_discrepancies (operation_id, effect_id, fingerprint, provider, category, severity, expected_summary, observed_summary, evidence_refs, resolution_status, first_detected_at, last_detected_at)
    VALUES
        (v_op_202, v_eff_video, v_eff_video::text || ':provider_unavailable', 'packing_evidence', 'provider_unavailable', 'warning', 'video.upload confirmed', 'provider lookup timed out; external state unconfirmed', '["effect:ord-202:video"]'::jsonb, 'open', v_now - interval '2 minutes', v_now - interval '2 minutes'),
        (v_op_202, v_eff_billing, v_eff_billing::text || ':field_mismatch', 'accounting', 'field_mismatch', 'error', 'invoice.create total=150', 'total: expected 150, observed 99', '["effect:ord-202:inv"]'::jsonb, 'open', v_now - interval '2 minutes', v_now - interval '2 minutes')
    ON CONFLICT (operation_id, fingerprint) DO NOTHING;
END $$;
