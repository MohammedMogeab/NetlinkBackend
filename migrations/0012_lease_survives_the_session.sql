-- 0012 — the lease survives the session, and the fencing token finally fences
--
-- Two bugs, one cause: the lease was treated as something taken once at login
-- and never thought about again.
--
-- ─── The lease expired while the customer was still online ───────────────
--
-- AcquireLease is called in exactly one place, at login. LeaseTTL is ten
-- minutes. AcquireLease treats `expires_at <= now` as free.
--
-- So at minute ten of a live session the card became available again, and the
-- same code could be used on a second router while the first customer was
-- still connected. One code, one balance, two people spending it.
--
-- That is the single invariant this whole product rests on, and it held for
-- ten minutes.
--
-- The fix is in Go, not here: renew the lease on every accounting update. A
-- session that is still reporting keeps its card.
--
-- ─── The token was computed and thrown away ─────────────────────────────
--
-- card_leases.fencing_token increments on every grant, exactly as designed.
-- Nothing ever read it. ReleaseLease(cardID, token) — the only function that
-- takes one — had zero callers, and CloseSession freed the lease with a bare
-- `DELETE ... WHERE card_id = $1`.
--
-- So a late Accounting-Stop from a finished session deleted a lease that had
-- since been granted to a different router, and that router's live customer
-- lost the exclusivity it was holding.
--
-- A token cannot fence anything if nobody remembers which one they hold. So
-- the session remembers it.

BEGIN;

-- Re-runnable: the harness applies every file to a database that may already
-- have them.

-- ─── The token has to be unique for all time ────────────────────────────
--
-- It was per-row and started at 1: AcquireLease inserts with fencing_token = 1
-- and the conflict branch does fencing_token + 1. That is fine while the row
-- lives, and wrong the moment it does not.
--
-- ReapExpiredLeases deletes expired rows. So:
--
--   1. router A holds the card, token 1, and its session records that
--   2. the lease expires and the reaper deletes the row
--   3. router B logs the same card in: fresh INSERT, token 1 again
--   4. a late packet from A's session renews or releases token 1 — and
--      matches, because it is the same number
--
-- A's stale session then extends B's lease, believes it still holds the card,
-- and never gets disconnected. Two sessions on one code, which is the exact
-- thing the token is supposed to make impossible.
--
-- A sequence fixes it at the root: a token is never issued twice, so a stale
-- one cannot match anything, ever. Nothing has to reason about reaping.
CREATE SEQUENCE IF NOT EXISTS card_lease_tokens AS bigint;

COMMENT ON SEQUENCE card_lease_tokens IS
    'Every lease grant takes the next value. Globally unique for all time, so '
    'a token from a finished session can never match a later grant of the '
    'same card. Gaps are expected and meaningless.';

-- Nullable on purpose. A session opened from an interim update — because the
-- Start packet was lost, which is normal on UDP over a bad link — may find no
-- lease to read a token from. NULL means "we do not know which grant this
-- session belongs to", and the code treats that as "do not touch the lease",
-- because deleting a lease we cannot prove is ours is the bug above.
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS fencing_token bigint;

COMMENT ON COLUMN sessions.fencing_token IS
    'The card_leases.fencing_token this session was granted. Renewal and '
    'release both check it, so a late packet from a finished session cannot '
    'free or extend a lease that now belongs to another router. NULL means '
    'unknown: leave the lease alone and let it expire on its own.';

-- ─── Sessions that should be dropped but cannot be ──────────────────────
--
-- Nothing in the system can end a live session. RADIUS Disconnect-Message on
-- UDP 3799 is enabled on every router we generate — the enrolment script sets
-- `/radius incoming set accept=yes port=3799` — and there is no Go client for
-- it. internal/aaa.Disconnector is an interface with no implementation.
--
-- Until there is one, a session that has lost its lease or run out of balance
-- keeps browsing until the router's own Session-Timeout, which can be four
-- hours. That is the current behaviour either way. What these columns change
-- is that it stops being invisible: the decision is recorded, with a reason
-- and a time, and "which sessions should have been dropped and were not" is
-- one query instead of a guess.
--
-- The CoA client reads these. Then the gap closes without a schema change.
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS disconnect_requested_at timestamptz;
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS disconnect_reason text;

COMMENT ON COLUMN sessions.disconnect_requested_at IS
    'Set when this session should be ended and we could not end it. Read by '
    'the CoA client once it exists. Never cleared: it is a record of what was '
    'decided, not a queue flag.';

-- Partial, because the interesting set is tiny and the table is the fastest
-- growing one in the system. Only open sessions with a request pending.
CREATE INDEX IF NOT EXISTS sessions_disconnect_pending_idx
    ON sessions (disconnect_requested_at)
    WHERE ended_at IS NULL AND disconnect_requested_at IS NOT NULL;

COMMIT;
