-- 0015 — what we owe each operator, per month
--
-- operator_rates says the price. This says the bill.
--
-- ─── Why a frozen row and not a query ────────────────────────────────────
--
-- The obvious design is to compute the amount on demand from usage_events. It is
-- wrong for one reason: an invoice you have already sent must never change.
--
-- Recompute it and it moves — because a late Accounting-Stop arrived, because
-- the reaper closed a stale session, because somebody corrected a rate. The
-- operator is holding a number on paper and our screen shows a different one,
-- and neither of us can tell which was ever right.
--
-- So issuing a statement is an act, not a view: the numbers are computed once,
-- written down, and never touched again. A preview that computes live is a
-- different thing, and it is deliberately not stored.
--
-- ─── Why it is computed from usage_events and not the aggregate ──────────
--
-- usage_hourly_by_router exists and looks made for this. It is not, because of
-- its own refresh policy in migration 0004:
--
--     end_offset => INTERVAL '1 hour'
--
-- The most recent hour is never materialised. A statement built from it is
-- missing the last hour of the month, every month, silently. The aggregate stays
-- for the live dashboard, which is what it was designed for.
--
-- usage_events has a 365-day retention policy, which does not matter here
-- precisely because the statement is frozen: nothing ever needs to re-derive it.
--
-- ─── Days, because a rate can change mid-month ──────────────────────────
--
-- Rates are effective-dated. If one changes on the 15th, the month cannot be
-- billed at a single number — each day is priced at the rate in force that day.
-- That is the whole reason operator_rates is a table, and the lines below are
-- what make it true rather than theoretical.
--
-- Every date here is a civil date in Asia/Aden. Yemen is UTC+3, and a month
-- boundary taken in UTC puts three hours of usage in the wrong month.

BEGIN;

CREATE TABLE IF NOT EXISTS operator_statements (
    id              uuid PRIMARY KEY,
    operator_id     uuid        NOT NULL REFERENCES operators(id),

    -- Half-open: [period_start, period_end). A closed range needs an end of
    -- 23:59:59.999... and then somebody decides how many nines, and usage in
    -- the gap belongs to no month at all.
    period_start    date        NOT NULL,
    period_end      date        NOT NULL,

    total_bytes     bigint      NOT NULL,
    amount_minor    bigint      NOT NULL,
    currency        text        NOT NULL DEFAULT 'YER',

    -- Bytes served in this period that could not be charged to any card, from
    -- unattributed_usage. Not part of the amount — we owe the operator for them
    -- either way — but recorded here because this is the one moment somebody
    -- looks at the month and can still ask why.
    unattributed_bytes bigint   NOT NULL DEFAULT 0,

    status          text        NOT NULL DEFAULT 'issued',

    -- No foreign key, for the same reason audit_log.actor_id has none: this is a
    -- permanent financial record and it has to outlive the employee who issued
    -- it. NULL for a system actor.
    issued_by       uuid,
    issued_at       timestamptz NOT NULL DEFAULT now(),
    paid_at         timestamptz,
    note            text,

    -- One statement per operator per month. Two would mean paying twice, and
    -- the second would look as official as the first.
    CONSTRAINT statements_one_per_period UNIQUE (operator_id, period_start),

    -- There is no 'draft'. A statement exists only once issued, because a draft
    -- an operator can see is a number they will act on. Previewing is a
    -- computation that is never stored.
    CONSTRAINT statements_status_valid
        CHECK (status IN ('issued', 'disputed', 'paid')),

    CONSTRAINT statements_period_ordered CHECK (period_end > period_start),
    CONSTRAINT statements_not_negative
        CHECK (total_bytes >= 0 AND amount_minor >= 0 AND unattributed_bytes >= 0),

    -- paid_at and status cannot disagree. Without this, a row can say 'paid'
    -- with no date or carry a date while still 'issued', and then nobody knows
    -- whether the money left.
    CONSTRAINT statements_paid_has_a_date
        CHECK ((status = 'paid') = (paid_at IS NOT NULL))
);

CREATE INDEX IF NOT EXISTS operator_statements_operator_idx
    ON operator_statements (operator_id, period_start DESC);

-- For "which operators have I not paid yet".
CREATE INDEX IF NOT EXISTS operator_statements_unpaid_idx
    ON operator_statements (period_start DESC) WHERE status <> 'paid';

COMMENT ON TABLE operator_statements IS
    'What we owe one operator for one month. Frozen at issue and never '
    'recomputed: an invoice already sent must not change because a late packet '
    'arrived. Previewing is a live computation and is not stored.';

-- ─── The breakdown ───────────────────────────────────────────────────────
--
-- One row per day per router. This is what an operator checks when they
-- disagree, so it has to stand on its own years later.

CREATE TABLE IF NOT EXISTS operator_statement_lines (
    id            uuid PRIMARY KEY,
    statement_id  uuid        NOT NULL
                  REFERENCES operator_statements(id) ON DELETE CASCADE,

    day           date        NOT NULL,

    -- No foreign key to routers, and the name is copied rather than joined.
    --
    -- A router can be removed or renamed. A frozen invoice that changes what it
    -- says because somebody edited a router today is not frozen, and one that
    -- cannot be read at all because the router is gone is worse.
    router_id     uuid        NOT NULL,
    router_name   text        NOT NULL,

    in_bytes      bigint      NOT NULL,
    out_bytes     bigint      NOT NULL,

    -- The rate that applied on this day, copied. Looking it up again later would
    -- re-price a settled line the moment anyone corrected a rate.
    minor_per_gb  bigint      NOT NULL,
    amount_minor  bigint      NOT NULL,

    CONSTRAINT statement_lines_one_per_router_per_day
        UNIQUE (statement_id, day, router_id),

    CONSTRAINT statement_lines_not_negative
        CHECK (in_bytes >= 0 AND out_bytes >= 0
               AND minor_per_gb > 0 AND amount_minor >= 0)
);

CREATE INDEX IF NOT EXISTS operator_statement_lines_statement_idx
    ON operator_statement_lines (statement_id, day, router_name);

COMMENT ON TABLE operator_statement_lines IS
    'One row per day per router. The statement total is exactly the sum of '
    'these, so an operator adding up the breakdown by hand reaches the number '
    'on the invoice.';

COMMENT ON COLUMN operator_statement_lines.amount_minor IS
    'Rounded per line, so the lines add up to the total exactly. Rounding once '
    'on the month would be a few minor units more accurate and would leave an '
    'invoice whose breakdown does not sum to its own total, which is worth less '
    'than the precision.';

COMMIT;
