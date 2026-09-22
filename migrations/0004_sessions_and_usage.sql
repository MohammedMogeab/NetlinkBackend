-- 0004 — leases, sessions, usage
--
-- The lease is the replacement for Simultaneous-Use. It is one row per card,
-- so exclusivity is enforced by the primary key rather than by hoping the
-- accounting table is clean.
--
-- The important part is expires_at. A lease left behind by a router that lost
-- power releases itself. Today that customer is locked out of a card they
-- paid for, with no timeout and no way for an operator to unlock it.

BEGIN;

-- ─── Lease — one card, one holder ────────────────────────────────────────

CREATE TABLE card_leases (
    card_id           uuid PRIMARY KEY REFERENCES cards(id),
    router_id         uuid        NOT NULL REFERENCES routers(id),
    operator_id       uuid        NOT NULL REFERENCES operators(id),

    fencing_token     bigint      NOT NULL,
    allowance_bytes   bigint,
    allowance_seconds bigint,

    granted_at        timestamptz NOT NULL DEFAULT now(),
    expires_at        timestamptz NOT NULL,

    CONSTRAINT lease_expiry_after_grant CHECK (expires_at > granted_at)
);

CREATE INDEX card_leases_expiry_idx ON card_leases (expires_at);
CREATE INDEX card_leases_router_idx ON card_leases (router_id);

COMMENT ON TABLE card_leases IS
    'One row per card in use. The primary key makes two holders impossible. '
    'expires_at is what heals a session left behind by a dead router.';

COMMENT ON COLUMN card_leases.fencing_token IS
    'Increases every time the lease is granted. A late message from an older '
    'holder carries an older token and is ignored.';

-- ─── Sessions ────────────────────────────────────────────────────────────

CREATE TABLE sessions (
    id               uuid PRIMARY KEY,
    card_id          uuid        NOT NULL REFERENCES cards(id),
    router_id        uuid        NOT NULL REFERENCES routers(id),
    operator_id      uuid        NOT NULL REFERENCES operators(id),

    acct_session_id  text        NOT NULL,
    framed_ip        inet,
    nas_port_id      text,

    started_at       timestamptz NOT NULL,
    last_seen_at     timestamptz NOT NULL,
    ended_at         timestamptz,

    input_bytes      bigint      NOT NULL DEFAULT 0,
    output_bytes     bigint      NOT NULL DEFAULT 0,
    duration_seconds bigint      NOT NULL DEFAULT 0,
    terminate_cause  text,

    -- A router repeats accounting packets. Without this, a repeat would
    -- create a second session and charge the customer twice.
    CONSTRAINT sessions_unique_per_router UNIQUE (router_id, acct_session_id),

    CONSTRAINT sessions_bytes_not_negative
        CHECK (input_bytes >= 0 AND output_bytes >= 0 AND duration_seconds >= 0)
);

CREATE INDEX sessions_card_idx  ON sessions (card_id, started_at DESC);
CREATE INDEX sessions_open_idx  ON sessions (last_seen_at) WHERE ended_at IS NULL;
CREATE INDEX sessions_router_idx ON sessions (router_id, started_at DESC);

COMMENT ON INDEX sessions_open_idx IS
    'Used by the reaper: any open session with no update for 3 interim '
    'intervals is closed and its lease released.';

-- ─── Usage over time ─────────────────────────────────────────────────────
--
-- NOT one row per interim update. The Go service keeps the numbers in memory
-- and writes one row per session every 15 minutes.
--
-- At 50,000 people online:
--   one row per minute    → 72,000,000 rows a day
--   one row per 15 min    →  4,800,000 rows a day
--
-- Then TimescaleDB compresses the old ones by about 10 times again.

CREATE TABLE usage_events (
    time            timestamptz NOT NULL,
    card_id         uuid        NOT NULL,
    router_id       uuid        NOT NULL,
    operator_id     uuid        NOT NULL,
    session_id      uuid        NOT NULL,

    delta_in_bytes  bigint      NOT NULL,
    delta_out_bytes bigint      NOT NULL,
    delta_seconds   bigint      NOT NULL,

    CONSTRAINT usage_deltas_not_negative
        CHECK (delta_in_bytes >= 0 AND delta_out_bytes >= 0 AND delta_seconds >= 0)
);

-- Split the table by week. Old weeks can be compressed or dropped whole,
-- which is instant, instead of deleting rows, which is not.
SELECT create_hypertable('usage_events', 'time', chunk_time_interval => INTERVAL '7 days');

CREATE INDEX usage_events_card_idx     ON usage_events (card_id, time DESC);
CREATE INDEX usage_events_operator_idx ON usage_events (operator_id, time DESC);

-- ─── Pre-calculated totals ───────────────────────────────────────────────
--
-- These are kept up to date as the data arrives. An operator opening his
-- dashboard reads a few hundred small rows instead of scanning millions.
-- This is the answer to "reports compete with logins for the same disk".

CREATE MATERIALIZED VIEW usage_hourly_by_router
WITH (timescaledb.continuous) AS
SELECT
    time_bucket(INTERVAL '1 hour', time) AS hour,
    router_id,
    operator_id,
    sum(delta_in_bytes)  AS in_bytes,
    sum(delta_out_bytes) AS out_bytes,
    sum(delta_seconds)   AS seconds,
    count(DISTINCT card_id) AS cards
FROM usage_events
GROUP BY hour, router_id, operator_id
WITH NO DATA;

SELECT add_continuous_aggregate_policy('usage_hourly_by_router',
    start_offset => INTERVAL '3 days',
    end_offset   => INTERVAL '1 hour',
    schedule_interval => INTERVAL '30 minutes');

-- Compress anything older than 30 days. Usually about 90% smaller.
ALTER TABLE usage_events SET (
    timescaledb.compress,
    timescaledb.compress_segmentby = 'router_id',
    timescaledb.compress_orderby   = 'time DESC'
);

SELECT add_compression_policy('usage_events', INTERVAL '30 days');

-- Detail older than a year is dropped. The hourly totals above stay, and
-- they are what revenue share actually needs. Nobody asks what a customer
-- did on a Tuesday two years ago. They do ask what a router earned last March.
SELECT add_retention_policy('usage_events', INTERVAL '365 days');

COMMIT;
