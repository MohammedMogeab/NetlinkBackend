-- 0032 — what a custom package costs, and letting a price be corrected
--
-- ─── Two gaps, one migration, because they are the same gap ──────────────
--
-- The app has a finished "build your own package" screen: a slider from 1 to
-- 100 GB, four validity choices, a vanity code field. It has never worked,
-- because POST /v1/packages/quote does not exist, and that endpoint does not
-- exist because nothing in this schema could answer the only question it
-- asks: what do we charge for a gigabyte?
--
-- internal/api/contract_test.go has carried that as a declared gap for
-- months, with the honest reason: "inventing what the business charges per
-- gigabyte is not a decision code should make". It still is not. So this
-- adds the place for a person to write the number down, not the number.
--
-- ─── And a price that cannot be corrected ────────────────────────────────
--
-- packages can be created and retired. Nothing can change a price. So the
-- "1 GB" package sits on sale at 150000 minor units — 1,500 YER for a
-- gigabyte, next to another package selling the same gigabyte for 200 — and
-- the only way to fix it today is to retire it and make a new one.
--
-- That is why two sold and seventeen sold of the other. A price nobody can
-- correct becomes a price nobody looks at.
--
-- Nothing here changes a price. It makes one changeable.

BEGIN;

-- ─── What we charge for a gigabyte somebody builds themselves ────────────

ALTER TABLE billing_policy
    ADD COLUMN IF NOT EXISTS custom_minor_per_gb bigint;

COMMENT ON COLUMN billing_policy.custom_minor_per_gb IS
    'What one gigabyte of a custom package sells for, in minor units. NULL '
    'means custom packages are not on sale — which is the honest state when '
    'nobody has decided a price, and is what the quote endpoint refuses on.';

ALTER TABLE billing_policy
    ADD CONSTRAINT billing_policy_custom_positive
        CHECK (custom_minor_per_gb IS NULL OR custom_minor_per_gb > 0);

-- It sits beside standard_minor_per_gb deliberately.
--
-- That column is what a gigabyte COSTS us; this is what a custom one SELLS
-- for. Keeping them in one row means the margin is one subtraction away, one
-- audit trail covers both, and nobody can change what we charge without
-- seeing what it costs directly above it.

-- ─── How much more a longer card costs ───────────────────────────────────
--
-- A table and not four columns, so a fifth duration is a row rather than a
-- migration — and so the admin screen can render whatever exists instead of
-- a hardcoded four.
--
-- ─── Why longer costs more at all ────────────────────────────────────────
--
-- Not because the data costs more: a gigabyte is a gigabyte. Because a
-- one-day card is often never finished and a ninety-day card almost always
-- is. The factor prices how likely the customer is to actually spend what
-- they bought, which is the thing that really costs us.

CREATE TABLE IF NOT EXISTS custom_validity_pricing (
    days       integer PRIMARY KEY,

    -- Basis points. 10000 = 1.0 = no change; 11500 = 1.15.
    --
    -- Basis points rather than a float for the same reason every amount in
    -- this schema is minor units: a price that renders as 2012.4999999 in
    -- one place and 2012.5 in another is a number somebody will eventually
    -- ask about.
    factor_bps integer NOT NULL,

    updated_by uuid,
    updated_at timestamptz NOT NULL DEFAULT now(),

    CONSTRAINT custom_validity_days_sane   CHECK (days BETWEEN 1 AND 365),
    CONSTRAINT custom_validity_factor_sane CHECK (factor_bps BETWEEN 1000 AND 100000)
);

COMMENT ON TABLE custom_validity_pricing IS
    'How much a custom package costs for each validity the app offers. The '
    'four rows below match VALIDITY_CHOICES in CustomPackageScreen.tsx; a '
    'duration with no row here cannot be quoted.';

-- The four the app offers today, at factors that are a starting point and
-- are meant to be argued with. Explicit numbers rather than the logarithm
-- the app currently guesses with, because four numbers can be read aloud to
-- an operator and a curve cannot.
INSERT INTO custom_validity_pricing (days, factor_bps) VALUES
    (1,  10000),   -- 1.00
    (7,  11500),   -- 1.15
    (30, 13500),   -- 1.35
    (90, 16000)    -- 1.60
ON CONFLICT (days) DO NOTHING;

COMMIT;
