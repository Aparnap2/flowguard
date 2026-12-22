-- +goose Up
-- +goose StatementBegin
CREATE TABLE business_operations (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    contract_id     uuid REFERENCES contracts(id) ON DELETE SET NULL,
    operation_type  text NOT NULL,
    business_key    text NOT NULL,
    state           text NOT NULL DEFAULT 'received'
                    CHECK (state IN ('received', 'validating', 'processing', 'verifying',
                                     'verified', 'failed', 'partially_completed', 'unknown', 'rejected')),
    outcome_summary text NOT NULL DEFAULT '',
    version         int NOT NULL DEFAULT 1 CHECK (version >= 1),
    correlation_id  text NOT NULL DEFAULT '',
    opened_at       timestamptz NOT NULL DEFAULT now(),
    closed_at       timestamptz,
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT business_operations_key_unique UNIQUE (operation_type, business_key)
);
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TABLE operation_events (
    id                    uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    operation_id          uuid NOT NULL REFERENCES business_operations(id) ON DELETE CASCADE,
    event_inbox_id        uuid REFERENCES event_inbox(id) ON DELETE SET NULL,
    workflow_external_id  text NOT NULL DEFAULT '',
    execution_external_id text NOT NULL DEFAULT '',
    linked_at             timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT operation_events_op_event_unique UNIQUE (operation_id, event_inbox_id)
);
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TABLE operation_checkpoints (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    operation_id  uuid NOT NULL REFERENCES business_operations(id) ON DELETE CASCADE,
    name          text NOT NULL,
    status        text NOT NULL
                  CHECK (status IN ('pending', 'completed', 'failed', 'unknown')),
    external_ref  text NOT NULL DEFAULT '',
    replay_safety text NOT NULL DEFAULT 'unknown'
                  CHECK (replay_safety IN ('safe', 'conditional', 'unsafe', 'unknown')),
    evidence      jsonb NOT NULL DEFAULT '{}'::jsonb,
    verified_at   timestamptz,
    created_at    timestamptz NOT NULL DEFAULT now(),
    updated_at    timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT operation_checkpoints_op_name_unique UNIQUE (operation_id, name)
);
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TABLE operation_transitions (
    id           bigserial PRIMARY KEY,
    operation_id uuid NOT NULL REFERENCES business_operations(id) ON DELETE CASCADE,
    from_state   text NOT NULL DEFAULT '',
    to_state     text NOT NULL,
    reason       text NOT NULL DEFAULT '',
    actor        text NOT NULL DEFAULT '',
    occurred_at  timestamptz NOT NULL DEFAULT now()
);
-- +goose StatementEnd

-- +goose StatementBegin
CREATE INDEX business_operations_state_idx
    ON business_operations (state, updated_at DESC);
CREATE INDEX operation_checkpoints_op_idx
    ON operation_checkpoints (operation_id, created_at ASC);
CREATE INDEX operation_events_exec_idx
    ON operation_events (execution_external_id)
    WHERE execution_external_id <> '';
CREATE INDEX operation_transitions_op_idx
    ON operation_transitions (operation_id, occurred_at ASC, id ASC);
-- +goose StatementEnd

-- +goose Down
DROP INDEX IF EXISTS operation_transitions_op_idx;
DROP INDEX IF EXISTS operation_events_exec_idx;
DROP INDEX IF EXISTS operation_checkpoints_op_idx;
DROP INDEX IF EXISTS business_operations_state_idx;
DROP TABLE operation_transitions;
DROP TABLE operation_checkpoints;
DROP TABLE operation_events;
DROP TABLE business_operations;
