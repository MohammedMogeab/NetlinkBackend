-- 0005 — orders, payments, wallets, distributions
--
-- Money is a whole number of minor units plus a currency code. Never a float.
-- Every wallet movement is a row that is never changed and never deleted.

BEGIN;

CREATE TABLE orders (
    id               uuid PRIMARY KEY,
    user_id          uuid        NOT NULL REFERENCES users(id),
    status           text        NOT NULL DEFAULT 'pending',

    package_id       uuid REFERENCES packages(id),
    quote_id         uuid,
    quantity         integer     NOT NULL DEFAULT 1,

    unit_price_minor bigint      NOT NULL,
    total_minor      bigint      NOT NULL,
    currency         text        NOT NULL DEFAULT 'YER',

    payment_method   text        NOT NULL,
    is_top_up        boolean     NOT NULL DEFAULT false,
    recipient        jsonb,

    failure_code     text,
    created_at       timestamptz NOT NULL DEFAULT now(),
    updated_at       timestamptz NOT NULL DEFAULT now(),

    CONSTRAINT orders_status_valid CHECK (status IN (
        'pending','awaitingPayment','paid','fulfilled',
        'failed','cancelled','refunded')),
    CONSTRAINT orders_quantity_positive CHECK (quantity > 0),
    CONSTRAINT orders_amounts_not_negative
        CHECK (unit_price_minor >= 0 AND total_minor >= 0),

    -- Exactly one of package or quote, never both, never neither.
    CONSTRAINT orders_one_source CHECK (
        (package_id IS NOT NULL AND quote_id IS NULL) OR
        (package_id IS NULL AND quote_id IS NOT NULL))
);

CREATE INDEX orders_user_idx    ON orders (user_id, created_at DESC);
CREATE INDEX orders_pending_idx ON orders (updated_at)
    WHERE status IN ('pending','awaitingPayment','paid');

COMMENT ON INDEX orders_pending_idx IS
    'Used to find stuck orders. A customer who paid and got no card cannot '
    'recover on their own, so we have to find them.';

CREATE TABLE payments (
    id           uuid PRIMARY KEY,
    order_id     uuid        NOT NULL REFERENCES orders(id),
    provider     text        NOT NULL,
    provider_ref text,
    status       text        NOT NULL,
    amount_minor bigint      NOT NULL,
    raw          jsonb,
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX payments_order_idx ON payments (order_id);
CREATE UNIQUE INDEX payments_provider_ref_idx ON payments (provider, provider_ref)
    WHERE provider_ref IS NOT NULL;

COMMENT ON COLUMN payments.raw IS
    'Whatever the provider sent. Every provider has a different shape and '
    'changes it without telling anyone, so it goes in jsonb.';

-- ─── Supplier wallet ─────────────────────────────────────────────────────

CREATE TABLE wallets (
    id            uuid PRIMARY KEY,
    user_id       uuid        NOT NULL UNIQUE REFERENCES users(id),
    balance_minor bigint      NOT NULL DEFAULT 0,
    currency      text        NOT NULL DEFAULT 'YER',
    version       bigint      NOT NULL DEFAULT 0,
    updated_at    timestamptz NOT NULL DEFAULT now(),

    -- No credit line in v1. A supplier can never owe NetLink money.
    CONSTRAINT wallets_never_negative CHECK (balance_minor >= 0)
);

CREATE TABLE wallet_entries (
    id                  uuid PRIMARY KEY,
    wallet_id           uuid        NOT NULL REFERENCES wallets(id),
    delta_minor         bigint      NOT NULL,
    balance_after_minor bigint      NOT NULL,
    reason              text        NOT NULL,
    ref_type            text,
    ref_id              uuid,
    created_at          timestamptz NOT NULL DEFAULT now(),

    CONSTRAINT wallet_entries_balance_not_negative
        CHECK (balance_after_minor >= 0)
);

CREATE INDEX wallet_entries_wallet_idx ON wallet_entries (wallet_id, created_at DESC);

COMMENT ON TABLE wallet_entries IS
    'Append only. balance_minor on wallets is the same information added up. '
    'A nightly job proves the two agree.';

-- ─── Distributions — a supplier sending a voucher ────────────────────────

CREATE TABLE distributions (
    id               uuid PRIMARY KEY,
    batch_id         uuid        NOT NULL,
    supplier_user_id uuid        NOT NULL REFERENCES users(id),
    card_id          uuid        NOT NULL REFERENCES cards(id),

    recipient_phone  text        NOT NULL,
    recipient_name   text,
    channel          text        NOT NULL,
    status           text        NOT NULL DEFAULT 'queued',

    cost_minor       bigint      NOT NULL,
    retail_minor     bigint      NOT NULL,

    sent_at          timestamptz,
    delivered_at     timestamptz,
    redeemed_at      timestamptz,
    created_at       timestamptz NOT NULL DEFAULT now(),

    CONSTRAINT distributions_channel_valid CHECK (channel IN ('sms','whatsapp')),
    CONSTRAINT distributions_status_valid
        CHECK (status IN ('queued','sent','delivered','failed','redeemed')),

    -- A voucher goes to exactly one person. Never two.
    CONSTRAINT distributions_one_card UNIQUE (card_id)
);

CREATE INDEX distributions_supplier_idx ON distributions (supplier_user_id, created_at DESC);
CREATE INDEX distributions_batch_idx    ON distributions (batch_id);

COMMIT;
