-- +goose Up
-- +goose StatementBegin
CREATE TABLE recovery_plans (
    id                       uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    operation_id             uuid NOT NULL REFERENCES business_operations(id) ON DELETE CASCADE,
    operation_version        int NOT NULL CHECK (operation_version >= 1),
    contract_version_id      uuid REFERENCES contract_versions(id) ON DELETE SET NULL,
    safety                   text NOT NULL
                             CHECK (safety IN ('safe', 'conditional', 'unsafe', 'unknown')),
    action                   text NOT NULL
                             CHECK (action IN ('resume_from_checkpoint', 'retry_idempotent_step',
                                               'reconcile_external_state', 'wait_for_dependency',
                                               'require_human_approval', 'manual_intervention',
                                               'reject_recovery')),
    status                   text NOT NULL DEFAULT 'proposed'
                             CHECK (status IN ('proposed', 'approved', 'executing', 'completed',
                                               'failed', 'expired', 'rejected')),
    decision_reason          text NOT NULL DEFAULT '',
    evidence_refs            jsonb NOT NULL DEFAULT '[]'::jsonb,
    policy_version           text NOT NULL DEFAULT '',
    last_verified_checkpoint text NOT NULL DEFAULT '',
    pending_checkpoints      jsonb NOT NULL DEFAULT '[]'::jsonb,
    content_hash             text NOT NULL,
    version                  int NOT NULL DEFAULT 1 CHECK (version >= 1),
    created_at               timestamptz NOT NULL DEFAULT now(),
    expires_at               timestamptz NOT NULL,
    approved_by              text NOT NULL DEFAULT '',
    approved_at              timestamptz,
    updated_at               timestamptz NOT NULL DEFAULT now()
);
-- +goose StatementEnd

-- At most one live plan per operation. Expired/completed/failed/rejected plans
-- stay in history but no longer block a fresh plan.
-- +goose StatementBegin
CREATE UNIQUE INDEX recovery_plans_active_unique
    ON recovery_plans (operation_id)
    WHERE status IN ('proposed', 'approved', 'executing');
CREATE INDEX recovery_plans_op_idx
    ON recovery_plans (operation_id, created_at DESC);
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TABLE recovery_attempts (
    id                       uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    operation_id             uuid NOT NULL REFERENCES business_operations(id) ON DELETE CASCADE,
    plan_id                  uuid REFERENCES recovery_plans(id) ON DELETE SET NULL,
    request_key              text NOT NULL DEFAULT '',
    source_operation_version int NOT NULL CHECK (source_operation_version >= 1),
    policy_version           text NOT NULL DEFAULT '',
    safety                   text NOT NULL
                             CHECK (safety IN ('safe', 'conditional', 'unsafe', 'unknown')),
    action                   text NOT NULL
                             CHECK (action IN ('resume_from_checkpoint', 'retry_idempotent_step',
                                               'reconcile_external_state', 'wait_for_dependency',
                                               'require_human_approval', 'manual_intervention',
                                               'reject_recovery')),
    status                   text NOT NULL DEFAULT 'started'
                             CHECK (status IN ('started', 'succeeded', 'failed', 'abandoned')),
    decision_reason          text NOT NULL DEFAULT '',
    evidence_refs            jsonb NOT NULL DEFAULT '[]'::jsonb,
    error_class              text NOT NULL DEFAULT '',
    initiator                text NOT NULL DEFAULT '',
    correlation_id           text NOT NULL DEFAULT '',
    lease_owner              text NOT NULL DEFAULT '',
    lease_expires_at         timestamptz,
    started_at               timestamptz NOT NULL DEFAULT now(),
    completed_at             timestamptz
);
-- +goose StatementEnd

-- One in-flight attempt per operation; a stale lease can only be reclaimed by
-- updating the existing row after lease_expires_at, never by inserting a second.
-- +goose StatementBegin
CREATE UNIQUE INDEX recovery_attempts_active_unique
    ON recovery_attempts (operation_id)
    WHERE status = 'started';
CREATE UNIQUE INDEX recovery_attempts_request_unique
    ON recovery_attempts (request_key)
    WHERE request_key <> '';
CREATE INDEX recovery_attempts_op_idx
    ON recovery_attempts (operation_id, started_at DESC);
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TABLE reconciliation_attempts (
    id               uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    operation_id     uuid NOT NULL REFERENCES business_operations(id) ON DELETE CASCADE,
    strategy         text NOT NULL,
    status           text NOT NULL DEFAULT 'started'
                     CHECK (status IN ('started', 'completed', 'failed')),
    outcome          text NOT NULL DEFAULT ''
                     CHECK (outcome IN ('', 'verified', 'mismatch', 'inconclusive', 'unavailable')),
    expected         jsonb NOT NULL DEFAULT '{}'::jsonb,
    observed         jsonb NOT NULL DEFAULT '{}'::jsonb,
    detail           text NOT NULL DEFAULT '',
    attempt          int NOT NULL DEFAULT 1 CHECK (attempt >= 1),
    lease_owner      text NOT NULL DEFAULT '',
    lease_expires_at timestamptz,
    started_at       timestamptz NOT NULL DEFAULT now(),
    completed_at     timestamptz
);
-- +goose StatementEnd

