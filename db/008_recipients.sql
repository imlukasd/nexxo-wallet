-- nexxo-fp: 08c83521
-- +goose Up
-- Answer "have I paid this wallet before?" without reading the whole history.
-- Building it blocks transfers and signups until 008 commits, like 005.
SET LOCAL ROLE wallet_owner;
CREATE INDEX decisions_posted_pair ON app.decisions (debit, credit) WHERE outcome = 'posted';

-- +goose Down
-- +goose StatementBegin
DO $$ BEGIN RAISE EXCEPTION '008 is forward only'; END $$;
-- +goose StatementEnd
