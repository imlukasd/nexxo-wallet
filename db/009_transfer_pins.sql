-- nexxo-fp: 2910e99e
-- +goose Up
-- A transfer PIN per user. The runtime can read it and change it only through
-- the three functions below. There is no way to remove a PIN.
CREATE TABLE app.transfer_pins (
    user_id uuid PRIMARY KEY REFERENCES app.users (id),
    pin_phc text NOT NULL,
    -- Grows with every change, so a check against an older PIN is recognised.
    version integer NOT NULL,
    -- Tries since the last correct one. At 5 the PIN is locked until it is replaced.
    tries integer NOT NULL CHECK (tries BETWEEN 0 AND 5),
    -- All tries of this version. Gives each try a number that is never reused.
    counted integer NOT NULL DEFAULT 0
);
REVOKE ALL ON app.transfer_pins FROM PUBLIC, wallet_app;
GRANT SELECT ON app.transfer_pins TO wallet_app;

-- Set or replace the PIN. False means that this session, or the version its
-- password was checked against, is no longer current. The user row is locked, so
-- a password change at the same time comes entirely before or after.
-- +goose StatementBegin
CREATE FUNCTION app.set_pin(p_digest bytea, p_version integer, p_phc text) RETURNS boolean
LANGUAGE plpgsql VOLATILE SECURITY DEFINER
SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    owner uuid;
BEGIN
    SELECT u.id INTO owner FROM app.users AS u
    WHERE u.id = (SELECT l.user_id FROM app.live_sessions AS l WHERE l.token_digest = p_digest)
        AND u.auth_version = p_version
    FOR NO KEY UPDATE;
    IF owner IS NULL THEN
        RETURN false;
    END IF;
    INSERT INTO app.transfer_pins AS p (user_id, pin_phc, version, tries) VALUES (owner, p_phc, 1, 0)
    ON CONFLICT (user_id) DO UPDATE SET pin_phc = p_phc, version = p.version + 1, tries = 0, counted = 0;
    RETURN true;
END;
$$;
-- +goose StatementEnd

-- Count a try before the PIN is compared, so guesses sent together cannot pass
-- the limit. Returns the number of this
-- try, from counted, in the column tries. No row means that no try is left.
-- +goose StatementBegin
CREATE FUNCTION app.reserve_pin_try(p_user uuid) RETURNS TABLE (pin_phc text, version integer, tries integer)
LANGUAGE sql VOLATILE SECURITY DEFINER
SET search_path = pg_catalog, pg_temp
AS $$
    UPDATE app.transfer_pins AS p SET tries = p.tries + 1, counted = p.counted + 1
    WHERE p.user_id = p_user AND p.tries < 5
    RETURNING p.pin_phc, p.version, p.counted;
$$;
-- +goose StatementEnd

-- A correct try settles itself and every earlier one. Later tries still count.
-- It ends a lock only if it is the last try. Otherwise a slow correct try could
-- reopen a PIN that wrong guesses locked meanwhile.
-- +goose StatementBegin
CREATE FUNCTION app.clear_pin_tries(p_user uuid, p_version integer, p_try integer) RETURNS void
LANGUAGE sql VOLATILE SECURITY DEFINER
SET search_path = pg_catalog, pg_temp
AS $$
    UPDATE app.transfer_pins AS p SET tries = least(p.tries, p.counted - p_try)
    WHERE p.user_id = p_user AND p.version = p_version AND p_try BETWEEN 1 AND p.counted
        AND (p.tries < 5 OR p_try = p.counted);
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION app.set_pin(bytea, integer, text), app.reserve_pin_try(uuid),
    app.clear_pin_tries(uuid, integer, integer) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION app.set_pin(bytea, integer, text), app.reserve_pin_try(uuid),
    app.clear_pin_tries(uuid, integer, integer) TO wallet_app;

-- +goose Down
-- Going back would drop every PIN. Start the previous image instead.
-- +goose StatementBegin
DO $$ BEGIN RAISE EXCEPTION '009 is forward only'; END $$;
-- +goose StatementEnd
