-- 0031 — a gigabyte costs more at some operators than others
--
-- ─── The problem this exists for ─────────────────────────────────────────
--
-- One code works at every operator and spends one shared balance. That is the
-- product. But operators charge us different prices per gigabyte — today 150,
-- 200 and 340 YER — and a package sells for one price everywhere.
--
-- So the margin on an identical sale depends on nothing but which shop the
-- customer happens to walk into:
--
--     1 GB sold for 200, served at 150  ->  we keep  50
--     1 GB sold for 200, served at 200  ->  we keep   0
--     1 GB sold for 200, served at 340  ->  we LOSE 140
--
-- That is not a rounding problem. It ran for weeks before anything could see
-- it, and the finance screen added in 0030's release is what finally did.
--
-- ─── What this changes ───────────────────────────────────────────────────
--
-- A card's balance stops being counted in raw bytes and starts being counted
-- in bytes AT THE STANDARD RATE. A gigabyte served somewhere twice as
-- expensive spends twice as much of it.
--
-- The customer still holds one code and one balance that works everywhere.
-- What changes is how fast it drains in expensive coverage — which is the
-- same thing every prepaid roaming arrangement in telecoms has done for
-- thirty years, and the only arrangement under which a flat retail price and
-- variable wholesale prices can both be true.
--
-- ─── Why it is OFF until somebody turns it on ────────────────────────────
--
-- standard_minor_per_gb is NULL by default, and a NULL standard means every
-- weight is 1.0 — which is exactly today's behaviour, byte for byte.
--
-- Deliberate. This migration ships with the release that computes weights,
-- and a release that silently changed how fast every customer's data drained
-- would be the worst possible way to introduce it. Turning it on is a
-- deliberate act, by an admin, recorded in the audit log.

BEGIN;

-- ─── The one number the whole thing turns on ─────────────────────────────

CREATE TABLE IF NOT EXISTS billing_policy (
    -- Exactly one row, ever. A second row would mean two answers to "what is
    -- a standard gigabyte", and the one that won would depend on the ORDER BY
    -- of whichever query read it last.
    id                   boolean PRIMARY KEY DEFAULT true,

    -- What one gigabyte of balance is worth, in minor units.
    --
    -- NULL disables weighting entirely: every operator weighs 1.0 and a byte
    -- is a byte, as it was before this table existed.
    --
    -- Set it to the rate most of the fleet charges — the price at which a
    -- customer's gigabyte really is a gigabyte. Operators above it consume
    -- balance faster; operators below it consume it slower, which is a
    -- discount we can afford precisely because they are cheap.
    standard_minor_per_gb bigint,

    currency             text        NOT NULL DEFAULT 'YER',

    -- Who decided, and when. This number changes what every customer in the
    -- country receives for their money, so "who set this" must have an answer
    -- that outlives the person. Not a foreign key, for the same reason
    -- audit_log.actor_id is not one.
    updated_by           uuid,
    updated_at           timestamptz NOT NULL DEFAULT now(),

    CONSTRAINT billing_policy_single_row CHECK (id),
    CONSTRAINT billing_policy_standard_positive
        CHECK (standard_minor_per_gb IS NULL OR standard_minor_per_gb > 0)
);

COMMENT ON TABLE billing_policy IS
    'One row. standard_minor_per_gb is what a gigabyte of card balance is '
    'worth; NULL means weighting is off and a byte is a byte.';

INSERT INTO billing_policy (id, standard_minor_per_gb)
VALUES (true, NULL)
ON CONFLICT (id) DO NOTHING;

-- ─── What each operator's gigabyte costs, relative to standard ───────────

ALTER TABLE operators
    ADD COLUMN IF NOT EXISTS cost_weight_bps integer NOT NULL DEFAULT 10000;

COMMENT ON COLUMN operators.cost_weight_bps IS
    'How much balance one byte here spends, in basis points. 10000 = 1.0 = '
    'the standard rate. 22667 means this operator costs 2.2667x standard, so '
    'a megabyte served here takes 2.2667 MB off the card.';

ALTER TABLE operators
    ADD CONSTRAINT operators_weight_sane
        CHECK (cost_weight_bps BETWEEN 1 AND 1000000);

-- The ceiling of 100x is not arithmetic, it is a tripwire.
--
-- A weight that large means somebody agreed a rate a hundred times the
-- standard, and the honest outcome is a refused write rather than a fleet of
-- cards that empty in seconds and a support queue nobody can explain.

-- Stored rather than computed per request. The alternative is reading
-- operator_rates on every accounting packet and every login — the two hottest
-- paths in the system — to answer a question whose answer changes a few times
-- a year. SetOperatorRate recomputes it in the same transaction as the rate,
-- so the two can never disagree.

COMMIT;
