-- nexxo-fp: 323b229c
-- +goose Up
CREATE TABLE app.sessions (
    token_digest bytea PRIMARY KEY CHECK (octet_length(token_digest) = 32),
    user_id uuid NOT NULL REFERENCES app.users(id),
    expires_at timestamptz NOT NULL DEFAULT (clock_timestamp() + interval '12 hours')
);

REVOKE ALL ON app.sessions FROM PUBLIC, wallet_app;
GRANT SELECT, DELETE, INSERT (token_digest, user_id) ON app.sessions TO wallet_app;

-- +goose Down
DROP TABLE app.sessions;