-- +goose StatementBegin
CREATE UNIQUE INDEX reconciliation_attempts_active_unique
    ON reconciliation_attempts (operation_id)
    WHERE status = 'started';
CREATE INDEX reconciliation_attempts_op_idx
    ON reconciliation_attempts (operation_id, started_at DESC);
-- +goose StatementEnd

-- Recovery plans are immutable snapshots: only status, approval fields,
-- version, and updated_at may change after creation. Plans can never be
-- deleted because they are durable recovery history.
-- +goose StatementBegin
CREATE FUNCTION recovery_plans_guard() RETURNS trigger AS $$
BEGIN
    IF TG_OP = 'DELETE' THEN
        RAISE EXCEPTION 'recovery_plans is append-only';
    END IF;
    IF NEW.operation_id <> OLD.operation_id
        OR NEW.operation_version <> OLD.operation_version
        OR NEW.contract_version_id IS DISTINCT FROM OLD.contract_version_id
        OR NEW.safety <> OLD.safety
        OR NEW.action <> OLD.action
        OR NEW.decision_reason <> OLD.decision_reason
        OR NEW.evidence_refs IS DISTINCT FROM OLD.evidence_refs
        OR NEW.policy_version <> OLD.policy_version
        OR NEW.last_verified_checkpoint <> OLD.last_verified_checkpoint
        OR NEW.pending_checkpoints IS DISTINCT FROM OLD.pending_checkpoints
        OR NEW.content_hash <> OLD.content_hash
        OR NEW.created_at <> OLD.created_at
        OR NEW.expires_at <> OLD.expires_at THEN
        RAISE EXCEPTION 'recovery_plans content is immutable';
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER recovery_plans_guard
    BEFORE UPDATE OR DELETE ON recovery_plans
    FOR EACH ROW EXECUTE FUNCTION recovery_plans_guard();
-- +goose StatementEnd

-- Attempt history is append-only: rows may transition status, but no row may be
-- deleted and identity/decision columns may not be rewritten after creation.
-- +goose StatementBegin
CREATE FUNCTION recovery_attempts_guard() RETURNS trigger AS $$
BEGIN
    IF TG_OP = 'DELETE' THEN
        RAISE EXCEPTION 'recovery_attempts is append-only';
    END IF;
    IF NEW.operation_id <> OLD.operation_id
        OR NEW.plan_id IS DISTINCT FROM OLD.plan_id
        OR NEW.request_key <> OLD.request_key
        OR NEW.source_operation_version <> OLD.source_operation_version
        OR NEW.policy_version <> OLD.policy_version
        OR NEW.safety <> OLD.safety
        OR NEW.action <> OLD.action
        OR NEW.decision_reason <> OLD.decision_reason
        OR NEW.evidence_refs IS DISTINCT FROM OLD.evidence_refs
        OR NEW.initiator <> OLD.initiator
        OR NEW.correlation_id <> OLD.correlation_id
        OR NEW.started_at <> OLD.started_at THEN
        RAISE EXCEPTION 'recovery_attempts identity columns are immutable';
    END IF;
    IF OLD.status <> 'started' THEN
        RAISE EXCEPTION 'recovery_attempts terminal rows are immutable';
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER recovery_attempts_guard
    BEFORE UPDATE OR DELETE ON recovery_attempts
    FOR EACH ROW EXECUTE FUNCTION recovery_attempts_guard();
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION reconciliation_attempts_guard() RETURNS trigger AS $$
BEGIN
    IF TG_OP = 'DELETE' THEN
        RAISE EXCEPTION 'reconciliation_attempts is append-only';
    END IF;
    IF NEW.operation_id <> OLD.operation_id
        OR NEW.strategy <> OLD.strategy
        OR NEW.started_at <> OLD.started_at THEN
        RAISE EXCEPTION 'reconciliation_attempts identity columns are immutable';
    END IF;
    IF OLD.status <> 'started' THEN
        RAISE EXCEPTION 'reconciliation_attempts terminal rows are immutable';
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER reconciliation_attempts_guard
    BEFORE UPDATE OR DELETE ON reconciliation_attempts
    FOR EACH ROW EXECUTE FUNCTION reconciliation_attempts_guard();
-- +goose StatementEnd

-- +goose Down
DROP TRIGGER IF EXISTS reconciliation_attempts_guard ON reconciliation_attempts;
DROP FUNCTION IF EXISTS reconciliation_attempts_guard();
DROP TRIGGER IF EXISTS recovery_attempts_guard ON recovery_attempts;
DROP FUNCTION IF EXISTS recovery_attempts_guard();
DROP TRIGGER IF EXISTS recovery_plans_guard ON recovery_plans;
DROP FUNCTION IF EXISTS recovery_plans_guard();
DROP INDEX IF EXISTS reconciliation_attempts_op_idx;
DROP INDEX IF EXISTS reconciliation_attempts_active_unique;
DROP TABLE reconciliation_attempts;
DROP INDEX IF EXISTS recovery_attempts_op_idx;
DROP INDEX IF EXISTS recovery_attempts_request_unique;
DROP INDEX IF EXISTS recovery_attempts_active_unique;
DROP TABLE recovery_attempts;
DROP INDEX IF EXISTS recovery_plans_op_idx;
DROP INDEX IF EXISTS recovery_plans_active_unique;
DROP TABLE recovery_plans;
