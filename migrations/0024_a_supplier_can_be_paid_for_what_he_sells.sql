-- 0024 — the supplier's economics, and a wallet top-up that is a real order
--
-- The supplier tables have existed since 0005 and nothing has ever read them.
-- The app, meanwhile, has ten supplier screens and calls twelve endpoints that
-- do not exist. This migration adds the three things the schema was missing
-- before those endpoints could be written honestly.
--
-- 1. What a supplier pays. catalog.Package has carried a WholesalePrice field
--    since the beginning, with careful logic to omit it from everyone who is
--    not a supplier — and no column behind it, so it has always been nil.
--    SRS Q-6 is the reason: the discount structure was never decided.
--
-- 2. A wallet top-up had nowhere to live. orders_one_source demanded a package
--    or a quote, and a top-up is neither: it is money coming in, not goods
--    going out. The app expects an ApiOrder back from it, which is right —
--    a top-up is paid for exactly like a purchase, through the same provider,
--    with the same idempotency — so it becomes a third kind of order rather
--    than a second table with a parallel payment path.
--
-- 3. A delivery that failed had no room to say why.

BEGIN;

-- ─── What a supplier pays ────────────────────────────────────────────────
--
-- A per-package wholesale price, not a percentage. Three reasons:
--
--   - A flat percentage is expressible with it (set every package to the same
--     fraction of retail) and the reverse is not true.
--   - Margin on a 1 GB card and a 100 GB card are not the same business, and
--     a single percentage forces them to be.
--   - It is one number a human can read next to the retail price and check.
--
-- NULL means this package is not for resale. That is a real state: a
-- promotional or diaspora-only package should not appear in a supplier's
-- stock list, and leaving the price NULL says so without a second flag.

ALTER TABLE packages
    ADD COLUMN IF NOT EXISTS wholesale_price_minor bigint;

COMMENT ON COLUMN packages.wholesale_price_minor IS
    'What a supplier pays, in minor units of the package currency. NULL means '
    'the package is not sold to suppliers at all. Must not exceed price_minor: '
    'a supplier who pays more than retail loses money on every sale.';

-- A supplier must never pay more than the customer. If this is ever violated
-- the supplier's margin is negative and every sale makes the loss bigger, so
-- it is refused at write time rather than discovered in a monthly report.
ALTER TABLE packages
    DROP CONSTRAINT IF EXISTS packages_wholesale_sane;

ALTER TABLE packages
    ADD CONSTRAINT packages_wholesale_sane CHECK (
        wholesale_price_minor IS NULL
        OR (wholesale_price_minor >= 0 AND wholesale_price_minor <= price_minor));

-- ─── When to tell a supplier he is running out ───────────────────────────
--
-- ApiSupplierSummary.lowStockPackageIds needs a line to fall below. It is per
-- package because stock is counted per package, and a supplier who keeps two
-- 100 GB cards is not short while one who keeps two 1 GB cards is.
--
-- NULL means do not warn about this package.

ALTER TABLE packages
    ADD COLUMN IF NOT EXISTS reorder_threshold integer;

ALTER TABLE packages
    DROP CONSTRAINT IF EXISTS packages_reorder_threshold_sane;

ALTER TABLE packages
    ADD CONSTRAINT packages_reorder_threshold_sane CHECK (
        reorder_threshold IS NULL OR reorder_threshold >= 0);

COMMENT ON COLUMN packages.reorder_threshold IS
    'Unsent cards below which a supplier is warned. NULL means never warn.';

-- ─── An order can now be three things ────────────────────────────────────
--
-- kind is explicit rather than inferred from which column is populated.
-- Inferring works until the day a fourth kind arrives whose shape collides
-- with a third, and it reads badly in every report.
--
-- Note what this is NOT. orders.is_top_up already exists and means something
-- entirely different: topping up a CARD, where a new code absorbs the
-- remaining balance of an old one. A wallet top-up adds money to a supplier's
-- float and issues no card at all. The two words are the same and the two
-- operations share nothing, which is precisely why the new one gets a column
-- of its own rather than overloading that boolean.

