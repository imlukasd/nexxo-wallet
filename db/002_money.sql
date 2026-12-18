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

-- +goose Down
-- Only for empty, disposable databases. Removing the ledger destroys all entries.
SET LOCAL ROLE wallet_owner;
DROP TRIGGER provision_wallet ON app.users;
DROP FUNCTION app.provision_wallet();
DROP VIEW app.postings;
DROP VIEW app.journal;
DROP VIEW app.receipts;
DROP TABLE app.decisions;
DROP TABLE app.accounts;
