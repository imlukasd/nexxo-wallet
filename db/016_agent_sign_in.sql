-- nexxo-fp: fb004686
-- +goose Up
-- An assistant signs in: the user allows it on a page of the wallet, a code
-- travels through the browser, and the assistant trades it for short tokens that
-- it renews. A pasted token keeps working. Both kinds are connections.
SET LOCAL ROLE wallet_owner;

-- The digests of the code, the family and the access token cover the address of
-- /mcp as well, so none of them is known to a server with another address.
-- One row is one connection for its whole life. A renewal replaces the digests
-- in it, so no history of tokens grows and an old token is known by its family.
CREATE TABLE app.agent_grants (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id uuid NOT NULL REFERENCES app.users (id),
    client text NOT NULL,
    name text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 40),
    can_prepare boolean NOT NULL,
    -- Of the user when the page was answered. A renewal never brings it up to date.
    auth_version integer NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    -- 30 days after the consent.
    expires_at timestamptz NOT NULL,
    last_used_at timestamptz,
    -- The code it was made from. The same code again ends the connection.
    code_digest bytea NOT NULL UNIQUE,
    family_digest bytea NOT NULL UNIQUE CHECK (octet_length(family_digest) = 32),
    refresh_digest bytea NOT NULL CHECK (octet_length(refresh_digest) = 32),
    access_digest bytea NOT NULL UNIQUE CHECK (octet_length(access_digest) = 32),
    access_expires_at timestamptz NOT NULL DEFAULT now() + interval '15 minutes',
    -- The pair before. Its access token serves requests that are under way.
    old_refresh_digest bytea,
    old_access_digest bytea UNIQUE,
    old_access_expires_at timestamptz,
    -- Whether the assistant has shown that it holds the current pair.
    confirmed boolean NOT NULL DEFAULT false
);
CREATE INDEX agent_grants_user ON app.agent_grants (user_id);

CREATE TABLE app.agent_codes (
    code_digest bytea PRIMARY KEY CHECK (octet_length(code_digest) = 32),
    user_id uuid NOT NULL REFERENCES app.users (id),
    client text NOT NULL,
    name text NOT NULL,
    redirect text NOT NULL,
    challenge bytea NOT NULL CHECK (octet_length(challenge) = 32),
    can_prepare boolean NOT NULL,
    auth_version integer NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL DEFAULT now() + interval '60 seconds',
    used_at timestamptz
);
CREATE INDEX agent_codes_user ON app.agent_codes (user_id);

-- The only definition of a live connection of this kind, like live_agent_tokens.
CREATE VIEW app.live_agent_grants AS
SELECT g.* FROM app.agent_grants AS g
JOIN app.users AS u ON u.id = g.user_id AND u.auth_version = g.auth_version
WHERE g.expires_at > clock_timestamp();
-- Every token that opens /mcp now, of both kinds, and what it allows.
CREATE VIEW app.live_agent_access AS
SELECT t.token_digest, t.user_id, t.name, true AS can_prepare FROM app.live_agent_tokens AS t
UNION ALL
SELECT g.access_digest, g.user_id, g.name, g.can_prepare FROM app.live_agent_grants AS g
WHERE g.access_expires_at > clock_timestamp()
UNION ALL
SELECT g.old_access_digest, g.user_id, g.name, g.can_prepare FROM app.live_agent_grants AS g
WHERE g.old_access_expires_at > clock_timestamp();
-- A new column goes last, so the previous image reads the view as before.
CREATE OR REPLACE VIEW app.agent_connections AS
SELECT t.id, t.user_id, t.name, t.created_at, t.expires_at, t.last_used_at, true AS can_prepare FROM app.live_agent_tokens AS t
UNION ALL
SELECT g.id, g.user_id, g.name, g.created_at, g.expires_at, g.last_used_at, g.can_prepare FROM app.live_agent_grants AS g;
REVOKE ALL ON app.agent_grants, app.agent_codes, app.live_agent_grants, app.live_agent_access FROM PUBLIC, wallet_app, wallet_agent;