ALTER TABLE orders
    ADD COLUMN IF NOT EXISTS kind text NOT NULL DEFAULT 'package';

-- Backfill before the constraint, so an existing quote-sourced order (there
-- are none today, because no quote code was ever written, but the column and
-- its CHECK have been there since 0005) does not fail the new rule.
UPDATE orders SET kind = 'quote' WHERE quote_id IS NOT NULL AND kind = 'package';

ALTER TABLE orders
    DROP CONSTRAINT IF EXISTS orders_kind_valid;

ALTER TABLE orders
    ADD CONSTRAINT orders_kind_valid
        CHECK (kind IN ('package', 'quote', 'wallet_topup'));

-- Replaces the two-way check from 0005. Same intent — exactly one source,
-- never both, never neither — extended to three and tied to kind, so the
-- discriminator and the columns cannot disagree.
ALTER TABLE orders
    DROP CONSTRAINT IF EXISTS orders_one_source;

ALTER TABLE orders
    ADD CONSTRAINT orders_one_source CHECK (
        (kind = 'package'      AND package_id IS NOT NULL AND quote_id IS NULL) OR
        (kind = 'quote'        AND quote_id   IS NOT NULL AND package_id IS NULL) OR
        (kind = 'wallet_topup' AND package_id IS NULL     AND quote_id IS NULL));

COMMENT ON COLUMN orders.kind IS
    'package: a card from the catalogue. quote: a custom-built package. '
    'wallet_topup: money into a supplier wallet, issuing no card. Distinct '
    'from is_top_up, which means a card absorbing an older card''s balance.';

-- A wallet top-up must be for a positive amount. A zero-value top-up is a
-- payment request for nothing, which would sit in the pending list for ever.
ALTER TABLE orders
    DROP CONSTRAINT IF EXISTS orders_topup_is_positive;

ALTER TABLE orders
    ADD CONSTRAINT orders_topup_is_positive CHECK (
        kind <> 'wallet_topup' OR total_minor > 0);

-- ─── Why a delivery failed ───────────────────────────────────────────────
--
-- ApiDistribution.failureReason is shown to the supplier next to a failed row,
-- because the next action depends entirely on it: a wrong number needs
-- correcting and a gateway outage needs waiting for. Without it the only
-- available message is "failed", and the supplier's only move is to retry
-- something that cannot succeed.

ALTER TABLE distributions
    ADD COLUMN IF NOT EXISTS failure_reason text;

COMMENT ON COLUMN distributions.failure_reason IS
    'Why the send failed, in the supplier''s language. Only set while status '
    'is failed; cleared by a successful resend.';

-- ─── Finding a supplier's stock ──────────────────────────────────────────
--
-- Inventory is not a table. It is the cards a supplier owns that have not been
-- sent to anyone: cards.owner_user_id is the supplier and no distribution row
-- points at the card. distributions already has UNIQUE (card_id), so the
-- anti-join is an index lookup.
--
-- Deliberately not a stock table. A count in one place and cards in another is
-- two truths about the same thing, and the day they disagree a supplier has
-- either sold stock he does not own or is sitting on stock he cannot see.

CREATE INDEX IF NOT EXISTS cards_supplier_stock_idx
    ON cards (owner_user_id, package_id)
    WHERE status = 'unused';

COMMENT ON INDEX cards_supplier_stock_idx IS
    'Supplier inventory, grouped by package. Partial on unused because sold '
    'and expired stock is history, not stock.';

-- ─── Whether a matched contact may be named ──────────────────────────────
--
-- Contact matching answers "is this number a NetLink user", which a supplier
-- needs in order to know whether a voucher will land in an app or only as a
-- text. It must not become a way to turn a phone number into a person's name.
--
-- So the name is returned only if that user has allowed it, and the default is
-- the safe one — the value you get by never thinking about this column is
-- "do not tell people my name".

ALTER TABLE users
    ADD COLUMN IF NOT EXISTS discoverable boolean NOT NULL DEFAULT false;

COMMENT ON COLUMN users.discoverable IS
    'When true, a contact match may return this user''s name. Default false: '
    'matching reveals only that the number is registered.';

COMMIT;
