-- nexxo-fp: e28a4d0e
-- +goose Up
-- A detected ledger fault stops signup and transfers for every process until
-- the owner reopens them. No table is locked or rewritten here.
SET LOCAL ROLE wallet_owner;

CREATE TABLE app.write_stops (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    reason text NOT NULL CHECK (reason IN ('integrity', 'reconciliation')),
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    -- Moves with every report that reaches the table, so reopening cannot
    -- overlook one.
    seen_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    cleared_at timestamptz
);
-- At most one open stop.
CREATE UNIQUE INDEX write_stops_open ON app.write_stops (cleared_at) NULLS NOT DISTINCT WHERE cleared_at IS NULL;
REVOKE ALL ON app.write_stops FROM PUBLIC, wallet_app;
GRANT SELECT ON app.write_stops TO wallet_app;

-- The runtime can stop writes and has no way to reopen them. Call it outside
-- the transaction that found the fault: its rollback would undo the stop.
-- +goose StatementBegin
CREATE FUNCTION app.stop_writes(p_reason text) RETURNS void
LANGUAGE sql VOLATILE SECURITY DEFINER
SET search_path = pg_catalog, pg_temp
AS $$
    INSERT INTO app.write_stops AS s (reason) VALUES (p_reason)
    ON CONFLICT (cleared_at) WHERE cleared_at IS NULL DO UPDATE SET seen_at = clock_timestamp();
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION app.stop_writes(text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION app.stop_writes(text) TO wallet_app;

-- Same function as in 002, except that it respects an open stop. Like app.send
-- it needs READ COMMITTED, because an older snapshot would hide the stop.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION app.provision_wallet() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER
SET search_path = pg_catalog, pg_temp
AS $$
BEGIN
    IF current_setting('transaction_isolation') <> 'read committed' THEN
        RAISE EXCEPTION 'signup requires READ COMMITTED' USING ERRCODE = '25000';
    END IF;
    IF EXISTS (SELECT FROM app.write_stops WHERE cleared_at IS NULL) THEN
        RAISE EXCEPTION 'writes are stopped' USING ERRCODE = 'WS001';
    END IF;
    INSERT INTO app.accounts (id, owner_id) VALUES (NEW.id, NEW.id);
    INSERT INTO app.decisions (kind, debit, credit, amount, outcome)
    VALUES ('seed', '00000000-0000-0000-0000-000000000000', NEW.id, 1000000, 'posted');
    RETURN NEW;
END;
$$;
-- +goose StatementEnd

-- Same function as in 004, except that it respects an open stop.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION app.send(p_actor uuid, p_key uuid, p_target text, p_amount bigint)
RETURNS TABLE (outcome text, decision_id uuid)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER
SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    cash_id CONSTANT uuid := '00000000-0000-0000-0000-000000000000';
    recipient uuid;
    wallets uuid[] := ARRAY[p_actor];
    locked_count integer;
    previous record;
    balance_vnd bigint;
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
    END IF;

    PERFORM a.id FROM app.accounts AS a
    WHERE a.id = ANY(wallets) AND a.owner_id = a.id
    ORDER BY a.id FOR UPDATE;
    GET DIAGNOSTICS locked_count = ROW_COUNT;
    -- After the lock wait, so a send that queued before the stop still sees it.
    IF EXISTS (SELECT FROM app.write_stops WHERE cleared_at IS NULL) THEN
        RAISE EXCEPTION 'writes are stopped' USING ERRCODE = 'WS001';
    END IF;
    IF locked_count <> cardinality(wallets) THEN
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
        result := CASE WHEN balance_vnd >= p_amount THEN 'posted' ELSE 'insufficient_funds' END;
    END IF;

    RETURN QUERY
        INSERT INTO app.decisions AS d (kind, debit, credit, k, target, amount, outcome)
        VALUES ('send', p_actor, recipient, p_key, p_target, p_amount, result)
        RETURNING d.outcome, d.id;
END;
$$;
-- +goose StatementEnd

-- +goose Down
-- Start the previous image instead: it runs on this schema, stops included.
-- +goose StatementBegin
DO $$ BEGIN RAISE EXCEPTION '006 is forward only'; END $$;
-- +goose StatementEnd
