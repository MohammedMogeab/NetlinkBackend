-- 0018 — the accumulator migration 0004 described and nobody built
--
-- ─── What 0004 said ──────────────────────────────────────────────────────
--
-- Word for word, above CREATE TABLE usage_events:
--
--     NOT one row per interim update. The Go service keeps the numbers in
--     memory and writes one row per session every 15 minutes.
--
--     At 50,000 people online:
--       one row per minute    → 72,000,000 rows a day
--       one row per 15 min    →  4,800,000 rows a day
--
-- The in-memory part was never written. ApplyUsage inserted a row on every
-- accounting packet, and internal/aaa tells every router
-- Acct-Interim-Interval: 60. So the table has been taking fifteen times what
-- it was sized, compressed and retained for, and the comment describing it
-- described code that did not exist.
--
-- Nothing is wrong today because there are almost no customers. It breaks when
-- the platform is busy, which is the worst moment to discover the hypertable
-- is fifteen times larger than planned.
--
-- ─── Why these columns and not memory ────────────────────────────────────
--
-- 0004 said memory. Memory is the wrong place.
--
-- A restart or a crash would drop up to fifteen minutes of usage for every
-- session open at that instant, all at once. That usage is not a statistic: we
-- buy bandwidth from operators per GB and they invoice us from their own
-- counters, so bytes we forget are bytes we pay for twice over — once to the
-- operator, and once more in the argument about whose number is right.
--
-- These columns cost nothing extra. The accounting path already UPDATEs this
-- row on every packet to store the absolute counters, so the accumulator rides
-- along in a statement that was happening anyway. A crash loses nothing: the
-- accumulator is committed in the same transaction as the balance it came from.
--
-- ─── What does not change ────────────────────────────────────────────────
--
-- card_balances still moves on every single packet. A customer who runs out of
-- data is still cut off within one interim interval. Only the reporting row is
-- batched, so nothing a customer experiences is different.
--
-- ─── The thing that has to be remembered ─────────────────────────────────
--
-- deploy/scripts/reconcile.sql compares card_balances.data_used against the sum
-- of usage_events. With usage waiting here for up to fifteen minutes, those two
-- legitimately disagree by whatever is in these columns. reconcile.sql is
-- changed in the same commit to add it back. Without that,
-- netlink_balance_reconciliation_drift is non-zero from the first session and
-- the LedgerDrift alert cries wolf for ever — which is how an alert stops being
-- believed.

BEGIN;

ALTER TABLE sessions
    ADD COLUMN IF NOT EXISTS pending_in_bytes  bigint NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS pending_out_bytes bigint NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS pending_seconds   bigint NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS pending_since     timestamptz;

-- Same shape as sessions_bytes_not_negative on the absolute counters. A
-- negative accumulator would be subtracted from an operator's invoice.
ALTER TABLE sessions DROP CONSTRAINT IF EXISTS sessions_pending_not_negative;

ALTER TABLE sessions ADD CONSTRAINT sessions_pending_not_negative
    CHECK (pending_in_bytes >= 0
       AND pending_out_bytes >= 0
       AND pending_seconds >= 0);

COMMENT ON COLUMN sessions.pending_in_bytes IS
    'Usage charged to the balance but not yet written to usage_events. Flushed '
    'as one row every 15 minutes, at every Asia/Aden day boundary, and when the '
    'session closes. Counted by deploy/scripts/reconcile.sql, which would '
    'otherwise read every open session as drift.';

COMMENT ON COLUMN sessions.pending_since IS
    'When the current accumulation window opened, and the timestamp the flushed '
    'usage_events row carries. NULL means nothing is waiting. It is the window '
    'start rather than the flush moment because statements bucket usage by '
    'Asia/Aden day: timestamping at the flush would move a window that began '
    'before midnight into the next day, and on the first of a month into the '
    'next invoice.';

-- Anything already open predates the accumulator. Its usage is all in
-- usage_events, which is correct and must not be counted twice, so the
-- accumulator starts empty — which the DEFAULT 0 and NULL above already give.
-- Stated here only so the next reader does not go looking for a backfill.

COMMIT;
