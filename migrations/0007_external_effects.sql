-- +goose Up
-- +goose StatementBegin
CREATE TABLE external_effects (
    id                  uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    operation_id        uuid NOT NULL REFERENCES business_operations(id) ON DELETE CASCADE,
    checkpoint_name     text NOT NULL,
    provider            text NOT NULL,
    effect_type         text NOT NULL,
    idempotency_key     text NOT NULL,
    external_ref        text NOT NULL DEFAULT '',
    expected_state      jsonb NOT NULL DEFAULT '{}'::jsonb,
    verification_status text NOT NULL DEFAULT 'unknown'
                        CHECK (verification_status IN ('confirmed', 'absent', 'conflicting', 'unknown')),
    last_verified_at    timestamptz,
    created_at          timestamptz NOT NULL DEFAULT now(),
    updated_at          timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT external_effects_provider_key_unique UNIQUE (provider, idempotency_key)
);
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TABLE external_verifications (
    id             bigserial PRIMARY KEY,
    effect_id      uuid NOT NULL REFERENCES external_effects(id) ON DELETE CASCADE,
    operation_id   uuid NOT NULL REFERENCES business_operations(id) ON DELETE CASCADE,
    provider       text NOT NULL,
    status         text NOT NULL
                   CHECK (status IN ('confirmed', 'absent', 'conflicting', 'unknown')),
    observed_ref   text NOT NULL DEFAULT '',
    observed_state jsonb NOT NULL DEFAULT '{}'::jsonb,
    discrepancy    text NOT NULL DEFAULT '',
    reason         text NOT NULL DEFAULT '',
    error_message  text NOT NULL DEFAULT '',
    verified_at    timestamptz NOT NULL DEFAULT now()
);
-- +goose StatementEnd

-- +goose StatementBegin
CREATE INDEX external_effects_operation_idx
    ON external_effects (operation_id, created_at ASC);
CREATE INDEX external_effects_status_idx
    ON external_effects (verification_status, updated_at DESC);
CREATE INDEX external_verifications_effect_idx
    ON external_verifications (effect_id, verified_at DESC, id DESC);
-- +goose StatementEnd

-- +goose Down
DROP INDEX IF EXISTS external_verifications_effect_idx;
DROP INDEX IF EXISTS external_effects_status_idx;
DROP INDEX IF EXISTS external_effects_operation_idx;
DROP TABLE external_verifications;
DROP TABLE external_effects;
