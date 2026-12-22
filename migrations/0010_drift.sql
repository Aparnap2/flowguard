-- +goose Up
-- +goose StatementBegin
CREATE TABLE drift_findings (
    id                uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    fingerprint       text NOT NULL UNIQUE,
    kind              text NOT NULL
                      CHECK (kind IN ('stale_operation', 'repeated_failure', 'open_discrepancy', 'stale_verification')),
    severity          text NOT NULL
                      CHECK (severity IN ('info', 'warning', 'error', 'critical')),
    scope_type        text NOT NULL,
    scope_id          text NOT NULL,
    summary           text NOT NULL,
    threshold_value   text NOT NULL DEFAULT '',
    observed_value    text NOT NULL DEFAULT '',
    status            text NOT NULL DEFAULT 'open'
                      CHECK (status IN ('open', 'resolved')),
    first_detected_at timestamptz NOT NULL DEFAULT now(),
    last_detected_at  timestamptz NOT NULL DEFAULT now(),
    resolved_at       timestamptz
);
-- +goose StatementEnd

-- +goose StatementBegin
CREATE INDEX drift_findings_status_idx
    ON drift_findings (status, severity, last_detected_at DESC);
CREATE INDEX drift_findings_scope_idx
    ON drift_findings (scope_type, scope_id);
-- +goose StatementEnd

-- +goose Down
DROP INDEX IF EXISTS drift_findings_scope_idx;
DROP INDEX IF EXISTS drift_findings_status_idx;
DROP TABLE drift_findings;
