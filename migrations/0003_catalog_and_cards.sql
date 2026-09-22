-- 0003 — packages, cards, entitlement, balance
--
-- Two rules are written into the shape of these tables:
--
--   1. NULL means unlimited. Zero means zero.
--      Today data_limit_bytes = 0 is read as "no data left", which is why the
--      monthly unlimited package does not work. A nullable column ends that.
--
--   2. Entitlement is a list of rows, not one number.
--      A top-up adds a row. The total grows by itself. There is nowhere to
--      put a top-up in the current single-package-per-card design.

BEGIN;

-- ─── Packages ────────────────────────────────────────────────────────────

CREATE TABLE packages (
    id                 uuid PRIMARY KEY,
    name               jsonb       NOT NULL,   -- {"ar": "...", "en": "..."}
    price_minor        bigint      NOT NULL,
    currency           text        NOT NULL DEFAULT 'YER',
    region             text,

    data_limit_bytes   bigint,                 -- NULL = unlimited
    time_limit_seconds bigint,                 -- NULL = unlimited
    validity_seconds   bigint      NOT NULL,

    upload_bps         bigint      NOT NULL,
    download_bps       bigint      NOT NULL,

    -- Session rules. Every package decides its own.
    --
    -- session_timeout_seconds is how long before the customer has to type
    -- the code again. His balance is not touched by it.
    --
    -- It is a safety net for one situation only: the tunnel breaks and the
    -- router keeps serving while we can neither see nor reach it. So the
    -- right value depends on what the router can enforce on its own:
    --
    --   limited data  -> the router holds Mikrotik-Total-Limit and enforces
    --                    it itself, so exposure is near zero. 12 hours.
    --   unlimited     -> the router has nothing to enforce. This is the only
    --                    control we have left. 1 to 2 hours.
    --
    -- NULL means use the server default.
    session_timeout_seconds bigint,

    -- Closes a session that stops passing traffic.
    --
    -- This matters most on time-based packages. Without it, a customer who
    -- walks away from the cafe leaves the session open and his 10 hours
    -- keep draining for nothing.
    --
    -- NULL means no idle timeout.
    idle_timeout_seconds    bigint,

    is_active          boolean     NOT NULL DEFAULT true,
    badge              text,
    icon_type          text,
    sort_order         integer     NOT NULL DEFAULT 0,
    created_at         timestamptz NOT NULL DEFAULT now(),

    -- A limit is either absent (unlimited) or a real positive number.
    -- Zero is never a valid limit, so it can never be mistaken for one.
    CONSTRAINT packages_data_positive
        CHECK (data_limit_bytes IS NULL OR data_limit_bytes > 0),
    CONSTRAINT packages_time_positive
        CHECK (time_limit_seconds IS NULL OR time_limit_seconds > 0),
    CONSTRAINT packages_validity_positive
        CHECK (validity_seconds > 0),
    CONSTRAINT packages_price_not_negative
        CHECK (price_minor >= 0),
    CONSTRAINT packages_region_valid
        CHECK (region IS NULL OR region IN ('sanaa','aden')),
    CONSTRAINT packages_session_timeout_positive
        CHECK (session_timeout_seconds IS NULL OR session_timeout_seconds > 0),
    CONSTRAINT packages_idle_timeout_positive
        CHECK (idle_timeout_seconds IS NULL OR idle_timeout_seconds > 0)
);

CREATE INDEX packages_active_idx ON packages (sort_order) WHERE is_active;

COMMENT ON COLUMN packages.price_minor IS
    'Whole number in minor units. 150000 = 1500.00 YER. Never a float.';

COMMENT ON COLUMN packages.time_limit_seconds IS
    'Cumulative connected time. This is NOT validity. A package can allow '
    '10 hours of connection spread over 30 days; either can run out first.';

-- ─── Cards — the customer''s code ────────────────────────────────────────

