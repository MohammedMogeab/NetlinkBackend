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

-- ─── Why sessions is in this query ───────────────────────────────────────
--
-- usage_events is no longer written on every accounting packet. Migration 0018
-- accumulates usage on the session row and flushes it as one row every fifteen
-- minutes, because 0004 sized the hypertable for that and nobody built it.
--
-- card_balances is still charged on every packet. So for up to fifteen minutes
-- the snapshot legitimately runs ahead of usage_events by whatever is waiting in
-- the accumulator. Without adding it back, every card with an open session reads
-- as drifted, netlink_balance_reconciliation_drift is never zero, and the
-- LedgerDrift alert fires from the first session forever — which is how an alert
-- stops being read.
--
-- Only open sessions are counted. CloseSession and ReapStaleSessions both flush
-- before they clear, so a CLOSED session holding a leftover accumulator means
-- usage was charged and its row never written. Excluding those here is what
-- makes that show up as drift instead of hiding it.
WITH used AS (
    SELECT card_id,
           sum(delta_in_bytes + delta_out_bytes) AS bytes,
           sum(delta_seconds)                    AS seconds
    FROM usage_events
    GROUP BY card_id
),
waiting AS (
    SELECT card_id,
           sum(pending_in_bytes + pending_out_bytes) AS bytes,
           sum(pending_seconds)                      AS seconds
    FROM sessions
    WHERE ended_at IS NULL
    GROUP BY card_id
)
-- LEFT JOIN on used, where this was an inner join. A card whose first window has
-- not flushed yet has a moved balance and no usage_events row at all, and an
-- inner join skipped it — so introducing the accumulator would have introduced a
-- blind spot exactly where the numbers are newest.
SELECT b.card_id,
       b.data_used                   AS snapshot_bytes,
       COALESCE(u.bytes, 0)          AS recorded_bytes,
       COALESCE(w.bytes, 0)          AS waiting_bytes,
       b.data_used - COALESCE(u.bytes, 0) - COALESCE(w.bytes, 0) AS difference
FROM card_balances b
LEFT JOIN used    u ON u.card_id = b.card_id
LEFT JOIN waiting w ON w.card_id = b.card_id
WHERE b.data_used <> COALESCE(u.bytes, 0) + COALESCE(w.bytes, 0)
   OR b.time_used <> COALESCE(u.seconds, 0) + COALESCE(w.seconds, 0);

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

-- The first term must stay in step with section 2, including the accumulator
-- and the LEFT JOINs. It was the same query with count(*) around it, and the two
-- disagreeing would mean the gauge and the list of offending cards told
-- different stories.
SELECT (
    (SELECT count(*) FROM card_balances b
      LEFT JOIN (SELECT card_id, sum(delta_in_bytes + delta_out_bytes) AS bytes
                   FROM usage_events GROUP BY card_id) u ON u.card_id = b.card_id
      LEFT JOIN (SELECT card_id, sum(pending_in_bytes + pending_out_bytes) AS bytes
                   FROM sessions WHERE ended_at IS NULL
                  GROUP BY card_id) w ON w.card_id = b.card_id
     WHERE b.data_used <> COALESCE(u.bytes, 0) + COALESCE(w.bytes, 0))
  + (SELECT count(*) FROM wallets w
      LEFT JOIN (SELECT wallet_id, sum(delta_minor) AS total
                   FROM wallet_entries GROUP BY wallet_id) l ON l.wallet_id = w.id
     WHERE w.balance_minor <> COALESCE(l.total, 0))
  + (SELECT count(*) FROM card_balances b
      LEFT JOIN card_entitlements e ON e.card_id = b.card_id
     WHERE e.card_id IS NULL)
) AS drift;
