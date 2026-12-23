-- nexxo-fp: 5643e33b
-- +goose Up
-- Sessions also end after 15 idle minutes, and all of a user's sessions can be
-- ended at once. The runtime still has no UPDATE on users or sessions.
ALTER TABLE app.users ADD COLUMN auth_version integer NOT NULL DEFAULT 1;

-- now() is constant here, so existing sessions are not rewritten. The previous
-- image adds sessions without these columns and gets the defaults.
ALTER TABLE app.sessions
    ADD COLUMN auth_version integer NOT NULL DEFAULT 1,
    ADD COLUMN last_seen_at timestamptz NOT NULL DEFAULT now();
ALTER TABLE app.sessions ALTER COLUMN last_seen_at SET DEFAULT clock_timestamp();
CREATE INDEX sessions_user ON app.sessions (user_id);
GRANT INSERT (auth_version) ON app.sessions TO wallet_app;

-- The only definition of a valid session. A sign-in that checked an old password
-- can still write its session after the change. Its version no longer matches.
CREATE VIEW app.live_sessions AS
SELECT s.token_digest, u.id AS user_id, u.handle, u.auth_version, s.last_seen_at,
    LEAST(s.expires_at, s.last_seen_at + interval '15 minutes') AS ends_at
FROM app.sessions AS s
JOIN app.users AS u ON u.id = s.user_id AND u.auth_version = s.auth_version
WHERE LEAST(s.expires_at, s.last_seen_at + interval '15 minutes') > clock_timestamp();
REVOKE ALL ON app.live_sessions FROM PUBLIC, wallet_app;
GRANT SELECT ON app.live_sessions TO wallet_app;

-- At most one write per minute and session. It never revives an ended session.
-- +goose StatementBegin
CREATE FUNCTION app.touch_session(p_digest bytea) RETURNS void
LANGUAGE sql VOLATILE SECURITY DEFINER
SET search_path = pg_catalog, pg_temp
AS $$
    UPDATE app.sessions AS s SET last_seen_at = clock_timestamp()
    FROM app.live_sessions AS l
    WHERE l.token_digest = p_digest AND s.token_digest = l.token_digest
        AND s.last_seen_at < clock_timestamp() - interval '1 minute';
$$;
-- +goose StatementEnd

-- End every session of the caller's user. False means that this session, or the
-- version it was checked against, is no longer current. A second change waits
-- for the user row, then sees the new version and changes nothing.
-- +goose StatementBegin
CREATE FUNCTION app.end_sessions(p_digest bytea, p_version integer) RETURNS boolean
LANGUAGE plpgsql VOLATILE SECURITY DEFINER
SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    owner uuid;
BEGIN
    UPDATE app.users AS u SET auth_version = u.auth_version + 1
    FROM app.live_sessions AS l
    WHERE l.token_digest = p_digest AND u.id = l.user_id AND u.auth_version = p_version
    RETURNING u.id INTO owner;
    DELETE FROM app.sessions WHERE user_id = owner;
    RETURN owner IS NOT NULL;
END;
$$;
-- +goose StatementEnd

-- Replace the password and leave only one new session, for the device that asked.
-- +goose StatementBegin
CREATE FUNCTION app.change_password(p_digest bytea, p_version integer, p_phc text, p_new_digest bytea) RETURNS boolean
LANGUAGE plpgsql VOLATILE SECURITY DEFINER
SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    owner uuid;
BEGIN
    SELECT user_id INTO owner FROM app.live_sessions WHERE token_digest = p_digest;
    IF NOT app.end_sessions(p_digest, p_version) THEN
        RETURN false;
    END IF;
    UPDATE app.users SET password_phc = p_phc WHERE id = owner;
    INSERT INTO app.sessions (token_digest, user_id, auth_version) VALUES (p_new_digest, owner, p_version + 1);
    RETURN true;
END;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION app.touch_session(bytea), app.end_sessions(bytea, integer),
    app.change_password(bytea, integer, text, bytea) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION app.touch_session(bytea), app.end_sessions(bytea, integer),
    app.change_password(bytea, integer, text, bytea) TO wallet_app;

-- +goose Down
-- Going back would accept old sessions again. Start the previous image instead.
-- +goose StatementBegin
DO $$ BEGIN RAISE EXCEPTION '007 is forward only'; END $$;
-- +goose StatementEnd
