-- nexxo-fp: ecca5226
-- +goose Up
-- An AI assistant reads one wallet through its own login, wallet_agent. That
-- role has no right on any table or view. It runs the four agent functions
-- below, and each of them starts from the digest of a token, never a user ID.
SET LOCAL ROLE wallet_owner;

CREATE TABLE app.agent_tokens (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id uuid NOT NULL REFERENCES app.users (id),
    token_digest bytea NOT NULL UNIQUE CHECK (octet_length(token_digest) = 32),
    -- Chosen by the user, to tell connections apart.
    name text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 40),
    auth_version integer NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL DEFAULT now() + interval '30 days',
    last_used_at timestamptz
);
CREATE INDEX agent_tokens_user ON app.agent_tokens (user_id);

-- The only definition of a valid token. Like a session it ends with a password
-- change and with signing out everywhere.
CREATE VIEW app.live_agent_tokens AS
SELECT t.* FROM app.agent_tokens AS t
JOIN app.users AS u ON u.id = t.user_id AND u.auth_version = t.auth_version
WHERE t.expires_at > clock_timestamp();
-- What the wallet page may see.
CREATE VIEW app.agent_connections AS
SELECT id, user_id, name, created_at, expires_at, last_used_at FROM app.live_agent_tokens;
REVOKE ALL ON app.agent_tokens, app.live_agent_tokens, app.agent_connections FROM PUBLIC, wallet_app, wallet_agent;
GRANT SELECT ON app.agent_connections TO wallet_app;

-- Pages of a period or of one person, newest first. Without these a question
-- about last month would read everything since. The third also does the work of
-- the pair index of 008. Building them holds up transfers until commit.
-- Taken at once: a weaker lock that grows at DROP INDEX could deadlock with a
-- transfer that has read this table and waits to write. The foreign key above
-- locks users first, as a signup does.
LOCK TABLE app.decisions IN ACCESS EXCLUSIVE MODE;
CREATE INDEX decisions_sent ON app.decisions (debit, recorded_at DESC, seq DESC) WHERE outcome = 'posted';
CREATE INDEX decisions_received ON app.decisions (credit, recorded_at DESC, seq DESC) WHERE outcome = 'posted';
CREATE INDEX decisions_between ON app.decisions (debit, credit, recorded_at DESC, seq DESC) WHERE outcome = 'posted';
DROP INDEX app.decisions_posted_pair;

-- No row means that this session, or the version its password was checked
-- against, is no longer current. The user row is locked, so parallel requests
-- cannot pass the limit and a password change comes entirely before or after.
-- +goose StatementBegin
CREATE FUNCTION app.create_agent_token(p_session bytea, p_version integer, p_digest bytea, p_name text)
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
    DELETE FROM app.agent_tokens AS t
    WHERE t.user_id = owner AND NOT EXISTS (SELECT FROM app.live_agent_tokens AS l WHERE l.id = t.id);
    IF (SELECT count(*) FROM app.agent_tokens AS t WHERE t.user_id = owner) >= 5 THEN
        RAISE EXCEPTION 'too many agent tokens' USING ERRCODE = 'AG002';
    END IF;
    RETURN QUERY
    INSERT INTO app.agent_tokens AS t (user_id, token_digest, name, auth_version)
    VALUES (owner, p_digest, p_name, p_version)
    RETURNING t.id, t.created_at, t.expires_at;
END;
$$;
-- +goose StatementEnd

-- False means that the session is over. Somebody else's token stays untouched,
-- and the answer does not tell.
-- +goose StatementBegin
CREATE FUNCTION app.revoke_agent_token(p_session bytea, p_id uuid) RETURNS boolean
LANGUAGE plpgsql VOLATILE SECURITY DEFINER
SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    owner uuid := (SELECT l.user_id FROM app.live_sessions AS l WHERE l.token_digest = p_session);
BEGIN
    DELETE FROM app.agent_tokens AS t WHERE t.id = p_id AND t.user_id = owner;
    RETURN owner IS NOT NULL;
END;
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION app.token_owner(p_digest bytea) RETURNS uuid
LANGUAGE plpgsql STABLE
SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    owner uuid := (SELECT t.user_id FROM app.live_agent_tokens AS t WHERE t.token_digest = p_digest);
BEGIN
    IF owner IS NULL THEN
        RAISE EXCEPTION 'no such token' USING ERRCODE = 'AG001';
    END IF;
    RETURN owner;
END;
$$;
-- +goose StatementEnd