-- Clears what has ended and tells whether one of the five places is free. The
-- caller holds the lock on the user row. A used code stays as long as its
-- connection, so that using it again is still noticed.
-- +goose StatementBegin
CREATE FUNCTION app.has_place(p_owner uuid) RETURNS boolean
LANGUAGE plpgsql VOLATILE
SET search_path = pg_catalog, pg_temp
AS $$
BEGIN
    DELETE FROM app.agent_tokens AS t
    WHERE t.user_id = p_owner AND NOT EXISTS (SELECT FROM app.live_agent_tokens AS l WHERE l.id = t.id);
    DELETE FROM app.agent_grants AS g
    WHERE g.user_id = p_owner AND NOT EXISTS (SELECT FROM app.live_agent_grants AS l WHERE l.id = g.id);
    DELETE FROM app.agent_codes AS c
    WHERE c.user_id = p_owner AND c.expires_at <= clock_timestamp()
        AND NOT EXISTS (SELECT FROM app.agent_grants AS g WHERE g.code_digest = c.code_digest);
    RETURN (SELECT count(*) FROM app.agent_tokens AS t WHERE t.user_id = p_owner)
        + (SELECT count(*) FROM app.agent_grants AS g WHERE g.user_id = p_owner) < 5;
END;
$$;
-- +goose StatementEnd

-- As in 013, but both kinds share the places.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION app.create_agent_token(p_session bytea, p_version integer, p_digest bytea, p_name text)
RETURNS TABLE (id uuid, created_at timestamptz, expires_at timestamptz)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER
SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    owner uuid;
BEGIN
    SELECT u.id INTO owner FROM app.users AS u
    WHERE u.id = (SELECT l.user_id FROM app.live_sessions AS l WHERE l.token_digest = p_session)
        AND u.auth_version = p_version
    FOR NO KEY UPDATE;
    IF owner IS NULL THEN
        RETURN;
    END IF;
    IF NOT app.has_place(owner) THEN
        RAISE EXCEPTION 'too many agent tokens' USING ERRCODE = 'AG002';
    END IF;
    RETURN QUERY
    INSERT INTO app.agent_tokens AS t (user_id, token_digest, name, auth_version)
    VALUES (owner, p_digest, p_name, p_version)
    RETURNING t.id, t.created_at, t.expires_at;
END;
$$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION app.revoke_agent_token(p_session bytea, p_id uuid) RETURNS boolean
LANGUAGE plpgsql VOLATILE SECURITY DEFINER
SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    owner uuid := (SELECT l.user_id FROM app.live_sessions AS l WHERE l.token_digest = p_session);
BEGIN
    DELETE FROM app.agent_tokens AS t WHERE t.id = p_id AND t.user_id = owner;
    DELETE FROM app.agent_grants AS g WHERE g.id = p_id AND g.user_id = owner;
    RETURN owner IS NOT NULL;
END;
$$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION app.token_owner(p_digest bytea) RETURNS uuid
LANGUAGE plpgsql STABLE
SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    owner uuid := (SELECT t.user_id FROM app.live_agent_access AS t WHERE t.token_digest = p_digest);
BEGIN
    IF owner IS NULL THEN
        RAISE EXCEPTION 'no such token' USING ERRCODE = 'AG001';
    END IF;
    RETURN owner;
END;
$$;
-- +goose StatementEnd

-- Like token_owner, for what needs the right to prepare transfers.
-- +goose StatementBegin
CREATE FUNCTION app.preparing_owner(p_digest bytea) RETURNS uuid
LANGUAGE plpgsql STABLE
SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    owner CONSTANT uuid := app.token_owner(p_digest);
BEGIN
    IF NOT EXISTS (SELECT FROM app.live_agent_access AS a WHERE a.token_digest = p_digest AND a.can_prepare) THEN
        RAISE EXCEPTION 'this connection only reads' USING ERRCODE = 'AG004';
    END IF;
    RETURN owner;
