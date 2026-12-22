-- nexxo-fp: 75079ee9
-- +goose Up
-- History shows posted entries only. Keep denied transfers out of its indexes,
-- so nobody can slow down a wallet by sending it transfers that are refused.
SET LOCAL ROLE wallet_owner;
CREATE INDEX decisions_posted_debit ON app.decisions (debit, seq DESC) WHERE outcome = 'posted';
CREATE INDEX decisions_posted_credit ON app.decisions (credit, seq DESC) WHERE outcome = 'posted';
DROP INDEX app.decisions_debit_history;
DROP INDEX app.decisions_credit_history;

-- +goose Down
-- +goose StatementBegin
DO $$ BEGIN RAISE EXCEPTION '005 is forward only'; END $$;
-- +goose StatementEnd
