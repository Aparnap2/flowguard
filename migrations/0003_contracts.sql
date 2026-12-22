-- +goose Up
-- +goose StatementBegin
CREATE TABLE contracts (
    id                   uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    name                 text NOT NULL,
    description          text NOT NULL DEFAULT '',
    workflow_external_id text NOT NULL DEFAULT '',
    latest_version       int NOT NULL DEFAULT 1 CHECK (latest_version >= 1),
    created_by           uuid REFERENCES users(id) ON DELETE SET NULL,
    created_at           timestamptz NOT NULL DEFAULT now(),
    updated_at           timestamptz NOT NULL DEFAULT now()
);
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TABLE contract_versions (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    contract_id  uuid NOT NULL REFERENCES contracts(id) ON DELETE CASCADE,
    version      int NOT NULL CHECK (version >= 1),
    rules        jsonb NOT NULL,
    content_hash text NOT NULL,
    created_by   uuid REFERENCES users(id) ON DELETE SET NULL,
    created_at   timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT contract_versions_contract_version_unique UNIQUE (contract_id, version)
);
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TABLE contract_runs (
    id                     uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    contract_id            uuid NOT NULL REFERENCES contracts(id) ON DELETE CASCADE,
    contract_version_id    uuid NOT NULL REFERENCES contract_versions(id) ON DELETE CASCADE,
    passed                 boolean NOT NULL,
    regression             boolean NOT NULL DEFAULT false,
    regressed_from_run_id  uuid REFERENCES contract_runs(id) ON DELETE SET NULL,
    input_sample           jsonb NOT NULL DEFAULT 'null'::jsonb,
    output_sample          jsonb NOT NULL,
    summary                text NOT NULL DEFAULT '',
    triggered_by           uuid REFERENCES users(id) ON DELETE SET NULL,
    created_at             timestamptz NOT NULL DEFAULT now()
);
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TABLE contract_run_results (
    id        uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    run_id    uuid NOT NULL REFERENCES contract_runs(id) ON DELETE CASCADE,
    rule_id   text NOT NULL,
    rule_kind text NOT NULL,
    evaluator text NOT NULL,
    passed    boolean NOT NULL,
    message   text NOT NULL DEFAULT '',
    details   jsonb NOT NULL DEFAULT '{}'::jsonb,
    position  int NOT NULL DEFAULT 0
);
-- +goose StatementEnd

-- +goose StatementBegin
CREATE INDEX contract_versions_contract_id_idx
    ON contract_versions (contract_id, version DESC);
CREATE INDEX contract_runs_contract_created_idx
    ON contract_runs (contract_id, created_at DESC);
CREATE INDEX contract_runs_contract_passed_idx
    ON contract_runs (contract_id, passed, created_at DESC);
CREATE INDEX contract_run_results_run_id_idx
    ON contract_run_results (run_id, position ASC);
-- +goose StatementEnd

-- +goose Down
DROP INDEX IF EXISTS contract_run_results_run_id_idx;
DROP INDEX IF EXISTS contract_runs_contract_passed_idx;
DROP INDEX IF EXISTS contract_runs_contract_created_idx;
DROP INDEX IF EXISTS contract_versions_contract_id_idx;
DROP TABLE contract_run_results;
DROP TABLE contract_runs;
DROP TABLE contract_versions;
DROP TABLE contracts;