END;
$$;
-- +goose StatementEnd

-- The user said yes. False means that this session, or the version its password
-- was checked against, is no longer current.
-- +goose StatementBegin
CREATE FUNCTION app.approve_grant(p_session bytea, p_version integer, p_code bytea, p_client text, p_name text,
    p_redirect text, p_challenge bytea, p_prepare boolean) RETURNS boolean
LANGUAGE plpgsql VOLATILE SECURITY DEFINER
SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    owner uuid;
BEGIN
    SELECT u.id INTO owner FROM app.users AS u
    WHERE u.id = (SELECT l.user_id FROM app.live_sessions AS l WHERE l.token_digest = p_session)
        AND u.auth_version = p_version
    FOR NO KEY UPDATE;
    IF owner IS NULL THEN
        RETURN false;
    END IF;
    IF NOT app.has_place(owner) THEN
        RAISE EXCEPTION 'too many connections' USING ERRCODE = 'AG002';
    END IF;
    INSERT INTO app.agent_codes (code_digest, user_id, client, name, redirect, challenge, can_prepare, auth_version)
    VALUES (p_code, owner, p_client, p_name, p_redirect, p_challenge, p_prepare, p_version);
    RETURN true;
END;
$$;
-- +goose StatementEnd

-- Trades a code for a connection, or says in outcome why not. An exception here
-- would undo what a wrong or repeated code has to change, so there is none.
-- seconds is how long the access token lives.
-- Locks the user, then the code, like the consent.
-- +goose StatementBegin
CREATE FUNCTION app.redeem_code(p_code bytea, p_client text, p_redirect text, p_challenge bytea,
    p_family bytea, p_refresh bytea, p_access bytea) RETURNS TABLE (outcome text, can_prepare boolean, seconds integer)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER
SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    current integer;
    asked app.agent_codes;
BEGIN
    SELECT u.auth_version INTO current FROM app.users AS u
    WHERE u.id = (SELECT c.user_id FROM app.agent_codes AS c WHERE c.code_digest = p_code)
    FOR NO KEY UPDATE;
    -- Read after the wait: another call may have used the code.
    SELECT c.* INTO asked FROM app.agent_codes AS c WHERE c.code_digest = p_code FOR UPDATE;
    IF NOT FOUND THEN
        RETURN QUERY SELECT 'unknown'::text, false, 0;
        RETURN;
    END IF;
    IF asked.used_at IS NOT NULL THEN
        -- Two holders of one code. Nobody knows which of them is the thief.
        DELETE FROM app.agent_grants AS g WHERE g.code_digest = p_code;
        RETURN QUERY SELECT 'reused'::text, false, 0;
        RETURN;
    END IF;
    UPDATE app.agent_codes AS c SET used_at = clock_timestamp() WHERE c.code_digest = p_code;
    IF (asked.client = p_client AND asked.redirect = p_redirect AND asked.challenge = p_challenge) IS NOT TRUE THEN
        RETURN QUERY SELECT 'mismatch'::text, false, 0;
    ELSIF asked.expires_at <= clock_timestamp() OR asked.auth_version <> current THEN
        RETURN QUERY SELECT 'expired'::text, false, 0;
    ELSIF NOT app.has_place(asked.user_id) THEN
        RETURN QUERY SELECT 'too_many'::text, false, 0;
    ELSE
        INSERT INTO app.agent_grants (user_id, client, name, can_prepare, auth_version, created_at, expires_at,
            code_digest, family_digest, refresh_digest, access_digest)
        VALUES (asked.user_id, asked.client, asked.name, asked.can_prepare, asked.auth_version, asked.created_at,
            asked.created_at + interval '30 days', p_code, p_family, p_refresh, p_access);
        RETURN QUERY SELECT 'granted'::text, asked.can_prepare, 900;
    END IF;
END;
$$;
-- +goose StatementEnd

