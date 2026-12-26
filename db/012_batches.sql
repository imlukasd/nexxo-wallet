-- nexxo-fp: 27b9487d
-- +goose Up
-- One key and one PIN pay up to 20 recipients: every line is posted as its own
-- decision, or none is.
SET LOCAL ROLE wallet_owner;
-- The new foreign keys lock accounts, then decisions. Every writer of decisions
-- locks accounts first, so this stronger lock waits for open transfers, holds
-- up new ones until commit and cannot deadlock with them. Reads continue.
LOCK TABLE app.accounts IN EXCLUSIVE MODE;

CREATE TABLE app.batches (
    id uuid PRIMARY KEY,
    debit uuid NOT NULL REFERENCES app.accounts (id),
    k uuid NOT NULL,
    total bigint NOT NULL CHECK (total BETWEEN 1 AND 1000000),
    line_count smallint NOT NULL CHECK (line_count BETWEEN 1 AND 20),
    outcome text NOT NULL CHECK (outcome IN ('posted', 'insufficient_funds', 'line_refused')),
    recorded_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    CONSTRAINT batches_not_cash CHECK (debit <> '00000000-0000-0000-0000-000000000000'),
    CONSTRAINT batches_key UNIQUE (debit, k)
);
-- A line keeps what the payer asked for, also when nobody was paid. problem
-- names a line that can never be paid. decision_id is set only once it was.
CREATE TABLE app.batch_lines (
    batch_id uuid NOT NULL REFERENCES app.batches (id),
    line smallint NOT NULL CHECK (line BETWEEN 1 AND 20),
    target text COLLATE "C" NOT NULL CHECK (target ~ '^[a-z0-9_]{3,20}$'),
    amount bigint NOT NULL CHECK (amount BETWEEN 1 AND 1000000),
    problem text CHECK (problem IN ('recipient_not_found', 'self_transfer')),
    decision_id uuid UNIQUE REFERENCES app.decisions (id),
    PRIMARY KEY (batch_id, line),
    UNIQUE (batch_id, target),
    CONSTRAINT batch_lines_paid_or_refused CHECK (problem IS NULL OR decision_id IS NULL)
);
CREATE VIEW app.batch_receipts AS
SELECT b.debit, b.k, b.id, b.total, b.outcome, l.line, l.target, l.amount, l.problem, l.decision_id
FROM app.batches AS b JOIN app.batch_lines AS l ON l.batch_id = b.id;

REVOKE ALL ON app.batches, app.batch_lines, app.batch_receipts FROM PUBLIC, wallet_app;
GRANT SELECT ON app.batch_receipts TO wallet_app;

-- The steps, their order and their reasons are those of app.decide_send. What
-- differs: the locks cover all lines at once, the balance is compared with the
-- total, and a refusal stores no decision. Do not loop over app.send instead:
-- it returns a refusal without undoing earlier lines, and its locks have an
-- order only within one payment.
-- +goose StatementBegin
CREATE FUNCTION app.send_batch(p_actor uuid, p_key uuid, p_targets text[], p_amounts bigint[], p_pin_version integer)
RETURNS TABLE (outcome text, batch_id uuid)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER
SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    cash_id CONSTANT uuid := '00000000-0000-0000-0000-000000000000';
    new_id CONSTANT uuid := gen_random_uuid();
    lines CONSTANT integer := cardinality(p_targets);
    total_vnd bigint;
    -- One element per line, in the order of the request.
    recipients uuid[];
    decisions uuid[];
    credit_shards integer[];
    wallets uuid[];
    locked uuid[];
    locked_count integer;
    previous record;
    pin_version integer;
    balance_vnd bigint;
    sharded_vnd bigint := 0;
    result text;
