-- 0016 — what the operator says we owe
--
-- operator_statements is our number. This is theirs.
--
-- ─── Why both are kept ───────────────────────────────────────────────────
--
-- The operator invoices us from their own router counters. We compute from
-- RADIUS accounting. The two will never match exactly, and that is not a fault
-- in either:
--
--   * a router counts bytes on its interface; RADIUS counts what a session
--     reported, and the difference is layer-2 overhead
--   * traffic before a customer logs in, and anything in the walled garden,
--     crosses the router and belongs to no session at all
--   * a lost Accounting-Stop means we recorded less than really happened, which
--     is exactly what unattributed_usage exists to make visible
--
-- So the question is never "do they agree". It is "do they disagree by more than
-- usual", and answering that needs both numbers written down next to each other
-- for every month. Comparing them in a spreadsheet once is not a control; the
-- month somebody is busy is the month it is not done.
--
-- ─── This does not unfreeze the statement ────────────────────────────────
--
-- total_bytes, amount_minor and the lines are never touched. What is frozen is
-- our computation, and recording somebody else's claim beside it does not change
-- it — the same reason a dispute changes the status and not the amount.
--
-- ─── No threshold here ───────────────────────────────────────────────────
--
-- Deliberately. How much difference is acceptable is a judgement that will
-- change as we learn what normal looks like, and a number baked into a CHECK or
-- a query is a number nobody can tune without a migration. The difference is
-- computed and published; what counts as too much lives in the alert rule, which
-- is where thresholds belong.

BEGIN;

ALTER TABLE operator_statements
    ADD COLUMN IF NOT EXISTS claimed_bytes bigint;

ALTER TABLE operator_statements
    ADD COLUMN IF NOT EXISTS claimed_amount_minor bigint;

ALTER TABLE operator_statements
    ADD COLUMN IF NOT EXISTS claim_recorded_at timestamptz;

ALTER TABLE operator_statements
    ADD COLUMN IF NOT EXISTS claim_note text;

COMMENT ON COLUMN operator_statements.claimed_bytes IS
    'What the operator says they served this month, from their own counters. '
    'NULL means they have not invoiced us yet, which is different from claiming '
    'zero — one is waiting, the other is a disagreement.';

COMMENT ON COLUMN operator_statements.claimed_amount_minor IS
    'What the operator is asking for. Usually their bytes at the agreed rate, '
    'but recorded as sent rather than recomputed: if they have applied the rate '
    'differently, that is the thing worth seeing.';

-- All four move together or none do. Without this a row can carry a claimed
-- amount with no date, or a date with no claim, and then nobody can tell whether
-- the operator has invoiced yet.
ALTER TABLE operator_statements
    DROP CONSTRAINT IF EXISTS statements_claim_is_whole;

ALTER TABLE operator_statements
    ADD CONSTRAINT statements_claim_is_whole CHECK (
        (claimed_bytes IS NULL AND claimed_amount_minor IS NULL
                               AND claim_recorded_at IS NULL)
        OR
        (claimed_bytes IS NOT NULL AND claimed_amount_minor IS NOT NULL
                                   AND claim_recorded_at IS NOT NULL)
    );

ALTER TABLE operator_statements
    DROP CONSTRAINT IF EXISTS statements_claim_not_negative;

ALTER TABLE operator_statements
    ADD CONSTRAINT statements_claim_not_negative CHECK (
        (claimed_bytes IS NULL OR claimed_bytes >= 0)
        AND (claimed_amount_minor IS NULL OR claimed_amount_minor >= 0)
    );

-- For the job that publishes the worst disagreement: only issued months that
-- have actually been invoiced by the operator.
CREATE INDEX IF NOT EXISTS operator_statements_claimed_idx
    ON operator_statements (period_start DESC)
    WHERE claimed_bytes IS NOT NULL;

COMMIT;
