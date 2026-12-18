-- nexxo-fp: 84109f13
-- +goose Up
SET LOCAL ROLE wallet_owner;

-- The zero UUID is the single demo cash asset. Wallet IDs are their owners' IDs.
CREATE TABLE app.accounts (
    id uuid PRIMARY KEY,
    owner_id uuid UNIQUE REFERENCES app.users (id),
    CONSTRAINT accounts_identity CHECK (
        (id = '00000000-0000-0000-0000-000000000000' AND owner_id IS NULL)
        OR
        (id <> '00000000-0000-0000-0000-000000000000' AND owner_id IS NOT NULL AND id = owner_id)
    )
);

INSERT INTO app.accounts (id, owner_id)
VALUES ('00000000-0000-0000-0000-000000000000', NULL);

CREATE TABLE app.decisions (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    seq bigint GENERATED ALWAYS AS IDENTITY (SEQUENCE NAME app.decision_seq CACHE 1) UNIQUE,
    kind text NOT NULL,
    debit uuid NOT NULL REFERENCES app.accounts (id),
    credit uuid REFERENCES app.accounts (id),
    amount bigint NOT NULL,
    k uuid,
    target text COLLATE "C",
    outcome text NOT NULL,
    recorded_at timestamptz NOT NULL DEFAULT clock_timestamp(),

    -- CHECK alone admits UNKNOWN. Every decision must match a complete shape.
    CONSTRAINT decisions_shape CHECK ((
        (kind = 'seed'
            AND debit = '00000000-0000-0000-0000-000000000000'
            AND credit IS NOT NULL AND credit <> debit
            AND amount = 1000000 AND k IS NULL AND target IS NULL
            AND outcome = 'posted')
        OR
        (kind = 'send'
            AND debit <> '00000000-0000-0000-0000-000000000000'
            AND amount BETWEEN 1 AND 1000000
            AND k IS NOT NULL AND target IS NOT NULL AND target ~ '^[a-z0-9_]{3,20}$'
            AND (
                (credit IS NOT NULL AND credit <> debit
                    AND credit <> '00000000-0000-0000-0000-000000000000'
                    AND outcome IN ('posted', 'insufficient_funds'))
                OR
                (credit IS NULL AND outcome IN ('recipient_not_found', 'self_transfer'))
            ))
    ) IS TRUE)
);

CREATE UNIQUE INDEX decisions_one_seed ON app.decisions (credit) WHERE kind = 'seed';
CREATE UNIQUE INDEX decisions_send_key ON app.decisions (debit, k) WHERE kind = 'send';
CREATE INDEX decisions_debit_history ON app.decisions (debit, seq DESC);
CREATE INDEX decisions_credit_history ON app.decisions (credit, seq DESC);

CREATE VIEW app.journal AS
SELECT id, seq, kind, debit, credit, amount, recorded_at
FROM app.decisions
WHERE outcome = 'posted';

-- Both legs use the same positive VND amount. The side determines the sign.
CREATE VIEW app.postings (entry_id, account_id, side, amount) AS
SELECT id, debit, 'debit'::text, amount FROM app.journal
UNION ALL
SELECT id, credit, 'credit'::text, amount FROM app.journal;

CREATE VIEW app.receipts AS
SELECT debit, k, id, target, amount, outcome
FROM app.decisions
WHERE kind = 'send';

REVOKE ALL ON app.accounts, app.decisions, app.journal, app.postings, app.receipts FROM PUBLIC, wallet_app;
REVOKE ALL ON SEQUENCE app.decision_seq FROM PUBLIC, wallet_app;
GRANT SELECT ON app.journal, app.postings, app.receipts TO wallet_app;

-- Propagate either insert failure to the signup transaction.
-- +goose StatementBegin
CREATE FUNCTION app.provision_wallet() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER
SET search_path = pg_catalog, pg_temp
AS $$
BEGIN
    INSERT INTO app.accounts (id, owner_id) VALUES (NEW.id, NEW.id);
    INSERT INTO app.decisions (kind, debit, credit, amount, outcome)
    VALUES ('seed', '00000000-0000-0000-0000-000000000000', NEW.id, 1000000, 'posted');
    RETURN NEW;
END;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION app.provision_wallet() FROM PUBLIC, wallet_app;

CREATE TRIGGER provision_wallet
AFTER INSERT ON app.users
FOR EACH ROW EXECUTE FUNCTION app.provision_wallet();

-- The caller owns commit and timeouts. Only a fresh READ COMMITTED snapshot
-- after waiting for both wallets can see the previous writer's decision.
-- +goose StatementBegin
CREATE FUNCTION app.send(p_actor uuid, p_key uuid, p_target text, p_amount bigint)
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
    balance_vnd numeric;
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
        SELECT COALESCE(sum(p.amount) FILTER (WHERE p.side = 'credit'), 0)
             - COALESCE(sum(p.amount) FILTER (WHERE p.side = 'debit'), 0)
        INTO balance_vnd FROM app.postings AS p WHERE p.account_id = p_actor;
        IF balance_vnd < 0 THEN
            RAISE EXCEPTION 'negative wallet balance' USING ERRCODE = 'XX001';
        END IF;
        result := CASE WHEN balance_vnd >= p_amount THEN 'posted' ELSE 'insufficient_funds' END;
    END IF;

    RETURN QUERY
        INSERT INTO app.decisions AS d (kind, debit, credit, k, target, amount, outcome)
        VALUES ('send', p_actor, recipient, p_key, p_target, p_amount, result)
        RETURNING d.outcome, d.id;
END;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION app.send(uuid, uuid, text, bigint) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION app.send(uuid, uuid, text, bigint) TO wallet_app;


-- +goose Down
-- Only for empty, disposable databases. Removing the ledger destroys all entries.
SET LOCAL ROLE wallet_owner;
DROP FUNCTION app.send(uuid, uuid, text, bigint);
DROP TRIGGER provision_wallet ON app.users;
DROP FUNCTION app.provision_wallet();
DROP VIEW app.postings;
DROP VIEW app.journal;
DROP VIEW app.receipts;
DROP TABLE app.decisions;
DROP TABLE app.accounts;
