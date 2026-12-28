-- nexxo-fp: d7a48795
-- +goose Up
-- An assistant prepares a transfer and only the wallet can confirm it. Nothing
-- here moves money: app.send and app.send_batch stay as they are.
SET LOCAL ROLE wallet_owner;

-- What an intent says never changes, and no intent is ever deleted: its key
-- would then pass as the key of an ordinary payment. Whether it was paid is not
-- stored here, because only the ledger knows.
CREATE TABLE app.intents (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    owner uuid NOT NULL REFERENCES app.users (id),
    k uuid NOT NULL DEFAULT gen_random_uuid(),
    total bigint NOT NULL CHECK (total BETWEEN 1 AND 1000000),
    -- The name of the connection. Its token can be deleted before the intent ends.
    prepared_by text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL DEFAULT now() + interval '30 minutes',
    dismissed_at timestamptz,
    CONSTRAINT intents_key UNIQUE (owner, k)
);
-- Finds the intents that can still be open without reading older ones.
CREATE INDEX intents_open ON app.intents (owner, expires_at);
CREATE TABLE app.intent_lines (
    intent_id uuid NOT NULL REFERENCES app.intents (id),
    line smallint NOT NULL CHECK (line BETWEEN 1 AND 20),
    target text COLLATE "C" NOT NULL CHECK (target ~ '^[a-z0-9_]{3,20}$'),
    amount bigint NOT NULL CHECK (amount BETWEEN 1 AND 1000000),
    PRIMARY KEY (intent_id, line),
    UNIQUE (intent_id, target)
);

-- The only definition of a state. The ledger comes first, then the user, then
-- the clock.
CREATE VIEW app.intent_states AS
SELECT i.id, i.owner, i.k, i.total, i.prepared_by, i.created_at, i.expires_at,
    CASE WHEN d.outcome = 'posted' THEN 'posted'
        WHEN d.outcome IS NOT NULL THEN 'refused'
        WHEN i.dismissed_at IS NOT NULL THEN 'dismissed'
        WHEN i.expires_at <= clock_timestamp() THEN 'expired'
        ELSE 'awaiting' END AS state,
    CASE WHEN d.outcome <> 'posted' THEN d.outcome END AS reason,
    COALESCE(d.paid, '{}') AS transaction_ids,
    l.targets, l.amounts
FROM app.intents AS i
CROSS JOIN LATERAL (
    SELECT array_agg(s.target ORDER BY s.line) AS targets, array_agg(s.amount ORDER BY s.line) AS amounts
    FROM app.intent_lines AS s WHERE s.intent_id = i.id
) AS l
LEFT JOIN LATERAL (
    SELECT o.outcome, CASE WHEN o.outcome = 'posted' THEN ARRAY[o.id] END AS paid
    FROM app.decisions AS o WHERE o.kind = 'send' AND o.debit = i.owner AND o.k = i.k
    UNION ALL
    SELECT b.outcome, (SELECT array_agg(p.decision_id ORDER BY p.line) FROM app.batch_lines AS p
        WHERE p.batch_id = b.id AND p.decision_id IS NOT NULL)
    FROM app.batches AS b WHERE b.debit = i.owner AND b.k = i.k
) AS d ON true;

-- What the wallet page may see. The key only while it can still pay, and when
-- each person was last paid, so the user notices a repeated or a first payment.
CREATE VIEW app.wallet_intents AS
SELECT s.id, s.owner, CASE WHEN s.state = 'awaiting' THEN s.k END AS k, s.total, s.prepared_by, s.created_at, s.expires_at,
    s.state, s.reason, s.transaction_ids, s.targets, s.amounts,
    ARRAY(
        SELECT (SELECT d.recorded_at FROM app.decisions AS d
            WHERE d.debit = s.owner AND d.credit = u.id AND d.outcome = 'posted' ORDER BY d.recorded_at DESC, d.seq DESC LIMIT 1)
        FROM unnest(s.targets) WITH ORDINALITY AS t(target, line) LEFT JOIN app.users AS u ON u.handle = t.target
        ORDER BY t.line
    ) AS last_paid_at
FROM app.intent_states AS s;
REVOKE ALL ON app.intents, app.intent_lines, app.intent_states, app.wallet_intents FROM PUBLIC, wallet_app, wallet_agent;
GRANT SELECT ON app.wallet_intents TO wallet_app;

-- Stores an intent, or says in outcome why not. target names the line that can
-- never be paid. Money is not looked at: only the confirmation decides that.
-- +goose StatementBegin
CREATE FUNCTION app.agent_prepare(p_digest bytea, p_targets text[], p_amounts bigint[])
RETURNS TABLE (outcome text, intent_id uuid, expires_at timestamptz, target text)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER
SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    payer uuid := app.token_owner(p_digest);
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
    payer := app.token_owner(p_digest); -- it can have ended during the wait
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
    FROM app.live_agent_tokens AS t WHERE t.token_digest = p_digest
    RETURNING i.id, i.expires_at INTO STRICT same;
    INSERT INTO app.intent_lines (intent_id, line, target, amount)
    SELECT same.id, l.line, l.handle, l.amount
    FROM unnest(p_targets, p_amounts) WITH ORDINALITY AS l(handle, amount, line);
    RETURN QUERY SELECT 'created'::text, same.id, same.expires_at, NULL::text;