-- Whose token this is, or no row. Notes the use, at most once a minute.
-- +goose StatementBegin
CREATE FUNCTION app.agent_identity(p_digest bytea) RETURNS TABLE (user_id uuid, handle text)
LANGUAGE sql VOLATILE SECURITY DEFINER
SET search_path = pg_catalog, pg_temp
AS $$
    UPDATE app.agent_tokens AS t SET last_used_at = clock_timestamp()
    WHERE t.token_digest = p_digest
        AND (t.last_used_at IS NULL OR t.last_used_at < clock_timestamp() - interval '1 minute');
    SELECT u.id, u.handle FROM app.live_agent_tokens AS t JOIN app.users AS u ON u.id = t.user_id
    WHERE t.token_digest = p_digest;
$$;
-- +goose StatementEnd

-- The stored balance, without a look at the ledger. The ledger check and the
-- wallet itself find entries that are missing. No row means no wallet.
-- +goose StatementBegin
CREATE FUNCTION app.agent_balance(p_digest bytea) RETURNS TABLE (balance text, as_of timestamptz)
LANGUAGE sql STABLE SECURITY DEFINER
SET search_path = pg_catalog, pg_temp
AS $$
    SELECT w.balance::text, statement_timestamp() FROM app.wallets AS w WHERE w.id = app.token_owner(p_digest);
$$;
-- +goose StatementEnd

-- One page, newest first. NULL means no filter. p_before is an entry of the same
-- wallet, and the page starts after it. Each side reads at most one page from an
-- index that is already in this order.
-- +goose StatementBegin
CREATE FUNCTION app.agent_transactions(p_digest bytea, p_direction text, p_counterparty text,
    p_from timestamptz, p_to timestamptz, p_before uuid, p_limit integer)
RETURNS TABLE (id uuid, direction text, amount text, counterparty text, recorded_at timestamptz)
LANGUAGE plpgsql STABLE SECURITY DEFINER
SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    owner CONSTANT uuid := app.token_owner(p_digest);
    since CONSTANT timestamptz := COALESCE(p_from, '-infinity');
    until CONSTANT timestamptz := COALESCE(p_to, 'infinity');
    last_at timestamptz := 'infinity';
    last_seq bigint := 0;
    other uuid;
BEGIN
    IF p_direction NOT IN ('sent', 'received') OR p_limit IS NULL OR p_limit NOT BETWEEN 1 AND 21 THEN
        RAISE EXCEPTION 'invalid page' USING ERRCODE = '22023';
    END IF;
    IF p_before IS NOT NULL THEN
        SELECT d.recorded_at, d.seq INTO last_at, last_seq FROM app.decisions AS d
        WHERE d.id = p_before AND d.outcome = 'posted' AND owner IN (d.debit, d.credit);
        IF NOT FOUND THEN
            RAISE EXCEPTION 'no such entry' USING ERRCODE = 'AG003';
        END IF;
    END IF;
    IF p_counterparty IS NULL THEN
        RETURN QUERY
        SELECT e.id, e.direction, e.amount::text, u.handle, e.recorded_at
        FROM (
            (SELECT d.id, 'sent' AS direction, d.amount, d.credit AS other, d.recorded_at, d.seq FROM app.decisions AS d
            WHERE d.debit = owner AND d.outcome = 'posted' AND p_direction IS DISTINCT FROM 'received'
                AND d.recorded_at >= since AND d.recorded_at < until AND (d.recorded_at, d.seq) < (last_at, last_seq)
            ORDER BY d.recorded_at DESC, d.seq DESC LIMIT p_limit)
            UNION ALL
            (SELECT d.id, CASE d.kind WHEN 'seed' THEN 'opening' ELSE 'received' END, d.amount, d.debit, d.recorded_at, d.seq
            FROM app.decisions AS d
            WHERE d.credit = owner AND d.outcome = 'posted' AND p_direction IS DISTINCT FROM 'sent'
                AND (p_direction IS NULL OR d.kind = 'send')
                AND d.recorded_at >= since AND d.recorded_at < until AND (d.recorded_at, d.seq) < (last_at, last_seq)
            ORDER BY d.recorded_at DESC, d.seq DESC LIMIT p_limit)
        ) AS e LEFT JOIN app.users AS u ON u.id = e.other
        ORDER BY e.recorded_at DESC, e.seq DESC LIMIT p_limit;
        RETURN;
    END IF;
    -- An unknown name gives an empty page, like a person without payments.
    SELECT u.id INTO other FROM app.users AS u WHERE u.handle = p_counterparty;
    RETURN QUERY
    SELECT e.id, e.direction, e.amount::text, p_counterparty, e.recorded_at
    FROM (
        (SELECT d.id, 'sent' AS direction, d.amount, d.recorded_at, d.seq FROM app.decisions AS d
        WHERE d.debit = owner AND d.credit = other AND d.outcome = 'posted' AND p_direction IS DISTINCT FROM 'received'
            AND d.recorded_at >= since AND d.recorded_at < until AND (d.recorded_at, d.seq) < (last_at, last_seq)
        ORDER BY d.recorded_at DESC, d.seq DESC LIMIT p_limit)
        UNION ALL
        (SELECT d.id, 'received', d.amount, d.recorded_at, d.seq FROM app.decisions AS d
        WHERE d.debit = other AND d.credit = owner AND d.outcome = 'posted' AND p_direction IS DISTINCT FROM 'sent'
            AND d.recorded_at >= since AND d.recorded_at < until AND (d.recorded_at, d.seq) < (last_at, last_seq)
        ORDER BY d.recorded_at DESC, d.seq DESC LIMIT p_limit)
    ) AS e
    ORDER BY e.recorded_at DESC, e.seq DESC LIMIT p_limit;