-- Replaces the pair of tokens. The refresh token before is accepted once more
-- while nobody has used the new pair, because its answer may have got lost. Any
-- other old one means two holders, and the connection ends for both. That is an
-- outcome and no exception, which would bring the connection back. Neither the
-- end nor the version of the user moves here.
-- +goose StatementBegin
CREATE FUNCTION app.refresh_grant(p_client text, p_family bytea, p_old bytea, p_refresh bytea, p_access bytea)
RETURNS TABLE (outcome text, can_prepare boolean, seconds integer)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER
SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    held app.agent_grants;
BEGIN
    SELECT g.* INTO held FROM app.agent_grants AS g WHERE g.family_digest = p_family AND g.client = p_client FOR UPDATE;
    -- Read after the wait: the password may have changed.
    IF NOT FOUND OR NOT EXISTS (SELECT FROM app.live_agent_grants AS l WHERE l.id = held.id) THEN
        RETURN QUERY SELECT 'unknown'::text, false, 0;
        RETURN;
    END IF;
    IF held.refresh_digest = p_old THEN
        UPDATE app.agent_grants AS g SET old_refresh_digest = g.refresh_digest,
            old_access_digest = g.access_digest, old_access_expires_at = g.access_expires_at
        WHERE g.id = held.id;
    ELSIF (held.old_refresh_digest = p_old AND NOT held.confirmed) IS NOT TRUE THEN
        DELETE FROM app.agent_grants AS g WHERE g.id = held.id;
        RETURN QUERY SELECT 'reused'::text, false, 0;
        RETURN;
    END IF;
    -- No token promises more than what is left of the connection.
    RETURN QUERY
    UPDATE app.agent_grants AS g SET refresh_digest = p_refresh, access_digest = p_access,
        access_expires_at = least(now() + interval '15 minutes', g.expires_at), confirmed = false
    WHERE g.id = held.id
    RETURNING 'refreshed'::text, g.can_prepare, greatest(0, floor(extract(epoch FROM g.access_expires_at - now())))::integer;
END;
$$;
-- +goose StatementEnd

-- As in 013, and it tells what the token allows. The use of the current token of
-- a connection confirms the pair at once, the time only once a minute.
DROP FUNCTION app.agent_identity(bytea);
-- +goose StatementBegin
CREATE FUNCTION app.agent_identity(p_digest bytea) RETURNS TABLE (user_id uuid, handle text, can_prepare boolean)
LANGUAGE sql VOLATILE SECURITY DEFINER
SET search_path = pg_catalog, pg_temp
AS $$
    UPDATE app.agent_tokens AS t SET last_used_at = clock_timestamp()
    WHERE t.token_digest = p_digest
        AND (t.last_used_at IS NULL OR t.last_used_at < clock_timestamp() - interval '1 minute');
    UPDATE app.agent_grants AS g SET last_used_at = clock_timestamp(), confirmed = g.confirmed OR g.access_digest = p_digest
    WHERE (g.access_digest = p_digest OR g.old_access_digest = p_digest)
        AND (g.last_used_at IS NULL OR g.last_used_at < clock_timestamp() - interval '1 minute'
            OR NOT g.confirmed AND g.access_digest = p_digest);
    SELECT u.id, u.handle, a.can_prepare FROM app.live_agent_access AS a JOIN app.users AS u ON u.id = a.user_id
    WHERE a.token_digest = p_digest;
$$;
-- +goose StatementEnd

-- As in 014 and 015, but only with the right to prepare.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION app.agent_prepare(p_digest bytea, p_targets text[], p_amounts bigint[])
RETURNS TABLE (outcome text, intent_id uuid, expires_at timestamptz, target text)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER
SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    payer uuid := app.preparing_owner(p_digest);
    lines CONSTANT integer := cardinality(p_targets);
    since timestamptz;
    waiting integer;
    same record;
    wrong record;
