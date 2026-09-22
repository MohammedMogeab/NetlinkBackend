-- 0002 — people, companies, sites, routers
--
-- IDs are uuid, and the application generates UUIDv7 values. Not 1, 2, 3.
-- Two databases must never be able to create the same id, or we can never
-- split the database later.

BEGIN;

-- ─── Users ───────────────────────────────────────────────────────────────

CREATE TABLE users (
    id            uuid PRIMARY KEY,
    phone_e164    text        NOT NULL UNIQUE,
    phone_hash    bytea       NOT NULL,
    full_name     text        NOT NULL,
    email         text,
    role          text        NOT NULL,
    locale        text        NOT NULL DEFAULT 'ar',
    region        text,
    status        text        NOT NULL DEFAULT 'active',
    password_hash text        NOT NULL,
    created_at    timestamptz NOT NULL DEFAULT now(),
    updated_at    timestamptz NOT NULL DEFAULT now(),

    CONSTRAINT users_role_valid   CHECK (role   IN ('customer','supplier','staff')),
    CONSTRAINT users_status_valid CHECK (status IN ('active','suspended','pending','deleted')),
    CONSTRAINT users_region_valid CHECK (region IS NULL OR region IN ('sanaa','aden')),
    CONSTRAINT users_phone_e164   CHECK (phone_e164 ~ '^\+[1-9][0-9]{7,14}$')
);

-- phone_hash is SHA-256 of the E.164 number. Suppliers match their contacts
-- against this, so a raw address book never reaches the server.
CREATE INDEX users_phone_hash_idx ON users (phone_hash);
CREATE INDEX users_role_idx       ON users (role) WHERE status = 'active';

COMMENT ON COLUMN users.phone_hash IS
    'SHA-256 of phone_e164. Used for contact matching so raw numbers are never uploaded.';

-- ─── Operators — the people who own the routers ──────────────────────────

CREATE TABLE operators (
    id                uuid PRIMARY KEY,
    legal_name        text        NOT NULL,
    contact_user_id   uuid        REFERENCES users(id),
    revenue_share_bps integer     NOT NULL DEFAULT 0,
    status            text        NOT NULL DEFAULT 'pending',
    onboarded_at      timestamptz,
    created_at        timestamptz NOT NULL DEFAULT now(),

    CONSTRAINT operators_status_valid CHECK (status IN ('pending','active','suspended','ended')),
    CONSTRAINT operators_share_range  CHECK (revenue_share_bps BETWEEN 0 AND 10000)
);

COMMENT ON COLUMN operators.revenue_share_bps IS
    'Share of revenue in basis points. 1500 = 15%. An integer, never a float.';

-- ─── Sites — a shop, a cafe, a building ──────────────────────────────────

CREATE TABLE sites (
    id          uuid PRIMARY KEY,
    operator_id uuid        NOT NULL REFERENCES operators(id),
    name        text        NOT NULL,
    city        text        NOT NULL,
    district    text,
    latitude    double precision,
    longitude   double precision,
    status      text        NOT NULL DEFAULT 'active',
    created_at  timestamptz NOT NULL DEFAULT now(),

    CONSTRAINT sites_status_valid CHECK (status IN ('active','suspended','closed'))
);

CREATE INDEX sites_operator_idx ON sites (operator_id);
CREATE INDEX sites_city_idx     ON sites (city) WHERE status = 'active';

-- ─── Routers — one MikroTik ──────────────────────────────────────────────

CREATE TABLE routers (
    id               uuid PRIMARY KEY,
    site_id          uuid        NOT NULL REFERENCES sites(id),
    operator_id      uuid        NOT NULL REFERENCES operators(id),
    name             text        NOT NULL,
    nas_identifier   text        NOT NULL UNIQUE,
    routeros_version text,
    board_model      text,
    status           text        NOT NULL DEFAULT 'enrolling',
    last_seen_at     timestamptz,
    created_at       timestamptz NOT NULL DEFAULT now(),

    CONSTRAINT routers_status_valid
        CHECK (status IN ('enrolling','live','suspended','offline','removed'))
);

CREATE INDEX routers_operator_idx ON routers (operator_id);
CREATE INDEX routers_site_idx     ON routers (site_id);
CREATE INDEX routers_live_idx     ON routers (status) WHERE status = 'live';

COMMENT ON COLUMN routers.nas_identifier IS
    'What the router puts in NAS-Identifier. This is how a session is credited '
    'to the right operator. If it is wrong, the money goes to the wrong person.';

COMMENT ON COLUMN routers.status IS
    'A router only becomes live after every check passes, including the '
    'walled garden test. Green means verified, not asserted.';

-- operator_id is carried on routers (and later on sessions and usage) even
-- though it could be reached through site_id. It is denormalised on purpose:
-- it is the column we would one day split the database by, and adding it to a
-- table with 500 million rows later would take hours and lock the system.

COMMIT;