BEGIN
    IF current_setting('transaction_isolation') <> 'read committed' THEN
        RAISE EXCEPTION 'send requires READ COMMITTED' USING ERRCODE = '25000';
    END IF;
    IF p_actor IS NULL OR p_actor = cash_id
        OR p_key IS NULL OR uuid_extract_version(p_key) IS DISTINCT FROM 4
        OR array_ndims(p_targets) IS DISTINCT FROM 1 OR array_ndims(p_amounts) IS DISTINCT FROM 1
        OR array_lower(p_targets, 1) <> 1 OR array_lower(p_amounts, 1) <> 1
        OR lines <> cardinality(p_amounts) OR lines > 20 THEN
        RAISE EXCEPTION 'invalid batch arguments' USING ERRCODE = '22023';
    END IF;
    IF EXISTS (
        SELECT FROM unnest(p_targets, p_amounts) AS l(target, amount)
        WHERE l.target IS NULL OR l.target COLLATE "C" !~ '^[a-z0-9_]{3,20}$'
            OR l.amount IS NULL OR l.amount NOT BETWEEN 1 AND 1000000
    ) OR (SELECT count(DISTINCT t.target COLLATE "C") FROM unnest(p_targets) AS t(target)) <> lines THEN
        RAISE EXCEPTION 'invalid batch arguments' USING ERRCODE = '22023';
    END IF;
    SELECT sum(a.amount) INTO total_vnd FROM unnest(p_amounts) AS a(amount);
    IF total_vnd > 1000000 THEN
        RAISE EXCEPTION 'invalid batch arguments' USING ERRCODE = '22023';
    END IF;

    -- The decision ID picks the shard, so it exists before the locks.
    WITH resolved AS MATERIALIZED (
        SELECT l.line, u.id AS recipient, gen_random_uuid() AS decision
        FROM unnest(p_targets) WITH ORDINALITY AS l(target, line)
        LEFT JOIN app.users AS u ON u.handle = l.target COLLATE "C"
    ), placed AS (
        SELECT r.*, CASE WHEN r.recipient <> p_actor THEN app.credit_shard(r.recipient, r.decision) END AS shard
        FROM resolved AS r
    )
    SELECT array_agg(p.recipient ORDER BY p.line), array_agg(p.decision ORDER BY p.line), array_agg(p.shard ORDER BY p.line),
        p_actor || COALESCE(array_agg(p.recipient) FILTER (WHERE p.recipient <> p_actor), '{}'),
        p_actor || COALESCE(array_agg(p.recipient) FILTER (WHERE p.recipient <> p_actor AND p.shard IS NULL), '{}')
    INTO recipients, decisions, credit_shards, wallets, locked
    FROM placed AS p;

    PERFORM a.id FROM app.accounts AS a
    WHERE a.id = ANY(locked) AND a.owner_id = a.id
    ORDER BY a.id FOR NO KEY UPDATE;
    GET DIAGNOSTICS locked_count = ROW_COUNT;
    IF EXISTS (SELECT FROM app.write_stops WHERE cleared_at IS NULL) THEN
        RAISE EXCEPTION 'writes are stopped' USING ERRCODE = 'WS001';
    END IF;
    IF locked_count <> cardinality(locked) THEN
        RAISE EXCEPTION 'missing or inconsistent wallet' USING ERRCODE = 'XX001';
    END IF;

    SELECT b.id, b.outcome, b.line_count INTO previous FROM app.batches AS b WHERE b.debit = p_actor AND b.k = p_key;
    IF FOUND THEN
        IF previous.line_count = lines AND lines = (
            SELECT count(*) FROM app.batch_lines AS s
            JOIN unnest(p_targets, p_amounts) WITH ORDINALITY AS l(target, amount, line)
                ON l.line = s.line AND l.target COLLATE "C" = s.target AND l.amount = s.amount
            WHERE s.batch_id = previous.id
        ) THEN
            RETURN QUERY SELECT previous.outcome, previous.id;
        ELSE
            RETURN QUERY SELECT 'key_reused'::text, NULL::uuid;
        END IF;
        RETURN;
    END IF;
    -- No constraint spans both tables. app.decide_send has the opposite check.
    IF EXISTS (SELECT FROM app.decisions AS d WHERE d.kind = 'send' AND d.debit = p_actor AND d.k = p_key) THEN
        RETURN QUERY SELECT 'key_reused'::text, NULL::uuid;
        RETURN;
    END IF;

    SELECT p.version INTO pin_version FROM app.transfer_pins AS p WHERE p.user_id = p_actor;
    IF pin_version IS NULL OR p_pin_version IS DISTINCT FROM pin_version THEN
        RAISE EXCEPTION 'transfer is not approved with the current PIN' USING ERRCODE = 'PN001';
    END IF;

    IF EXISTS (
        SELECT FROM unnest(wallets) AS w(id)
        LEFT JOIN app.decisions AS d ON d.kind = 'seed' AND d.credit = w.id
        GROUP BY w.id
        HAVING count(d.id) <> 1 OR NOT bool_and(d.outcome = 'posted'
            AND d.debit = cash_id AND d.amount = 1000000 AND d.k IS NULL AND d.target IS NULL)
    ) THEN
        RAISE EXCEPTION 'invalid wallet opening entry' USING ERRCODE = 'XX001';
    END IF;

    IF array_position(recipients, NULL) IS NOT NULL OR p_actor = ANY(recipients) THEN
        result := 'line_refused';
    ELSE
        SELECT a.balance INTO balance_vnd FROM app.accounts AS a WHERE a.id = p_actor;
        IF balance_vnd < total_vnd THEN
            SELECT COALESCE(sum(s.balance), 0) INTO sharded_vnd
            FROM app.balance_shards AS s WHERE s.wallet = p_actor;
        END IF;
        result := CASE WHEN balance_vnd + sharded_vnd >= total_vnd THEN 'posted' ELSE 'insufficient_funds' END;
    END IF;

    IF result = 'posted' AND (cardinality(array_remove(credit_shards, NULL)) > 0 OR balance_vnd < total_vnd) THEN
        -- One statement for the whole batch. Shards locked line by line would
        -- deadlock with a batch that names the same busy wallets in another order.
        PERFORM FROM app.balance_shards AS s
        WHERE s.wallet = ANY(wallets) -- finds them by key, however many wallets are busy
            AND ((s.wallet, s.shard) IN (SELECT c.wallet, c.shard FROM unnest(recipients, credit_shards) AS c(wallet, shard))
                OR (s.wallet = p_actor AND balance_vnd < total_vnd))
        ORDER BY s.wallet, s.shard FOR NO KEY UPDATE;
        IF EXISTS (SELECT FROM app.write_stops WHERE cleared_at IS NULL) THEN
            RAISE EXCEPTION 'writes are stopped' USING ERRCODE = 'WS001';
        END IF;
        IF (SELECT p.version FROM app.transfer_pins AS p WHERE p.user_id = p_actor) IS DISTINCT FROM pin_version THEN
            RAISE EXCEPTION 'transfer is not approved with the current PIN' USING ERRCODE = 'PN001';
        END IF;
        IF balance_vnd < total_vnd THEN
            WITH emptied AS (
                UPDATE app.balance_shards AS s SET balance = 0
                WHERE s.wallet = p_actor AND s.balance > 0
                RETURNING old.balance AS amount
            )
            UPDATE app.accounts AS a SET balance = a.balance + (SELECT sum(e.amount) FROM emptied AS e)
            WHERE a.id = p_actor;
        END IF;
    END IF;

    INSERT INTO app.batches (id, debit, k, total, line_count, outcome)
    VALUES (new_id, p_actor, p_key, total_vnd, lines, result);
    IF result = 'posted' THEN
        -- The key of a line is random and never leaves the database. Only the
        -- key of the batch can find or repeat it.
        INSERT INTO app.decisions (id, kind, debit, credit, k, target, amount, outcome)
        SELECT l.decision, 'send', p_actor, l.recipient, gen_random_uuid(), l.target, l.amount, 'posted'
        FROM unnest(decisions, recipients, p_targets, p_amounts) WITH ORDINALITY AS l(decision, recipient, target, amount, line)
        ORDER BY l.line;
    END IF;
    INSERT INTO app.batch_lines (batch_id, line, target, amount, problem, decision_id)
    SELECT new_id, l.line, l.target, l.amount,
        CASE WHEN l.recipient IS NULL THEN 'recipient_not_found' WHEN l.recipient = p_actor THEN 'self_transfer' END,
        CASE WHEN result = 'posted' THEN l.decision END
    FROM unnest(decisions, recipients, p_targets, p_amounts) WITH ORDINALITY AS l(decision, recipient, target, amount, line);
    RETURN QUERY SELECT result, new_id;
