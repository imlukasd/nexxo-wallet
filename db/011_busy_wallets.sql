-- nexxo-fp: 49b0ab4d
-- +goose Up
-- Everyone who pays one wallet waits for its row. The owner can mark such a
-- wallet as busy: payments to it then go to one of several parts, its shards.
-- The balance of a wallet is its row plus all its shards, marked or not. The
-- new foreign key waits for open transfers and holds up new ones until commit.
SET LOCAL ROLE wallet_owner;

CREATE TABLE app.busy_wallets (
    wallet uuid PRIMARY KEY REFERENCES app.accounts (id),
    -- New credits use this many shards. 0 sends them to the wallet row again.
    shards smallint NOT NULL CHECK (shards BETWEEN 0 AND 64),
    CONSTRAINT busy_wallets_not_cash CHECK (wallet <> '00000000-0000-0000-0000-000000000000')
);
CREATE TABLE app.balance_shards (
    wallet uuid NOT NULL REFERENCES app.busy_wallets (wallet),
    shard smallint NOT NULL,
    balance bigint NOT NULL CHECK (balance >= 0),
    PRIMARY KEY (wallet, shard)
);
REVOKE ALL ON app.busy_wallets, app.balance_shards FROM PUBLIC, wallet_app;

-- Only for the owner, by hand. The row lock waits for a payment that is
-- emptying the shards, so none can appear and take a credit meanwhile. A shard
-- is never deleted, because it may hold money.
-- +goose StatementBegin
CREATE FUNCTION app.mark_busy(p_wallet uuid, p_shards integer) RETURNS void
LANGUAGE plpgsql VOLATILE
SET search_path = pg_catalog, pg_temp
AS $$
BEGIN
    IF p_shards IS NULL OR p_shards NOT BETWEEN 0 AND 64 THEN
        RAISE EXCEPTION 'expected 0 to 64 shards' USING ERRCODE = '22023';
    END IF;
    PERFORM FROM app.accounts AS a WHERE a.id = p_wallet AND a.owner_id IS NOT NULL FOR NO KEY UPDATE;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'no such wallet' USING ERRCODE = '22023';
    END IF;
    INSERT INTO app.busy_wallets AS b (wallet, shards) VALUES (p_wallet, p_shards)
    ON CONFLICT (wallet) DO UPDATE SET shards = EXCLUDED.shards;
    INSERT INTO app.balance_shards (wallet, shard, balance)
    SELECT p_wallet, n, 0 FROM generate_series(0, p_shards - 1) AS n
    ON CONFLICT (wallet, shard) DO NOTHING;
END;
$$;
-- +goose StatementEnd

-- The shard that a decision credits, or NULL for the wallet row. The last byte
-- of the random ID decides, so app.send and the trigger find the same one.
-- +goose StatementBegin
CREATE FUNCTION app.credit_shard(p_wallet uuid, p_decision uuid) RETURNS integer
LANGUAGE sql STABLE
SET search_path = pg_catalog, pg_temp
AS $$
    SELECT get_byte(uuid_send(p_decision), 15) % b.shards
    FROM app.busy_wallets AS b WHERE b.wallet = p_wallet AND b.shards > 0;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION app.mark_busy(uuid, integer), app.credit_shard(uuid, uuid) FROM PUBLIC, wallet_app;

-- The cast keeps the type of the column: the previous image reads this view.
CREATE OR REPLACE VIEW app.wallets AS
SELECT a.id, (a.balance + COALESCE((SELECT sum(s.balance) FROM app.balance_shards AS s WHERE s.wallet = a.id), 0))::bigint AS balance
FROM app.accounts AS a WHERE a.owner_id IS NOT NULL;

-- Same trigger function as in 004, except that a busy wallet is credited in a
-- shard. app.send holds every row it changes. Only a wallet that is marked or
-- unmarked during the transfer can lead it to a row that is not locked yet.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION app.apply_posting() RETURNS trigger
LANGUAGE plpgsql
SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    credit_shard integer := app.credit_shard(NEW.credit, NEW.id);
    changed integer;
    changed_shards integer := 0;
BEGIN
    UPDATE app.accounts AS a
    SET balance = a.balance + CASE WHEN a.id = NEW.credit THEN NEW.amount ELSE -NEW.amount END
    WHERE a.id IN (NEW.debit, CASE WHEN credit_shard IS NULL THEN NEW.credit END) AND a.owner_id IS NOT NULL;
    GET DIAGNOSTICS changed = ROW_COUNT;
    IF credit_shard IS NOT NULL THEN
        UPDATE app.balance_shards AS s SET balance = s.balance + NEW.amount
        WHERE s.wallet = NEW.credit AND s.shard = credit_shard;
        GET DIAGNOSTICS changed_shards = ROW_COUNT;
    END IF;
    IF changed + changed_shards <> (CASE NEW.kind WHEN 'seed' THEN 1 ELSE 2 END) THEN
        RAISE EXCEPTION 'posting without its wallets' USING ERRCODE = 'XX001';
    END IF;
    RETURN NULL;
END;
$$;
-- +goose StatementEnd

-- Same function as in 010, except for busy wallets and the lock mode. Money out
-- can overdraw, so payments from one wallet still wait for each other. Money in
-- cannot, so payments to a busy wallet wait only for their shard.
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
-- Money may be in shards. Start the previous image instead: it reads balances
-- through app.wallets. Never run its ledger check or restore: they miss shards.
-- +goose StatementBegin
DO $$ BEGIN RAISE EXCEPTION '011 is forward only'; END $$;
-- +goose StatementEnd
