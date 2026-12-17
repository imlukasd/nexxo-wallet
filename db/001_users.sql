-- nexxo-fp: 3d9bc032
-- +goose Up
-- Bootstrap supplies the roles. Keep application objects under the non-login owner.
SET LOCAL ROLE wallet_owner;
CREATE SCHEMA app AUTHORIZATION wallet_owner;
REVOKE ALL ON SCHEMA app FROM PUBLIC, wallet_app;
GRANT USAGE ON SCHEMA app TO wallet_app;

CREATE TABLE app.users (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    handle text COLLATE "C" NOT NULL,
    password_phc text NOT NULL,
    -- Wallet IDs match user IDs. The zero UUID belongs to demo cash.
    CONSTRAINT users_id_nonzero CHECK (id <> '00000000-0000-0000-0000-000000000000'),
    CONSTRAINT users_handle_format CHECK (handle ~ '^[a-z0-9_]{3,20}$'),
    CONSTRAINT users_handle_key UNIQUE (handle)
);

REVOKE ALL ON app.users FROM PUBLIC, wallet_app;
GRANT SELECT, INSERT ON app.users TO wallet_app;

-- +goose Down
SET LOCAL ROLE wallet_owner;
DROP TABLE app.users;
DROP SCHEMA app;
