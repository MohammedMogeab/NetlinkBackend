-- 0013 — usage that cannot be charged to anybody
--
-- Two paths through the accounting code threw real usage away.
--
-- ─── The lost Start packet ──────────────────────────────────────────────
--
-- RADIUS is UDP. When the Accounting-Start is lost — normal on the links these
-- routers sit behind — no session row is created. Every interim update after it
-- then found nothing, logged "usage for an unknown session; charging from zero"
-- and returned without charging anything at all.
--
-- The comment above that line said "Treat what arrived as the whole session
-- rather than throwing the usage away." The code threw it away. The comment
-- described something that was never written.
--
-- The customer browsed until Session-Timeout, up to four hours, and their
-- balance never moved. That is fixed in Go: the session is now opened from the
-- interim packet and the counters that arrived are charged as the whole
-- session.
--
-- ─── The card we cannot find ────────────────────────────────────────────
--
-- Sometimes there is no card to charge. Accounting arrives for a code that does
-- not resolve — our records and the router disagree, or the router formats
-- User-Name differently in accounting than in authentication, which is a real
-- and silent difference between RouterOS versions.
--
-- Nothing can be billed for that. But it still costs money: we buy bandwidth
-- from operators per GB, the operator invoices us from their own counters, and
-- these bytes are on their invoice whether or not we could attribute them.
--
-- So this table. Every byte served that we could not charge to a card, with the
-- router that served it, so that:
--
--   * it stops being an INFO line nobody reads
--   * month-end reconciliation can explain a gap between our numbers and an
--     operator's without guessing
--   * a router that formats User-Name unexpectedly shows up as rows here
--     instead of as quietly missing revenue
--
-- This table should be empty. Rows in it are the alarm.
--
-- ─── Why not a hypertable ───────────────────────────────────────────────
--
-- usage_events is one because it is the fastest growing table in the system.
-- This one should never grow at all. Partitioning an empty table buys nothing
-- and costs a chunk per week forever. If it does grow, the answer is to fix
-- what is filling it, not to compress it.

BEGIN;

CREATE TABLE IF NOT EXISTS unattributed_usage (
    id               uuid PRIMARY KEY,
    router_id        uuid        NOT NULL REFERENCES routers(id),
    operator_id      uuid        NOT NULL REFERENCES operators(id),
    acct_session_id  text        NOT NULL,

    -- The keyed lookup hash of what the router sent as User-Name, never the
    -- code itself. Storing the code here would undo the whole point of
    -- code_lookup and code_mac on cards, which exist so a database copy does
    -- not hand over working credentials.
    --
    -- It is still useful: if the card turns up later, this joins to
    -- cards.code_lookup and the usage can be explained.
    code_lookup      bytea,

    input_bytes      bigint      NOT NULL DEFAULT 0,
    output_bytes     bigint      NOT NULL DEFAULT 0,
    duration_seconds bigint      NOT NULL DEFAULT 0,

    -- How many packets arrived for this session. One is a lost Start. Dozens
    -- means somebody used a lot of data we never charged for.
    updates          integer     NOT NULL DEFAULT 1,

    first_seen_at    timestamptz NOT NULL,
    last_seen_at     timestamptz NOT NULL,

    -- A router repeats accounting packets, so the same unchargeable session
    -- must collapse to one row rather than one row per packet.
    CONSTRAINT unattributed_unique_per_router UNIQUE (router_id, acct_session_id),

    CONSTRAINT unattributed_not_negative
        CHECK (input_bytes >= 0 AND output_bytes >= 0 AND duration_seconds >= 0)
);

CREATE INDEX IF NOT EXISTS unattributed_usage_router_idx
    ON unattributed_usage (router_id, last_seen_at DESC);

CREATE INDEX IF NOT EXISTS unattributed_usage_operator_idx
    ON unattributed_usage (operator_id, last_seen_at DESC);

CREATE INDEX IF NOT EXISTS unattributed_usage_lookup_idx
    ON unattributed_usage (code_lookup) WHERE code_lookup IS NOT NULL;

COMMENT ON TABLE unattributed_usage IS
    'Bandwidth served that could not be charged to any card. We still pay the '
    'operator for it, so this is money out with no money in. Should be empty; '
    'rows are the alarm, and the monthly total is what explains a gap between '
    'our byte counts and an operator invoice.';

COMMENT ON COLUMN unattributed_usage.input_bytes IS
    'Absolute counters as last reported, not a running sum. RADIUS counters are '
    'cumulative per session, so the newest packet already holds the total.';

COMMIT;