BEGIN
    -- Without it a waiting call would not see what the one before it stored.
    IF current_setting('transaction_isolation') <> 'read committed' THEN
        RAISE EXCEPTION 'an intent requires READ COMMITTED' USING ERRCODE = '25000';
    END IF;
    IF array_ndims(p_targets) IS DISTINCT FROM 1 OR array_ndims(p_amounts) IS DISTINCT FROM 1
        OR array_lower(p_targets, 1) <> 1 OR array_lower(p_amounts, 1) <> 1
        OR lines <> cardinality(p_amounts) OR lines > 20 THEN
        RAISE EXCEPTION 'invalid intent arguments' USING ERRCODE = '22023';
    END IF;
    IF EXISTS (
        SELECT FROM unnest(p_targets, p_amounts) AS l(handle, amount)
        WHERE l.handle IS NULL OR l.handle COLLATE "C" !~ '^[a-z0-9_]{3,20}$'
            OR l.amount IS NULL OR l.amount NOT BETWEEN 1 AND 1000000
    ) OR (SELECT count(DISTINCT t.handle COLLATE "C") FROM unnest(p_targets) AS t(handle)) <> lines
        OR (SELECT sum(a.amount) FROM unnest(p_amounts) AS a(amount)) > 1000000 THEN
        RAISE EXCEPTION 'invalid intent arguments' USING ERRCODE = '22023';
    END IF;

    -- One at a time for each user, so parallel calls cannot pass the limit or
    -- store the same intent twice. A payment does not take this lock.
    PERFORM FROM app.users AS u WHERE u.id = payer FOR NO KEY UPDATE;
    payer := app.preparing_owner(p_digest); -- it can have ended during the wait
    IF EXISTS (SELECT FROM app.write_stops WHERE cleared_at IS NULL) THEN
        RAISE EXCEPTION 'writes are stopped' USING ERRCODE = 'WS001';
    END IF;

    -- A free name could belong to a stranger by the time of the confirmation.
    SELECT l.handle, u.id INTO wrong
    FROM unnest(p_targets) WITH ORDINALITY AS l(handle, line)
    LEFT JOIN app.users AS u ON u.handle = l.handle COLLATE "C"
    WHERE u.id IS NULL OR u.id = payer ORDER BY l.line LIMIT 1;
    IF FOUND THEN
        RETURN QUERY SELECT CASE WHEN wrong.id IS NULL THEN 'recipient_not_found' ELSE 'self_transfer' END,
            NULL::uuid, NULL::timestamptz, wrong.handle;
        RETURN;
    END IF;

    since := clock_timestamp();
    SELECT s.id, s.expires_at INTO same FROM app.intent_states AS s
    WHERE s.owner = payer AND s.expires_at > since AND s.state = 'awaiting'
        AND s.targets = p_targets COLLATE "C" AND s.amounts = p_amounts
    LIMIT 1;
    IF FOUND THEN
        RETURN QUERY SELECT 'open'::text, same.id, same.expires_at, NULL::text;
        RETURN;
    END IF;
    SELECT count(*) INTO waiting FROM app.intent_states AS s
    WHERE s.owner = payer AND s.expires_at > since AND s.state = 'awaiting';
    IF waiting >= 5 THEN
        RETURN QUERY SELECT 'too_many_open'::text, NULL::uuid, NULL::timestamptz, NULL::text;
        RETURN;
    END IF;

    INSERT INTO app.intents AS i (owner, total, prepared_by)
    SELECT payer, (SELECT sum(a.amount) FROM unnest(p_amounts) AS a(amount)), t.name
    FROM app.live_agent_access AS t WHERE t.token_digest = p_digest
    RETURNING i.id, i.expires_at INTO STRICT same;
    INSERT INTO app.intent_lines (intent_id, line, target, amount)
    SELECT same.id, l.line, l.handle, l.amount
    FROM unnest(p_targets, p_amounts) WITH ORDINALITY AS l(handle, amount, line);
    RETURN QUERY SELECT 'created'::text, same.id, same.expires_at, NULL::text;
END;
$$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION app.agent_intent(p_digest bytea, p_id uuid)
RETURNS TABLE (state text, reason text, transaction_ids uuid[], expires_at timestamptz)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER
SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    payer CONSTANT uuid := app.preparing_owner(p_digest);
    found_intent record;