END;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION app.send_batch(uuid, uuid, text[], bigint[], integer) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION app.send_batch(uuid, uuid, text[], bigint[], integer) TO wallet_app;

-- Same function as in 011, except that a key of a batch is refused.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION app.decide_send(p_actor uuid, p_key uuid, p_target text, p_amount bigint,
    p_pin_version integer, p_strict boolean)
RETURNS TABLE (outcome text, decision_id uuid)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER
SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    cash_id CONSTANT uuid := '00000000-0000-0000-0000-000000000000';
    new_id CONSTANT uuid := gen_random_uuid();
    recipient uuid;
    credit_shard integer;
    wallets uuid[] := ARRAY[p_actor];
    locked uuid[] := ARRAY[p_actor];
    locked_count integer;
    previous record;
    pin_version integer;
    balance_vnd bigint;
    sharded_vnd bigint := 0;
    result text;
BEGIN
    IF current_setting('transaction_isolation') <> 'read committed' THEN
        RAISE EXCEPTION 'send requires READ COMMITTED' USING ERRCODE = '25000';
    END IF;
    IF p_actor IS NULL OR p_actor = cash_id
        OR p_key IS NULL OR uuid_extract_version(p_key) IS DISTINCT FROM 4
        OR p_target IS NULL OR p_target COLLATE "C" !~ '^[a-z0-9_]{3,20}$'
        OR p_amount IS NULL OR p_amount NOT BETWEEN 1 AND 1000000 THEN
        RAISE EXCEPTION 'invalid transfer arguments' USING ERRCODE = '22023';
    END IF;

    -- Handles are immutable. Preserve an absence observed during concurrent signup.
    SELECT u.id INTO recipient FROM app.users AS u WHERE u.handle = p_target COLLATE "C";
    IF recipient IS NOT NULL AND recipient <> p_actor THEN
        wallets := array_append(wallets, recipient);
        credit_shard := app.credit_shard(recipient, new_id);
        -- A foreign key proves that the wallet of a busy recipient exists.
        IF credit_shard IS NULL THEN
            locked := wallets;
        END IF;
    END IF;

    -- Not FOR UPDATE: the insert below refers to the recipient's row, and that
    -- check would wait for a busy recipient who is paying this actor.
    PERFORM a.id FROM app.accounts AS a
    WHERE a.id = ANY(locked) AND a.owner_id = a.id
    ORDER BY a.id FOR NO KEY UPDATE;
    GET DIAGNOSTICS locked_count = ROW_COUNT;
    -- After the lock wait, so a send that queued before the stop still sees it.
    IF EXISTS (SELECT FROM app.write_stops WHERE cleared_at IS NULL) THEN
        RAISE EXCEPTION 'writes are stopped' USING ERRCODE = 'WS001';
    END IF;
    IF locked_count <> cardinality(locked) THEN
        RAISE EXCEPTION 'missing or inconsistent wallet' USING ERRCODE = 'XX001';
    END IF;

    -- Separate statement after the lock wait, including for self and unknown targets.
    SELECT d.id, d.target, d.amount, d.outcome INTO previous
    FROM app.decisions AS d
    WHERE d.kind = 'send' AND d.debit = p_actor AND d.k = p_key;
    IF FOUND THEN
        IF previous.target COLLATE "C" = p_target AND previous.amount = p_amount THEN
            RETURN QUERY SELECT previous.outcome, previous.id;
        ELSE
            RETURN QUERY SELECT 'key_reused'::text, NULL::uuid;
        END IF;
        RETURN;
    END IF;
    -- No constraint spans both tables. app.send_batch has the opposite check.
    IF EXISTS (SELECT FROM app.batches AS b WHERE b.debit = p_actor AND b.k = p_key) THEN
        RETURN QUERY SELECT 'key_reused'::text, NULL::uuid;
        RETURN;
    END IF;

    -- After the key lookup, so a decided transfer needs no PIN. After the lock
    -- wait, so a PIN that was replaced meanwhile approves nothing.
    SELECT p.version INTO pin_version FROM app.transfer_pins AS p WHERE p.user_id = p_actor;
    IF (p_strict AND (pin_version IS NULL OR p_pin_version IS DISTINCT FROM pin_version))
        OR (NOT p_strict AND pin_version IS NOT NULL) THEN
        RAISE EXCEPTION 'transfer is not approved with the current PIN' USING ERRCODE = 'PN001';
    END IF;

    -- A missing seed is corruption even for a wallet that has incoming funds.
    IF EXISTS (
        SELECT FROM unnest(wallets) AS w(id)
        LEFT JOIN app.decisions AS d ON d.kind = 'seed' AND d.credit = w.id
        GROUP BY w.id
        HAVING count(d.id) <> 1 OR NOT bool_and(d.outcome = 'posted'
            AND d.debit = cash_id AND d.amount = 1000000 AND d.k IS NULL AND d.target IS NULL)
    ) THEN
        RAISE EXCEPTION 'invalid wallet opening entry' USING ERRCODE = 'XX001';
    END IF;

    IF recipient IS NULL THEN
        result := 'recipient_not_found';
    ELSIF recipient = p_actor THEN
        result := 'self_transfer';
        recipient := NULL;
    ELSE
        -- Read after the lock wait, in its own statement, so the previous
        -- writer's posting is included.
        SELECT a.balance INTO balance_vnd FROM app.accounts AS a WHERE a.id = p_actor;
        IF balance_vnd < p_amount THEN
            -- Committed credits only. Nobody else can empty these shards while
            -- the row is locked, so the total can only grow until they are.
            SELECT COALESCE(sum(s.balance), 0) INTO sharded_vnd
            FROM app.balance_shards AS s WHERE s.wallet = p_actor;
        END IF;
        result := CASE WHEN balance_vnd + sharded_vnd >= p_amount THEN 'posted' ELSE 'insufficient_funds' END;
    END IF;

    IF result = 'posted' AND (credit_shard IS NOT NULL OR balance_vnd < p_amount) THEN
        -- One statement in one order. Two busy wallets that pay each other would
        -- deadlock if each locked its own shards first. Before the insert, so
        -- seq is not taken while this waits.
        PERFORM FROM app.balance_shards AS s
        WHERE (s.wallet = recipient AND s.shard = credit_shard)
            OR (s.wallet = p_actor AND balance_vnd < p_amount)
        ORDER BY s.wallet, s.shard FOR NO KEY UPDATE;
        -- Payers of a busy wallet queue here, not at its row. Look again, so a
        -- stop or a new PIN that committed during this wait still counts.
        IF EXISTS (SELECT FROM app.write_stops WHERE cleared_at IS NULL) THEN
            RAISE EXCEPTION 'writes are stopped' USING ERRCODE = 'WS001';
        END IF;
        IF (SELECT p.version FROM app.transfer_pins AS p WHERE p.user_id = p_actor) IS DISTINCT FROM pin_version THEN
            RAISE EXCEPTION 'transfer is not approved with the current PIN' USING ERRCODE = 'PN001';
        END IF;
        IF balance_vnd < p_amount THEN
            -- One statement, so what is added is exactly what was removed. It
            -- changes no total and needs no ledger entry.
            WITH emptied AS (
                UPDATE app.balance_shards AS s SET balance = 0
                WHERE s.wallet = p_actor AND s.balance > 0
                RETURNING old.balance AS amount
            )
            UPDATE app.accounts AS a SET balance = a.balance + (SELECT sum(e.amount) FROM emptied AS e)
            WHERE a.id = p_actor;
        END IF;
    END IF;

    RETURN QUERY
        INSERT INTO app.decisions AS d (id, kind, debit, credit, k, target, amount, outcome)
        VALUES (new_id, 'send', p_actor, recipient, p_key, p_target, p_amount, result)
        RETURNING d.outcome, d.id;
END;
$$;
-- +goose StatementEnd

-- +goose Down
-- The previous image keeps working on this schema and shows the lines of a
-- batch as ordinary payments. Start it instead.
-- +goose StatementBegin
DO $$ BEGIN RAISE EXCEPTION '012 is forward only'; END $$;
-- +goose StatementEnd
