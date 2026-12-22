-- +goose Up
-- +goose StatementBegin
CREATE TABLE n8n_instances (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    name text NOT NULL,
    base_url text NOT NULL,
    api_key_ciphertext bytea NOT NULL,
    status text NOT NULL DEFAULT 'pending'
        CHECK (status IN ('pending', 'connected', 'auth_failed', 'unreachable', 'incompatible', 'paused')),
    last_checked_at timestamptz,
    last_error text NOT NULL DEFAULT '',
    last_synced_at timestamptz,
    created_by uuid REFERENCES users(id) ON DELETE SET NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
-- +goose StatementEnd

-- +goose StatementBegin
CREATE UNIQUE INDEX n8n_instances_base_url_key
    ON n8n_instances (base_url);
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TABLE n8n_workflows (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    instance_id uuid NOT NULL REFERENCES n8n_instances(id) ON DELETE CASCADE,
    external_id text NOT NULL,
    name text NOT NULL,
    active boolean NOT NULL,
    active_version_id text,
    version_id text,
    trigger_count int NOT NULL DEFAULT 0,
    is_archived boolean NOT NULL DEFAULT false,
    is_present boolean NOT NULL DEFAULT true,
    external_created_at timestamptz,
    external_updated_at timestamptz,
    first_seen_at timestamptz NOT NULL DEFAULT now(),
    last_seen_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT n8n_workflows_instance_external_unique
        UNIQUE (instance_id, external_id)
);
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TABLE n8n_executions (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    instance_id uuid NOT NULL REFERENCES n8n_instances(id) ON DELETE CASCADE,
    external_id text NOT NULL,
    workflow_external_id text NOT NULL DEFAULT '',
    status text NOT NULL
        CHECK (status IN ('new', 'running', 'waiting', 'success', 'error', 'crashed', 'canceled', 'unknown')),
    mode text NOT NULL DEFAULT '',
    started_at timestamptz,
    stopped_at timestamptz,
    finished boolean NOT NULL DEFAULT false,
    retry_of text,
    retry_success_id text,
    workflow_version_id text,
    first_seen_at timestamptz NOT NULL DEFAULT now(),
    last_seen_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT n8n_executions_instance_external_unique
        UNIQUE (instance_id, external_id)
);
-- +goose StatementEnd

-- +goose StatementBegin
CREATE INDEX n8n_workflows_instance_id_idx
    ON n8n_workflows (instance_id);
CREATE INDEX n8n_executions_instance_id_idx
    ON n8n_executions (instance_id);
CREATE INDEX n8n_executions_instance_status_idx
    ON n8n_executions (instance_id, status);
CREATE INDEX n8n_executions_instance_started_idx
    ON n8n_executions (instance_id, started_at DESC);
CREATE INDEX n8n_executions_instance_workflow_idx
    ON n8n_executions (instance_id, workflow_external_id);
-- +goose StatementEnd

-- +goose Down
DROP INDEX IF EXISTS n8n_executions_instance_workflow_idx;
DROP INDEX IF EXISTS n8n_executions_instance_started_idx;
DROP INDEX IF EXISTS n8n_executions_instance_status_idx;
DROP INDEX IF EXISTS n8n_executions_instance_id_idx;
DROP INDEX IF EXISTS n8n_workflows_instance_id_idx;
DROP INDEX IF EXISTS n8n_instances_base_url_key;
DROP TABLE n8n_executions;
DROP TABLE n8n_workflows;
DROP TABLE n8n_instances;
