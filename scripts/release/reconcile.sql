-- nexxo-fp: 39bd6ee0
-- Compare every wallet with the entries behind it. Read by reconcile.sh,
-- resume.sh and restore.sh, as the owner. Sets :clean and :report, which holds
-- a count per kind of fault and never names a user. Test for :clean, because
-- psql treats a variable that was never set as false.
-- One statement sees one snapshot, so running transfers cause no false alarm.
-- It derives movements from the decisions, not from the views it would trust.
SELECT to_regclass('app.wallets') IS NOT NULL AS stored, to_regclass('app.balance_shards') IS NOT NULL AS sharded,
    to_regclass('app.batches') IS NOT NULL AS batched \gset
\if :sharded
    -- A busy wallet keeps part of its money in shards, also after it is unmarked.
    \set stored_balance '(a.balance + COALESCE((SELECT sum(s.balance) FROM app.balance_shards AS s WHERE s.wallet = a.id), 0))'
    -- A credit to a shard without a row fails and stops all writes.
    \set missing_shards '(SELECT count(*) FROM app.busy_wallets AS b, generate_series(0, b.shards - 1) AS n WHERE NOT EXISTS (SELECT FROM app.balance_shards AS s WHERE s.wallet = b.wallet AND s.shard = n))'
\elif :stored
    -- A backup from before migration 011.
    \set stored_balance a.balance
    \set missing_shards 0
\else
    -- A backup from before migration 004 has no stored balances yet.
    \set stored_balance l.total
    \set missing_shards 0
\endif
\if :batched
    -- All lines were paid as written, or none was. Balances cannot show this.
    -- Same rules as storedBatch.consistent, which stops writes when they fail.
    \set broken_batches '(SELECT count(*) FROM app.batches AS b WHERE (SELECT count(*) = b.line_count AND sum(l.amount) = b.total AND (count(l.problem) > 0) = (b.outcome = $$line_refused$$) AND bool_and(CASE WHEN b.outcome = $$posted$$ THEN d.id IS NOT NULL AND d.kind = $$send$$ AND d.outcome = $$posted$$ AND d.debit = b.debit AND d.target = l.target AND d.amount = l.amount ELSE l.decision_id IS NULL END) FROM app.batch_lines AS l LEFT JOIN app.decisions AS d ON d.id = l.decision_id WHERE l.batch_id = b.id) IS NOT TRUE)'
\else
    -- A backup from before migration 012.
    \set broken_batches 0
\endif
WITH movements AS (
    SELECT m.wallet, m.delta, d.seq
    FROM app.decisions AS d
    CROSS JOIN LATERAL (VALUES (d.debit, -d.amount), (d.credit, d.amount)) AS m (wallet, delta)
    WHERE d.outcome = 'posted' AND m.wallet <> '00000000-0000-0000-0000-000000000000'
), running AS (
    -- Payments from a wallet take seq under its lock and after the credits they
    -- spend. Credits of a busy wallet may commit in another order, which only adds.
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
        (SELECT count(*) FROM ledger WHERE lowest < 0) AS overdraft,
        :missing_shards AS shards,
        :broken_batches AS batch
)
SELECT ownership + opening + balance + recipient + overdraft + shards + batch = 0 AS clean,
    CASE WHEN balance > 0 AND ownership + opening + recipient + overdraft + shards + batch = 0
        THEN 'balances differ from the ledger: ' ELSE 'ledger check: ' END ||
    format('ownership=%s opening=%s balance=%s recipient=%s overdraft=%s shards=%s batch=%s',
        ownership, opening, balance, recipient, overdraft, shards, batch) AS report
FROM faults \gset
