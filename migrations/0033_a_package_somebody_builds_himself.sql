-- A package the customer builds himself, and the price we promised him.
--
-- ─── Why this table exists ───────────────────────────────────────────────
--
-- CustomPackageScreen has been finished in the app for months: a slider from
-- 1 to 100 GB, a duration, a code the customer picks. It has never worked.
-- It calls POST /v1/packages/quote, which has never existed, and the phone
-- showed "something happened, try again" to everyone who dragged the slider.
--
-- orders has carried quote_id since 0005, and orders_one_source has required
-- exactly one of package_id or quote_id since then too. The column was right;
-- there was simply nothing on the other end of it. This is that end.
--
-- ─── Why a quote is stored and not signed ────────────────────────────────
--
-- A signed token would avoid the table, and would also mean a price the
-- server can no longer see. Support cannot answer "what was I quoted?" from
-- a signature, a quote nobody can list cannot be audited, and a price that
-- turned out to be wrong cannot be found again to see who got it. The row is
-- the record of a promise, so it is kept like one.

CREATE TABLE package_quotes (
    id         uuid PRIMARY KEY,
    user_id    uuid        NOT NULL REFERENCES users(id),

    -- What was asked for.
    data_bytes       bigint  NOT NULL,
    validity_seconds bigint  NOT NULL,
    quantity         integer NOT NULL DEFAULT 1,

    -- The code the customer typed, without the realm. NULL when he did not
    -- pick one and will take whatever he is given.
    desired_code text,

    -- What the SERVER decided. The phone never sends a price and is never
    -- believed about one; these are read back at checkout instead.
    unit_price_minor bigint NOT NULL,
    total_minor      bigint NOT NULL,
    currency         text   NOT NULL DEFAULT 'YER',

    -- What it cost us to promise, at the standard rate in force when the
    -- quote was made. Kept so that a quote honoured after a rate change can
    -- be told apart from one priced under the new rate.
    cost_minor bigint,

    -- Carried from the quote to the card, so the speeds a customer was shown
    -- are the speeds he gets.
    upload_bps   bigint NOT NULL,
    download_bps bigint NOT NULL,

    created_at timestamptz NOT NULL DEFAULT now(),

    -- Short on purpose. A quote is a promise at a price, and the rate behind
    -- it moves; an hour-old promise is one we may no longer be able to keep.
    expires_at timestamptz NOT NULL,

    -- Set when an order is placed against it. A quote buys one card, once:
    -- without this, the same quote could be replayed into any number of
    -- orders at a price that was only ever promised for one.
    consumed_by_order_id uuid REFERENCES orders(id),
    consumed_at          timestamptz,

    CONSTRAINT quotes_data_positive     CHECK (data_bytes > 0),
    CONSTRAINT quotes_validity_positive CHECK (validity_seconds > 0),
    CONSTRAINT quotes_quantity_positive CHECK (quantity > 0),
    CONSTRAINT quotes_amounts_positive
        CHECK (unit_price_minor > 0 AND total_minor > 0),
    CONSTRAINT quotes_expiry_after_creation CHECK (expires_at > created_at),

    -- Consumed means both, or neither. A row that names an order but no time,
    -- or a time but no order, is a half-written consumption and would let the
    -- careless reader of either column reach the wrong answer.
    CONSTRAINT quotes_consumed_together CHECK (
        (consumed_by_order_id IS NULL     AND consumed_at IS NULL) OR
        (consumed_by_order_id IS NOT NULL AND consumed_at IS NOT NULL))
);

-- Reading a quote at checkout is by id; this covers "what has this customer
-- been quoted lately", which is the question support will actually ask.
CREATE INDEX package_quotes_user_idx
    ON package_quotes (user_id, created_at DESC);

-- One order per quote, enforced rather than trusted.
CREATE UNIQUE INDEX package_quotes_one_order_idx
    ON package_quotes (consumed_by_order_id)
    WHERE consumed_by_order_id IS NOT NULL;

COMMENT ON TABLE package_quotes IS
    'A price promised to one customer for a package he specified, good until '
    'expires_at and spendable once.';

-- ─── The package every custom card points at ─────────────────────────────
--
-- cards.package_id is how a card says what was bought, and it is what both
-- the finance screen and "stop selling this" read. A custom card has no
-- package in the catalogue, and the alternatives were worse: a package row
-- per purchase fills the catalogue with thousands of one-customer rows, and
-- a NULL package_id makes every reader of that column handle a case that
-- exists for one kind of card.
--
-- So custom cards share one row, is_active false so it never reaches the
-- catalogue. Its limits are placeholders — the real ones come from the quote,
-- through the grant, the same way they do for a package. Its SPEEDS are not
-- placeholders: they are what a custom card runs at, and editing them here is
-- how that is changed.
INSERT INTO packages (
    id, name, price_minor, currency,
    data_limit_bytes, time_limit_seconds, validity_seconds,
    upload_bps, download_bps,
    is_active, icon_type, sort_order
) VALUES (
    '11111111-1111-4111-8111-111111111111',
    '{"ar": "باقة مخصصة", "en": "Custom package"}'::jsonb,
    0, 'YER',
    NULL, NULL, 86400,
    2000000, 4000000,
    false, 'power', 9999
);

COMMENT ON COLUMN package_quotes.cost_minor IS
    'What this promise cost us at the standard rate when it was made.';
