-- reconcile.sql — does the money still add up?
--
-- card_balances holds totals that are kept up to date as usage arrives, so
-- that a login reads one row instead of adding up the whole history. That is
-- what makes authentication O(1) — and it also means there are now two
-- places the same truth is written, which can disagree.
--
-- The ledger is the authority. card_entitlements and usage_events are
-- append-only; the snapshot is derived. When they differ, the snapshot is
-- wrong, and the difference is either a crash halfway through a transaction
-- or a bug.
--
-- Run nightly, and after any restore. Every number below should be zero.
--
--     psql -d netlink -f reconcile.sql

\echo ''
\echo '=== 1. Entitlement: does the snapshot match the grants? ==='
\echo 'Expect no rows. Each row is a card whose total was computed wrong.'

WITH granted AS (
    SELECT card_id,
           -- One unlimited grant makes the whole card unlimited, so NULL has
           -- to win over any number. bool_or finds that; SUM would quietly
           -- treat NULL as zero and turn an unlimited card into a limited one.
           bool_or(data_bytes IS NULL)   AS data_unlimited,
           sum(data_bytes)               AS data_total,
           bool_or(time_seconds IS NULL) AS time_unlimited,
           sum(time_seconds)             AS time_total
    FROM card_entitlements
    GROUP BY card_id
)
SELECT b.card_id,
       b.data_entitled  AS snapshot_data,
       CASE WHEN g.data_unlimited THEN NULL ELSE g.data_total END AS ledger_data,
       b.time_entitled  AS snapshot_time,
       CASE WHEN g.time_unlimited THEN NULL ELSE g.time_total END AS ledger_time
FROM card_balances b
JOIN granted g ON g.card_id = b.card_id
WHERE b.data_entitled IS DISTINCT FROM
        (CASE WHEN g.data_unlimited THEN NULL ELSE g.data_total END)
   OR b.time_entitled IS DISTINCT FROM
        (CASE WHEN g.time_unlimited THEN NULL ELSE g.time_total END);

\echo ''
\echo '=== 2. Usage: does data_used match what was recorded? ==='
\echo 'Expect no rows. A card here has been charged the wrong amount.'

WITH used AS (
    SELECT card_id,
           sum(delta_in_bytes + delta_out_bytes) AS bytes,
           sum(delta_seconds)                    AS seconds
    FROM usage_events
    GROUP BY card_id
)
SELECT b.card_id,
       b.data_used AS snapshot_bytes,
       u.bytes     AS ledger_bytes,
       b.data_used - u.bytes AS difference
FROM card_balances b
JOIN used u ON u.card_id = b.card_id
WHERE b.data_used <> u.bytes
   OR b.time_used <> u.seconds;

\echo ''
\echo '=== 3. Wallets: does the balance match the entries? ==='
\echo 'Expect no rows. This is real money.'

WITH ledger AS (
    SELECT wallet_id, sum(delta_minor) AS total
    FROM wallet_entries
    GROUP BY wallet_id
)
SELECT w.id,
       w.balance_minor AS snapshot,
       COALESCE(l.total, 0) AS ledger,
       w.balance_minor - COALESCE(l.total, 0) AS difference
FROM wallets w
LEFT JOIN ledger l ON l.wallet_id = w.id
WHERE w.balance_minor <> COALESCE(l.total, 0);

\echo ''
\echo '=== 4. Cards with a balance row but no entitlement ==='
\echo 'Expect no rows. A card here can authenticate against a total nobody granted.'

SELECT b.card_id
FROM card_balances b
LEFT JOIN card_entitlements e ON e.card_id = b.card_id
WHERE e.card_id IS NULL;

\echo ''
\echo '=== 5. Leases held by a session that has ended ==='
\echo 'Expect no rows, or a few seconds old. A lease outliving its session'
\echo 'locks a paying customer out of their own card until it expires.'

SELECT l.card_id, l.router_id, l.expires_at
FROM card_leases l
LEFT JOIN sessions s
       ON s.card_id = l.card_id AND s.ended_at IS NULL
WHERE s.id IS NULL;

\echo ''
\echo '=== 6. The single number for monitoring ==='
\echo 'netlink_balance_reconciliation_drift. Anything but 0 needs a person.'

SELECT (
    (SELECT count(*) FROM card_balances b
      JOIN (SELECT card_id, sum(delta_in_bytes + delta_out_bytes) AS bytes
              FROM usage_events GROUP BY card_id) u ON u.card_id = b.card_id
     WHERE b.data_used <> u.bytes)
  + (SELECT count(*) FROM wallets w
      LEFT JOIN (SELECT wallet_id, sum(delta_minor) AS total
                   FROM wallet_entries GROUP BY wallet_id) l ON l.wallet_id = w.id
     WHERE w.balance_minor <> COALESCE(l.total, 0))
  + (SELECT count(*) FROM card_balances b
      LEFT JOIN card_entitlements e ON e.card_id = b.card_id
     WHERE e.card_id IS NULL)
) AS drift;
