-- +goose Up
-- +goose StatementBegin
CREATE TABLE consistency_runs (
    id                uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    operation_id      uuid NOT NULL REFERENCES business_operations(id) ON DELETE CASCADE,
    status            text NOT NULL
                      CHECK (status IN ('consistent', 'inconsistent', 'partially_consistent', 'pending', 'unknown')),
    evaluator_version text NOT NULL DEFAULT 'consistency-v1',
    total_effects     int NOT NULL DEFAULT 0 CHECK (total_effects >= 0),
    confirmed_count   int NOT NULL DEFAULT 0 CHECK (confirmed_count >= 0),
    discrepancy_count int NOT NULL DEFAULT 0 CHECK (discrepancy_count >= 0),
    unknown_count     int NOT NULL DEFAULT 0 CHECK (unknown_count >= 0),
    summary           text NOT NULL DEFAULT '',
    evaluated_at      timestamptz NOT NULL DEFAULT now()
);
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TABLE consistency_items (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    run_id          uuid NOT NULL REFERENCES consistency_runs(id) ON DELETE CASCADE,
    effect_id       uuid NOT NULL REFERENCES external_effects(id) ON DELETE CASCADE,
    provider        text NOT NULL,
    effect_type     text NOT NULL,
    status          text NOT NULL
                    CHECK (status IN ('consistent', 'inconsistent', 'partially_consistent', 'pending', 'unknown')),
    verification_id bigint REFERENCES external_verifications(id) ON DELETE SET NULL,
    provenance      jsonb NOT NULL DEFAULT '{}'::jsonb,
    reason          text NOT NULL DEFAULT '',
    evaluated_at    timestamptz NOT NULL DEFAULT now()
);
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TABLE consistency_discrepancies (
    id                uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    operation_id      uuid NOT NULL REFERENCES business_operations(id) ON DELETE CASCADE,
    effect_id         uuid REFERENCES external_effects(id) ON DELETE CASCADE,
    fingerprint       text NOT NULL,
    provider          text NOT NULL,
    category          text NOT NULL
                      CHECK (category IN (
                          'missing_effect', 'unconfirmed_effect', 'missing_external_record',
                          'unexpected_external_state', 'field_mismatch', 'conflicting_verification',
                          'stale_verification', 'missing_evidence', 'duplicate_effect',
                          'provider_unavailable'
                      )),
    severity          text NOT NULL
                      CHECK (severity IN ('info', 'warning', 'error', 'critical')),
    expected_summary  text NOT NULL DEFAULT '',
    observed_summary  text NOT NULL DEFAULT '',
    evidence_refs     jsonb NOT NULL DEFAULT '[]'::jsonb,
    resolution_status text NOT NULL DEFAULT 'open'
                      CHECK (resolution_status IN ('open', 'resolved')),
    first_detected_at timestamptz NOT NULL DEFAULT now(),
    last_detected_at  timestamptz NOT NULL DEFAULT now(),
    resolved_at       timestamptz,
    CONSTRAINT consistency_discrepancies_fingerprint_unique UNIQUE (operation_id, fingerprint)
);
-- +goose StatementEnd

-- +goose StatementBegin
CREATE INDEX consistency_runs_operation_idx
    ON consistency_runs (operation_id, evaluated_at DESC, id DESC);
CREATE INDEX consistency_items_run_idx
    ON consistency_items (run_id);
CREATE INDEX consistency_discrepancies_open_idx
    ON consistency_discrepancies (resolution_status, severity, last_detected_at DESC);
CREATE INDEX consistency_discrepancies_op_idx
    ON consistency_discrepancies (operation_id, resolution_status);
-- +goose StatementEnd

-- +goose Down
DROP INDEX IF EXISTS consistency_discrepancies_op_idx;
DROP INDEX IF EXISTS consistency_discrepancies_open_idx;
DROP INDEX IF EXISTS consistency_items_run_idx;
DROP INDEX IF EXISTS consistency_runs_operation_idx;
DROP TABLE consistency_discrepancies;
DROP TABLE consistency_items;
DROP TABLE consistency_runs;
