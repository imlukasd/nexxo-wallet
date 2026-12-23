-- nexxo-fp: 39bd6ee0
-- Compare every wallet with the entries behind it. Read by reconcile.sh,
-- resume.sh and restore.sh, as the owner. Sets :clean and :report, which holds
-- a count per kind of fault and never names a user. Test for :clean, because
-- psql treats a variable that was never set as false.
-- One statement sees one snapshot, so running transfers cause no false alarm.
-- It derives movements from the decisions, not from the views it would trust.
SELECT to_regclass('app.wallets') IS NOT NULL AS stored \gset
\if :stored
    \set stored_balance a.balance
\else
    -- A backup from before migration 004 has no stored balances yet.
    \set stored_balance l.total
\endif
WITH movements AS (
    SELECT m.wallet, m.delta, d.seq
    FROM app.decisions AS d
    CROSS JOIN LATERAL (VALUES (d.debit, -d.amount), (d.credit, d.amount)) AS m (wallet, delta)
    WHERE d.outcome = 'posted' AND m.wallet <> '00000000-0000-0000-0000-000000000000'
), running AS (
    -- seq is assigned under the wallet's lock, so it orders each wallet's entries.
    SELECT wallet, delta, sum(delta) OVER (PARTITION BY wallet ORDER BY seq ROWS UNBOUNDED PRECEDING) AS balance
    FROM movements
), ledger AS (
    SELECT wallet, sum(delta) AS total, min(balance) AS lowest FROM running GROUP BY wallet
), wallets AS (
    SELECT * FROM app.accounts WHERE owner_id IS NOT NULL
), faults AS (
    SELECT
        (SELECT count(*) FROM app.users AS u FULL JOIN wallets AS w ON w.id = u.id
         WHERE u.id IS NULL OR w.id IS NULL) AS ownership,
        (SELECT count(*) FROM (
            SELECT FROM wallets AS w LEFT JOIN app.decisions AS d ON d.kind = 'seed' AND d.credit = w.id
            GROUP BY w.id
            HAVING count(d.id) <> 1 OR NOT bool_and(d.outcome = 'posted' AND d.amount = 1000000
                AND d.debit = '00000000-0000-0000-0000-000000000000')) AS s) AS opening,
        (SELECT count(*) FROM wallets AS a LEFT JOIN ledger AS l ON l.wallet = a.id
         WHERE :stored_balance IS DISTINCT FROM l.total) AS balance,
        -- Handles never change, so a credited wallet must still own the name.
        (SELECT count(*) FROM app.decisions AS d LEFT JOIN app.users AS u ON u.handle = d.target
         WHERE d.kind = 'send' AND d.credit IS NOT NULL AND u.id IS DISTINCT FROM d.credit) AS recipient,
        (SELECT count(*) FROM ledger WHERE lowest < 0) AS overdraft
)
SELECT ownership + opening + balance + recipient + overdraft = 0 AS clean,
    CASE WHEN balance > 0 AND ownership + opening + recipient + overdraft = 0
        THEN 'balances differ from the ledger: ' ELSE 'ledger check: ' END ||
    format('ownership=%s opening=%s balance=%s recipient=%s overdraft=%s',
        ownership, opening, balance, recipient, overdraft) AS report
FROM faults \gset
