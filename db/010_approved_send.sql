-- nexxo-fp: 638e0cee
-- +goose Up
-- A new transfer needs the version of the PIN that approved it. The function
-- trusts the application to have compared the PIN itself.
SET LOCAL ROLE wallet_owner;

-- The body of app.send from 006 plus the PIN check. Not granted to anyone.
-- +goose StatementBegin
CREATE FUNCTION app.decide_send(p_actor uuid, p_key uuid, p_target text, p_amount bigint,
    p_pin_version integer, p_strict boolean)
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
    pin_version integer;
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
        result := CASE WHEN balance_vnd >= p_amount THEN 'posted' ELSE 'insufficient_funds' END;
    END IF;

    RETURN QUERY
        INSERT INTO app.decisions AS d (kind, debit, credit, k, target, amount, outcome)
        VALUES ('send', p_actor, recipient, p_key, p_target, p_amount, result)
        RETURNING d.outcome, d.id;
END;
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION app.send(p_actor uuid, p_key uuid, p_target text, p_amount bigint, p_pin_version integer)
RETURNS TABLE (outcome text, decision_id uuid)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER
SET search_path = pg_catalog, pg_temp
AS $$
BEGIN
    RETURN QUERY SELECT * FROM app.decide_send(p_actor, p_key, p_target, p_amount, p_pin_version, true);
END;
$$;
-- +goose StatementEnd

-- The previous image still calls this one. Users without a PIN keep sending
-- there. Users with a PIN can only repeat a decided transfer.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION app.send(p_actor uuid, p_key uuid, p_target text, p_amount bigint)
RETURNS TABLE (outcome text, decision_id uuid)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER
SET search_path = pg_catalog, pg_temp
AS $$
BEGIN
    RETURN QUERY SELECT * FROM app.decide_send(p_actor, p_key, p_target, p_amount, NULL, false);
END;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION app.decide_send(uuid, uuid, text, bigint, integer, boolean),
    app.send(uuid, uuid, text, bigint, integer) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION app.send(uuid, uuid, text, bigint, integer) TO wallet_app;

-- +goose Down
-- Going back would send without a PIN. Start the previous image instead.
-- +goose StatementBegin
DO $$ BEGIN RAISE EXCEPTION '010 is forward only'; END $$;
-- +goose StatementEnd