END;
$$;
-- +goose StatementEnd

-- Totals from p_from up to, not including, p_to. p_group is none, month in
-- p_zone, or person. The opening credit has its own column and belongs to no
-- person. The work grows with the entries of the period, so the period is
-- limited to 366 days, and the role has a time limit.
-- +goose StatementBegin
CREATE FUNCTION app.agent_summary(p_digest bytea, p_from timestamptz, p_to timestamptz, p_zone text, p_group text)
RETURNS TABLE (label text, sent text, sent_count integer, received text, received_count integer, opening text)
LANGUAGE plpgsql STABLE SECURITY DEFINER
SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    owner CONSTANT uuid := app.token_owner(p_digest);
BEGIN
    -- Two more hours than 366 days, for a period in which clocks change.
    IF (p_from < p_to AND p_to <= p_from + interval '8786 hours' AND p_group IN ('none', 'month', 'person')) IS NOT TRUE THEN
        RAISE EXCEPTION 'invalid period' USING ERRCODE = '22023';
    END IF;
    PERFORM p_from AT TIME ZONE p_zone;
    RETURN QUERY
    WITH entries AS (
        SELECT 'sent' AS side, d.amount, d.credit AS other, d.recorded_at FROM app.decisions AS d
        WHERE d.debit = owner AND d.outcome = 'posted' AND d.recorded_at >= p_from AND d.recorded_at < p_to
        UNION ALL
        SELECT CASE d.kind WHEN 'seed' THEN 'opening' ELSE 'received' END, d.amount, d.debit, d.recorded_at FROM app.decisions AS d
        WHERE d.credit = owner AND d.outcome = 'posted' AND d.recorded_at >= p_from AND d.recorded_at < p_to
    ), named AS (
        SELECT CASE p_group WHEN 'month' THEN to_char(e.recorded_at AT TIME ZONE p_zone, 'YYYY-MM') WHEN 'person' THEN u.handle ELSE '' END AS name,
            e.side, e.amount
        FROM entries AS e LEFT JOIN app.users AS u ON p_group = 'person' AND u.id = e.other
        WHERE p_group <> 'person' OR e.side <> 'opening'
        -- A period without entries still has totals.
        UNION ALL SELECT '', 'none', 0 WHERE p_group = 'none'
    )
    SELECT n.name, COALESCE(sum(n.amount) FILTER (WHERE n.side = 'sent'), 0)::text, (count(*) FILTER (WHERE n.side = 'sent'))::integer,
        COALESCE(sum(n.amount) FILTER (WHERE n.side = 'received'), 0)::text, (count(*) FILTER (WHERE n.side = 'received'))::integer,
        COALESCE(sum(n.amount) FILTER (WHERE n.side = 'opening'), 0)::text
    FROM named AS n GROUP BY n.name
    -- Months in order, people by how much moved. One more person than an answer shows.
    ORDER BY CASE p_group WHEN 'person' THEN sum(n.amount) END DESC, n.name
    LIMIT CASE p_group WHEN 'person' THEN 21 END;
END;
$$;
-- +goose StatementEnd

REVOKE ALL ON FUNCTION app.create_agent_token(bytea, integer, bytea, text), app.revoke_agent_token(bytea, uuid),
    app.token_owner(bytea), app.agent_identity(bytea), app.agent_balance(bytea),
    app.agent_transactions(bytea, text, text, timestamptz, timestamptz, uuid, integer),
    app.agent_summary(bytea, timestamptz, timestamptz, text, text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION app.create_agent_token(bytea, integer, bytea, text), app.revoke_agent_token(bytea, uuid) TO wallet_app;
GRANT USAGE ON SCHEMA app TO wallet_agent;
GRANT EXECUTE ON FUNCTION app.agent_identity(bytea), app.agent_balance(bytea),
    app.agent_transactions(bytea, text, text, timestamptz, timestamptz, uuid, integer),
    app.agent_summary(bytea, timestamptz, timestamptz, text, text) TO wallet_agent;

-- +goose Down
-- Going back would leave assistants without an answer. Start the previous image instead.
-- +goose StatementBegin
DO $$ BEGIN RAISE EXCEPTION '013 is forward only'; END $$;
-- +goose StatementEnd
