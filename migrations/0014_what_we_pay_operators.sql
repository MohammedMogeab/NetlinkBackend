-- 0014 — what we pay an operator per GB
--
-- The business is: independent operators run the hotspots, we buy the bandwidth
-- our customers use at their routers, and at the end of each month we pay them
-- for it. One operator might charge 150 YER per GB and another 300.
--
-- ─── Why revenue_share_bps cannot express that ───────────────────────────
--
-- operators.revenue_share_bps is an integer 0..10000, commented "Share of
-- revenue in basis points. 1500 = 15%." A percentage cannot hold "150 YER per
-- GB". The column, its CHECK, its comment, the admin API that writes it and the
-- dashboard field that edits it all encode a model this business does not use.
--
-- ─── Why a table and not a column ────────────────────────────────────────
--
-- A single rate column silently rewrites history. Raise a price on the 15th and
-- every day already billed is re-priced at the new number; an operator
-- disputing last March gets today's rate applied to it.
--
-- So: append-only, effective-dated. The rate in force on a day is the row with
-- the greatest effective_from on or before it. Nothing is ever edited, which is
-- the same shape card_entitlements already uses and for the same reason — any
-- dispute is answered by reading rows.
--
-- ─── A GB is 10^9 bytes ──────────────────────────────────────────────────
--
-- Decided explicitly, because the alternative is 2^30 and the difference is
-- 7.4% of the entire bandwidth bill. 10^9 is what an operator's own upstream
-- contract will say. This must be written into the operator agreement in words;
-- a number that only exists in a database is not an agreement.
--
-- ─── Dates, in Asia/Aden ─────────────────────────────────────────────────
--
-- A rate changes on a day boundary, not at an instant, so this is a date. Yemen
-- is UTC+3, and a month boundary computed in UTC would put three hours of usage
-- in the wrong month every single month. Every date here means a civil date in
-- Asia/Aden.
--
-- ─── revenue_share_bps is NOT dropped here ───────────────────────────────
--
-- Deliberately, and this is the rule worth keeping: a rollback swaps the image
-- back and cannot undo a migration, so a migration has to be safe for the
-- PREVIOUS binary too. The binary running right now SELECTs revenue_share_bps
-- in five places. Dropping it here would mean a rollback starts a binary against
-- a schema it cannot read, which is a rollback that does not work — on exactly
-- the day you need one.
--
-- So: this release stops using the column. A later migration drops it, once the
-- release that ignores it is deployed and has stayed up. Additive now,
-- destructive one release later.

BEGIN;

CREATE TABLE IF NOT EXISTS operator_rates (
    id             uuid PRIMARY KEY,
    operator_id    uuid        NOT NULL REFERENCES operators(id),

    -- Minor units per 10^9 bytes. 15000 = 150.00 YER per GB.
    -- A whole number, never a float: money and floats do not mix.
    minor_per_gb   bigint      NOT NULL,
    currency       text        NOT NULL DEFAULT 'YER',

    -- The civil date in Asia/Aden from which this rate applies.
    effective_from date        NOT NULL,

    note           text,

    -- Who agreed it. Deliberately NOT a foreign key to users, for the same
    -- reason audit_log.actor_id is not one: this is a permanent financial
    -- record, and it has to outlive the employee who agreed the price. With a
    -- foreign key, removing a staff account would either be refused or take
    -- the history of what we owed with it.
    --
    -- NULL for a system actor, which is how the command-line tools appear.
    created_by     uuid,
    created_at     timestamptz NOT NULL DEFAULT now(),

    -- Zero is not a rate, it is a mistake. An operator we pay nothing per GB
    -- would silently produce a zero invoice every month and look fine.
    CONSTRAINT operator_rates_positive CHECK (minor_per_gb > 0),

    -- One rate per operator per day. Two rows for the same day would make
    -- "the rate in force" ambiguous, and the tie-break would be an accident.
    CONSTRAINT operator_rates_one_per_day UNIQUE (operator_id, effective_from)
);

-- The lookup is always "the newest rate on or before this date", so the index
-- is descending on the date.
CREATE INDEX IF NOT EXISTS operator_rates_lookup_idx
    ON operator_rates (operator_id, effective_from DESC);

COMMENT ON TABLE operator_rates IS
    'What we pay each operator per GB, effective-dated and append-only. The rate '
    'in force on a date is the row with the greatest effective_from on or before '
    'it. Never edit a row: a past invoice must keep the rate it was billed at.';

COMMENT ON COLUMN operator_rates.minor_per_gb IS
    'Minor units per 10^9 bytes. 15000 = 150.00 YER per GB. A GB is 10^9, not '
    '2^30 — the difference is 7.4% of the bandwidth bill and it is agreed in '
    'writing with the operator.';

COMMENT ON COLUMN operator_rates.effective_from IS
    'Civil date in Asia/Aden. Billing months are Asia/Aden months, because a '
    'month boundary in UTC puts three hours of usage in the wrong month.';

COMMENT ON COLUMN operators.revenue_share_bps IS
    'DEPRECATED and unread as of migration 0014. This business buys bandwidth '
    'per GB rather than sharing revenue, so a percentage cannot express the '
    'deal; see operator_rates. Kept only so a rollback to the previous binary '
    'still works, and dropped in a later migration.';

COMMIT;
