-- nexxo-fp: 7b4cf90a
-- +goose Up
-- Keep each wallet's balance beside the journal, so a transfer or a wallet read
-- no longer adds up the whole history. The journal stays the authority: the
-- balance is derived from it and can be recomputed at any time.
SET LOCAL ROLE wallet_owner;

-- This takes an exclusive lock on accounts until commit. It waits for running
-- transfers and holds back new ones, so the totals below miss nothing.
ALTER TABLE app.accounts ADD COLUMN balance bigint DEFAULT 0;

-- Demo cash has no stored balance. Every signup debits it, and updating one
-- shared row would make all signups wait for each other.
UPDATE app.accounts SET balance = NULL WHERE owner_id IS NULL;
UPDATE app.accounts AS a SET balance = p.total
FROM (
    SELECT account_id, sum(CASE side WHEN 'credit' THEN amount ELSE -amount END) AS total
    FROM app.postings GROUP BY account_id
) AS p
WHERE p.account_id = a.id AND a.owner_id IS NOT NULL;

ALTER TABLE app.accounts ADD CONSTRAINT accounts_balance CHECK (
    ((owner_id IS NULL AND balance IS NULL) OR (owner_id IS NOT NULL AND balance >= 0)) IS TRUE
);

-- Every posted entry moves the balances in the same statement, whoever inserts
-- it. app.send already holds both wallet locks, in UUID order.
-- +goose StatementBegin
CREATE FUNCTION app.apply_posting() RETURNS trigger
LANGUAGE plpgsql
SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    changed integer;
BEGIN
    UPDATE app.accounts AS a
    SET balance = a.balance + CASE WHEN a.id = NEW.credit THEN NEW.amount ELSE -NEW.amount END
    WHERE a.id IN (NEW.debit, NEW.credit) AND a.owner_id IS NOT NULL;
    GET DIAGNOSTICS changed = ROW_COUNT;
    IF changed <> (CASE NEW.kind WHEN 'seed' THEN 1 ELSE 2 END) THEN
        RAISE EXCEPTION 'posting without its wallets' USING ERRCODE = 'XX001';
    END IF;
    RETURN NULL;
END;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION app.apply_posting() FROM PUBLIC, wallet_app;

CREATE TRIGGER apply_posting
AFTER INSERT ON app.decisions
FOR EACH ROW WHEN (NEW.outcome = 'posted') EXECUTE FUNCTION app.apply_posting();

CREATE VIEW app.wallets AS
SELECT id, balance FROM app.accounts WHERE owner_id IS NOT NULL;
REVOKE ALL ON app.wallets FROM PUBLIC, wallet_app;
GRANT SELECT ON app.wallets TO wallet_app;

-- Same function as in 002, except that it reads the stored balance.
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
-- Start the previous image instead: it runs on this schema unchanged.
-- +goose StatementBegin
DO $$ BEGIN RAISE EXCEPTION '004 is forward only'; END $$;
-- +goose StatementEnd
