-- nexxo-fp: 166dd395
-- +goose Up
-- An assistant looks for the person that the user means. Adds one function and
-- changes no table, so nothing waits for it.
SET LOCAL ROLE wallet_owner;

-- Part of a name finds only people this user has paid, which the history shows
-- anyway. Anybody else needs the whole name. Whoever only sent money to the user
-- is never suggested, or one VND would buy a place in the list. The whole name
-- comes first. One more row than a tool shows tells it that there are others.
-- +goose StatementBegin
CREATE FUNCTION app.agent_recipients(p_digest bytea, p_query text) RETURNS TABLE (handle text, paid_before boolean)
LANGUAGE plpgsql STABLE SECURITY DEFINER
SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    payer CONSTANT uuid := app.token_owner(p_digest);
BEGIN
    IF (p_query COLLATE "C" ~ '^[a-z0-9_]{1,20}$') IS NOT TRUE THEN
        RAISE EXCEPTION 'invalid query' USING ERRCODE = '22023';
    END IF;
    RETURN QUERY
    -- Jumps from one person to the next in decisions_between. A plain DISTINCT
    -- would read every payment this user has ever made.
    WITH RECURSIVE paid(id) AS (
        (SELECT d.credit FROM app.decisions AS d
        WHERE d.debit = payer AND d.outcome = 'posted' ORDER BY d.credit LIMIT 1)
        UNION ALL
        SELECT (SELECT d.credit FROM app.decisions AS d
            WHERE d.debit = payer AND d.outcome = 'posted' AND d.credit > p.id ORDER BY d.credit LIMIT 1)
        FROM paid AS p WHERE p.id IS NOT NULL
    ), found AS (
        -- Not LIKE: an underscore is a letter of a handle.
        SELECT u.handle AS name, true AS known FROM paid AS p JOIN app.users AS u ON u.id = p.id
        WHERE strpos(u.handle, p_query) > 0
        UNION ALL
        SELECT u.handle, false FROM app.users AS u
        WHERE u.handle = p_query AND u.id <> payer AND NOT EXISTS (
            SELECT FROM app.decisions AS d WHERE d.debit = payer AND d.credit = u.id AND d.outcome = 'posted'
        )
    )
    SELECT f.name, f.known FROM found AS f ORDER BY f.name = p_query DESC, f.name COLLATE "C" LIMIT 11;
END;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION app.agent_recipients(bytea, text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION app.agent_recipients(bytea, text) TO wallet_agent;

-- +goose Down
-- Going back would leave assistants without an answer. Start the previous image instead.
-- +goose StatementBegin
DO $$ BEGIN RAISE EXCEPTION '015 is forward only'; END $$;
-- +goose StatementEnd