END;
$$;
-- +goose StatementEnd

-- No row for an unknown intent or somebody else's. Never returns the key.
-- +goose StatementBegin
CREATE FUNCTION app.agent_intent(p_digest bytea, p_id uuid)
RETURNS TABLE (state text, reason text, transaction_ids uuid[], expires_at timestamptz)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER
SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    payer CONSTANT uuid := app.token_owner(p_digest);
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

-- Runs in the transaction of the payment, before app.send or app.send_batch, so
-- the lock lasts until the money has moved or not. Locks are taken in the order
-- intent, wallets, shards. A key without an intent is an ordinary payment.
-- +goose StatementBegin
CREATE FUNCTION app.claim_intent(p_actor uuid, p_key uuid, p_targets text[], p_amounts bigint[]) RETURNS void
LANGUAGE plpgsql VOLATILE SECURITY DEFINER
SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    intent uuid;
    current record;
BEGIN
    SELECT i.id INTO intent FROM app.intents AS i WHERE i.owner = p_actor AND i.k = p_key FOR NO KEY UPDATE;
    IF NOT FOUND THEN
        RETURN;
    END IF;
    -- A new statement after the wait sees a payment that committed meanwhile.
    SELECT s.state, s.targets, s.amounts INTO STRICT current FROM app.intent_states AS s WHERE s.id = intent;
    -- The ledger answers a decided key itself, also after the time is over.
    IF current.state IN ('posted', 'refused') THEN
        RETURN;
    END IF;
    IF (current.targets = p_targets COLLATE "C" AND current.amounts = p_amounts) IS NOT TRUE THEN
        RAISE EXCEPTION 'not what the intent says' USING ERRCODE = 'IT002';
    END IF;
    IF current.state <> 'awaiting' THEN
        RAISE EXCEPTION 'the intent is closed' USING ERRCODE = 'IT001';
    END IF;
    PERFORM set_config('app.claimed_intent', intent::text, true); -- for app.require_claim
END;
$$;
-- +goose StatementEnd

-- The ledger refuses a payment under the key of an intent that its transaction
-- did not claim. The previous image, and any later route that forgets the claim,
-- would otherwise pay closed intents or other lines. This does not protect
-- against a server that lies, which could also pay under a new key.
-- +goose StatementBegin
CREATE FUNCTION app.require_claim() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER
SET search_path = pg_catalog, pg_temp
AS $$
BEGIN
    IF EXISTS (
        SELECT FROM app.intents AS i WHERE i.owner = NEW.debit AND i.k = NEW.k
            AND i.id::text IS DISTINCT FROM current_setting('app.claimed_intent', true)
    ) THEN
        RAISE EXCEPTION 'the intent of this key was not claimed' USING ERRCODE = 'IT003';
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd
-- Each one waits for running payments and holds up new ones until 014 commits. A
-- batch writes app.batches first, so any other order could deadlock with it.
CREATE TRIGGER require_claim BEFORE INSERT ON app.batches
FOR EACH ROW EXECUTE FUNCTION app.require_claim();
CREATE TRIGGER require_claim BEFORE INSERT ON app.decisions
FOR EACH ROW WHEN (NEW.kind = 'send') EXECUTE FUNCTION app.require_claim();

-- Returns the state after the call, or NULL for an unknown intent. Do not fold
-- this into one UPDATE: its condition would be read before the wait for a
-- payment, and the user would be told "dismissed" although the money has moved.
-- +goose StatementBegin
CREATE FUNCTION app.dismiss_intent(p_actor uuid, p_id uuid) RETURNS text
LANGUAGE plpgsql VOLATILE SECURITY DEFINER
SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    result text;
BEGIN
    IF current_setting('transaction_isolation') <> 'read committed' THEN
        RAISE EXCEPTION 'an intent requires READ COMMITTED' USING ERRCODE = '25000';
    END IF;
    PERFORM FROM app.intents AS i WHERE i.id = p_id AND i.owner = p_actor FOR NO KEY UPDATE;
    IF NOT FOUND THEN
        RETURN NULL;
    END IF;
    SELECT s.state INTO STRICT result FROM app.intent_states AS s WHERE s.id = p_id;
    IF result = 'awaiting' THEN
        UPDATE app.intents SET dismissed_at = clock_timestamp() WHERE id = p_id;
        result := 'dismissed';
    END IF;
    RETURN result;
END;
$$;
-- +goose StatementEnd

REVOKE ALL ON FUNCTION app.agent_prepare(bytea, text[], bigint[]), app.agent_intent(bytea, uuid),
    app.claim_intent(uuid, uuid, text[], bigint[]), app.dismiss_intent(uuid, uuid), app.require_claim() FROM PUBLIC;
GRANT EXECUTE ON FUNCTION app.agent_prepare(bytea, text[], bigint[]), app.agent_intent(bytea, uuid) TO wallet_agent;
GRANT EXECUTE ON FUNCTION app.claim_intent(uuid, uuid, text[], bigint[]), app.dismiss_intent(uuid, uuid) TO wallet_app;

-- +goose Down
-- Going back would let the key of a closed intent pay. Start the previous image instead.
-- +goose StatementBegin
DO $$ BEGIN RAISE EXCEPTION '014 is forward only'; END $$;
-- +goose StatementEnd