CREATE TABLE cards (
    id                  uuid PRIMARY KEY,
    owner_user_id       uuid REFERENCES users(id),
    operator_id         uuid REFERENCES operators(id),

    -- The code itself is NOT stored. code_mac is an HMAC made with a key kept
    -- outside the database. Someone who copies this table gets nothing,
    -- because they do not have the key.
    code_mac            bytea       NOT NULL,
    code_lookup         bytea       NOT NULL UNIQUE,
    vanity_part         text,
    realm               text        NOT NULL DEFAULT 'nl',

    status              text        NOT NULL DEFAULT 'unused',
    expire_reason       text,

    -- Both NULL while unused. Validity starts at the first successful login,
    -- not at purchase, so an unused voucher loses no days.
    activated_at        timestamptz,
    expires_at          timestamptz,

    -- The package this card was first issued from. Kept for reporting, and
    -- so that is_active can act as an emergency stop.
    --
    -- Note what this does NOT mean. Withdrawing a package from sale must not
    -- stop cards that were already bought — the customer paid. is_active is
    -- for the case where a package was sold on wrong terms (mispriced, or a
    -- bug granted unlimited) and every card from it has to stop now.
    package_id          uuid REFERENCES packages(id),

    replaced_by_card_id uuid REFERENCES cards(id),
    replaces_card_id    uuid REFERENCES cards(id),
    issued_by_order_id  uuid,
    created_at          timestamptz NOT NULL DEFAULT now(),

    CONSTRAINT cards_status_valid
        CHECK (status IN ('unused','active','expired','disabled','replaced')),
    CONSTRAINT cards_expire_reason_valid
        CHECK (expire_reason IS NULL OR expire_reason IN ('data','time','validity')),

    -- A reason only makes sense on an expired card.
    CONSTRAINT cards_reason_only_when_expired
        CHECK (expire_reason IS NULL OR status = 'expired'),

    -- An unused card has not started its clock.
    CONSTRAINT cards_unused_has_no_dates
        CHECK (status <> 'unused' OR (activated_at IS NULL AND expires_at IS NULL)),

    -- A replaced card must point at the card that took its balance.
    CONSTRAINT cards_replaced_points_forward
        CHECK (status <> 'replaced' OR replaced_by_card_id IS NOT NULL)
);

CREATE INDEX cards_owner_idx  ON cards (owner_user_id);
CREATE INDEX cards_active_idx ON cards (owner_user_id) WHERE status = 'active';
CREATE INDEX cards_expiry_idx ON cards (expires_at)
    WHERE status = 'active' AND expires_at IS NOT NULL;

COMMENT ON COLUMN cards.code_lookup IS
    'A second, shorter keyed hash used only to find the row. The real check '
    'is against code_mac. Both need the key, which lives outside the database.';

COMMENT ON COLUMN cards.status IS
    'replaced is ours, not RADIUS''. A card enters it when the customer tops '
    'up: the balance moved to a new code. It must be refused at login just '
    'like expired, but it is not an expiry.';

-- ─── Entitlement — append only ───────────────────────────────────────────
--
-- Every grant of data, time or validity. A purchase writes one row. A top-up
-- writes another. Nothing is ever changed or deleted, so any dispute can be
-- answered by reading the rows.

CREATE TABLE card_entitlements (
    id               uuid PRIMARY KEY,
    card_id          uuid        NOT NULL REFERENCES cards(id),
    source_order_id  uuid,
    granted_at       timestamptz NOT NULL DEFAULT now(),

    data_bytes       bigint,      -- NULL = unlimited
    time_seconds     bigint,      -- NULL = unlimited
    validity_seconds bigint,

    note             text,

    CONSTRAINT entitlement_data_positive
        CHECK (data_bytes IS NULL OR data_bytes > 0),
    CONSTRAINT entitlement_time_positive
        CHECK (time_seconds IS NULL OR time_seconds > 0)
);

CREATE INDEX card_entitlements_card_idx ON card_entitlements (card_id, granted_at);

COMMENT ON TABLE card_entitlements IS
    'Append only. A top-up is another row. Unlimited (NULL) plus anything is '
    'still unlimited. This is what the single package_id column could not do.';

-- ─── Balance — the same thing, already added up ──────────────────────────
--
-- Written in the SAME transaction as the entitlement row or the usage row.
-- Login reads one row from here instead of adding up the whole history.
--
-- A job every night checks that this agrees with the rows above, and alerts
-- if it does not.

CREATE TABLE card_balances (
    card_id       uuid PRIMARY KEY REFERENCES cards(id),

    data_entitled bigint,                      -- NULL = unlimited
    data_used     bigint      NOT NULL DEFAULT 0,
    time_entitled bigint,                      -- NULL = unlimited
    time_used     bigint      NOT NULL DEFAULT 0,

    expires_at    timestamptz,

    -- Copied from the package when the card is issued, and replaced on a
    -- top-up by the new package's values. Kept here so the login query
    -- reads one row and never has to join back to packages.
    upload_bps              bigint NOT NULL,
    download_bps            bigint NOT NULL,
    session_timeout_seconds bigint,
    idle_timeout_seconds    bigint,

    version       bigint      NOT NULL DEFAULT 0,
    updated_at    timestamptz NOT NULL DEFAULT now(),

    CONSTRAINT balance_used_not_negative
        CHECK (data_used >= 0 AND time_used >= 0)
);

COMMENT ON TABLE card_balances IS
    'The totals, ready to read. This replaces SUM(radacct) on every single '
    'login, which is an aggregate scan over the fastest-growing table in the '
    'system and does not slow down gracefully.';

COMMIT;
