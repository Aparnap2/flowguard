-- +goose Up
-- +goose StatementBegin
CREATE TABLE compensation_contracts (
    id                  uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    provider            text NOT NULL,
    effect_type         text NOT NULL,
    version             int NOT NULL CHECK (version >= 1),
    action_name         text NOT NULL,
    reversible          boolean NOT NULL DEFAULT false,
    requires_approval   boolean NOT NULL DEFAULT true,
    precondition_state  jsonb NOT NULL DEFAULT '{}'::jsonb,
    postcondition_state jsonb NOT NULL DEFAULT '{}'::jsonb,
    created_at          timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT compensation_contracts_unique UNIQUE (provider, effect_type, version)
);
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TABLE compensation_plans (
    id               uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    operation_id     uuid NOT NULL REFERENCES business_operations(id) ON DELETE CASCADE,
    effect_id        uuid NOT NULL REFERENCES external_effects(id) ON DELETE CASCADE,
    contract_id      uuid NOT NULL REFERENCES compensation_contracts(id) ON DELETE RESTRICT,
    contract_version int NOT NULL CHECK (contract_version >= 1),
    idempotency_key  text NOT NULL UNIQUE,
    parameters       jsonb NOT NULL DEFAULT '{}'::jsonb,
    parameters_hash  text NOT NULL,
    status           text NOT NULL DEFAULT 'proposed'
                     CHECK (status IN (
                         'proposed', 'approved', 'executing', 'compensated',
                         'failed', 'unknown', 'manual_review', 'expired', 'refused'
                     )),
    version          int NOT NULL DEFAULT 1 CHECK (version >= 1),
    proposed_by      uuid REFERENCES users(id) ON DELETE SET NULL,
    approved_by      uuid REFERENCES users(id) ON DELETE SET NULL,
    approved_at      timestamptz,
    expires_at       timestamptz NOT NULL,
    reason           text NOT NULL DEFAULT '',
    error_message    text NOT NULL DEFAULT '',
    created_at       timestamptz NOT NULL DEFAULT now(),
    updated_at       timestamptz NOT NULL DEFAULT now()
);
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TABLE compensation_attempts (
    id                  bigserial PRIMARY KEY,
    plan_id             uuid NOT NULL REFERENCES compensation_plans(id) ON DELETE CASCADE,
    operation_id        uuid NOT NULL REFERENCES business_operations(id) ON DELETE CASCADE,
    effect_id           uuid NOT NULL REFERENCES external_effects(id) ON DELETE CASCADE,
    idempotency_key     text NOT NULL,
    status              text NOT NULL
                        CHECK (status IN ('succeeded', 'failed', 'unknown', 'manual_review')),
    external_ref        text NOT NULL DEFAULT '',
    verification_status text NOT NULL DEFAULT 'unknown'
                        CHECK (verification_status IN ('confirmed', 'absent', 'conflicting', 'unknown')),
    error_message       text NOT NULL DEFAULT '',
    executed_by         uuid REFERENCES users(id) ON DELETE SET NULL,
    executed_at         timestamptz NOT NULL DEFAULT now()
);
-- +goose StatementEnd

-- +goose StatementBegin
CREATE INDEX compensation_plans_operation_idx
    ON compensation_plans (operation_id, created_at DESC);
CREATE INDEX compensation_plans_status_idx
    ON compensation_plans (status, expires_at ASC);
CREATE INDEX compensation_attempts_plan_idx
    ON compensation_attempts (plan_id, executed_at DESC, id DESC);
-- +goose StatementEnd

-- +goose Down
DROP INDEX IF EXISTS compensation_attempts_plan_idx;
DROP INDEX IF EXISTS compensation_plans_status_idx;
DROP INDEX IF EXISTS compensation_plans_operation_idx;
DROP TABLE compensation_attempts;
DROP TABLE compensation_plans;
DROP TABLE compensation_contracts;