BEGIN
    -- An older snapshot would miss a payment that committed during the wait.
    IF current_setting('transaction_isolation') <> 'read committed' THEN
        RAISE EXCEPTION 'an intent requires READ COMMITTED' USING ERRCODE = '25000';
    END IF;
    SELECT s.* INTO found_intent FROM app.intent_states AS s WHERE s.owner = payer AND s.id = p_id;
    IF NOT FOUND THEN
        RETURN;
    END IF;
    -- "Expired" is final. A payment that began in time can still be running, so
    -- wait for its lock and look again. No new one can start after the time.
    IF found_intent.state = 'expired' THEN
        PERFORM FROM app.intents AS i WHERE i.id = p_id FOR SHARE;
        SELECT s.* INTO STRICT found_intent FROM app.intent_states AS s WHERE s.id = p_id;
    END IF;
    RETURN QUERY SELECT found_intent.state, found_intent.reason, found_intent.transaction_ids, found_intent.expires_at;
END;
$$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION app.agent_recipients(p_digest bytea, p_query text) RETURNS TABLE (handle text, paid_before boolean)
LANGUAGE plpgsql STABLE SECURITY DEFINER
SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    payer CONSTANT uuid := app.preparing_owner(p_digest);
BEGIN
    IF (p_query COLLATE "C" ~ '^[a-z0-9_]{1,20}$') IS NOT TRUE THEN
        RAISE EXCEPTION 'invalid query' USING ERRCODE = '22023';
    END IF;
    RETURN QUERY
    -- Jumps from one person to the next in decisions_between. A plain DISTINCT
    -- would read every payment this user has ever made.
    WITH RECURSIVE paid(id) AS (
        (SELECT d.credit FROM app.decisions AS d
        WHERE d.debit = payer AND d.outcome = 'posted' ORDER BY d.credit LIMIT 1)
        UNION ALL
        SELECT (SELECT d.credit FROM app.decisions AS d
            WHERE d.debit = payer AND d.outcome = 'posted' AND d.credit > p.id ORDER BY d.credit LIMIT 1)
        FROM paid AS p WHERE p.id IS NOT NULL
    ), found AS (
        -- Not LIKE: an underscore is a letter of a handle.
        SELECT u.handle AS name, true AS known FROM paid AS p JOIN app.users AS u ON u.id = p.id
        WHERE strpos(u.handle, p_query) > 0
        UNION ALL
        SELECT u.handle, false FROM app.users AS u
        WHERE u.handle = p_query AND u.id <> payer AND NOT EXISTS (
            SELECT FROM app.decisions AS d WHERE d.debit = payer AND d.credit = u.id AND d.outcome = 'posted'
        )
    )
    SELECT f.name, f.known FROM found AS f ORDER BY f.name = p_query DESC, f.name COLLATE "C" LIMIT 11;
END;
$$;
-- +goose StatementEnd

REVOKE ALL ON FUNCTION app.has_place(uuid), app.preparing_owner(bytea), app.agent_identity(bytea),
    app.approve_grant(bytea, integer, bytea, text, text, text, bytea, boolean),
    app.redeem_code(bytea, text, text, bytea, bytea, bytea, bytea),
    app.refresh_grant(text, bytea, bytea, bytea, bytea) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION app.approve_grant(bytea, integer, bytea, text, text, text, bytea, boolean),
    app.redeem_code(bytea, text, text, bytea, bytea, bytea, bytea),
    app.refresh_grant(text, bytea, bytea, bytea, bytea) TO wallet_app;
GRANT EXECUTE ON FUNCTION app.agent_identity(bytea) TO wallet_agent;

-- +goose Down
-- Going back would leave assistants without an answer. Start the previous image instead.
-- +goose StatementBegin
DO $$ BEGIN RAISE EXCEPTION '016 is forward only'; END $$;
-- +goose StatementEnd
