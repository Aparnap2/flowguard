-- +goose Up
-- +goose StatementBegin
CREATE TABLE event_inbox (
    id                    uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    source                text NOT NULL,
    source_instance_id    text NOT NULL,
    source_event_id       text NOT NULL,
    event_type            text NOT NULL,
    workflow_external_id  text NOT NULL DEFAULT '',
    execution_external_id text NOT NULL DEFAULT '',
    schema_version        int NOT NULL DEFAULT 1 CHECK (schema_version >= 1),
    occurred_at           timestamptz NOT NULL,
    received_at           timestamptz NOT NULL DEFAULT now(),
    payload               jsonb NOT NULL DEFAULT '{}'::jsonb,
    status                text NOT NULL DEFAULT 'received'
                          CHECK (status IN ('received', 'processing', 'retry_wait', 'processed', 'dead_letter')),
    attempts              int NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    max_attempts          int NOT NULL DEFAULT 5 CHECK (max_attempts >= 1),
    next_attempt_at       timestamptz NOT NULL DEFAULT now(),
    locked_at             timestamptz,
    locked_by             text NOT NULL DEFAULT '',
    last_error            text NOT NULL DEFAULT '',
    processed_at          timestamptz,
    created_at            timestamptz NOT NULL DEFAULT now(),
    updated_at            timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT event_inbox_dedupe_unique
        UNIQUE (source, source_instance_id, source_event_id)
);
-- +goose StatementEnd

-- +goose StatementBegin
CREATE INDEX event_inbox_claim_idx
    ON event_inbox (status, next_attempt_at ASC, received_at ASC);
CREATE INDEX event_inbox_source_idx
    ON event_inbox (source, source_instance_id, received_at DESC);
CREATE INDEX event_inbox_received_at_idx
    ON event_inbox (received_at DESC);
-- +goose StatementEnd

-- +goose Down
DROP INDEX IF EXISTS event_inbox_received_at_idx;
DROP INDEX IF EXISTS event_inbox_source_idx;
DROP INDEX IF EXISTS event_inbox_claim_idx;
DROP TABLE event_inbox;
