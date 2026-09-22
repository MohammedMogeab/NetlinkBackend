-- 0006 — router settings, audit, idempotency, jobs
--
-- Router settings are rows here, not files on a server. This is what ends the
-- class of problem where one script is commented "Router 3", names the client
-- "mikrotik_client_4", and assigns 10.77.0.6 while the report says Router 3
-- is 10.77.0.5.

BEGIN;

-- ─── RADIUS clients ──────────────────────────────────────────────────────

CREATE TABLE radius_clients (
    router_id  uuid PRIMARY KEY REFERENCES routers(id),
    secret_ref text        NOT NULL,
    rotated_at timestamptz NOT NULL DEFAULT now(),
    created_at timestamptz NOT NULL DEFAULT now()
);

COMMENT ON COLUMN radius_clients.secret_ref IS
    'A name, not the secret. The real value lives in SOPS. Each router has a '
    'different 32-byte secret, so one stolen router is not all of them.';

-- ─── WireGuard peers ─────────────────────────────────────────────────────

CREATE TABLE wg_peers (
    router_id         uuid PRIMARY KEY REFERENCES routers(id),
    public_key        text        NOT NULL UNIQUE,
    preshared_key_ref text        NOT NULL,
    allowed_ip        cidr        NOT NULL UNIQUE,
    last_handshake_at timestamptz,
    created_at        timestamptz NOT NULL DEFAULT now(),

    -- One address per router, /32 only. A router can never claim a range and
    -- pretend to be another router.
    CONSTRAINT wg_peers_single_address CHECK (masklen(allowed_ip) = 32)
);

COMMENT ON COLUMN wg_peers.public_key IS
    'Only the public key. The private key is generated on the router during '
    'enrolment and never leaves it.';

-- Addresses that have been released. They wait before being given out again,
-- because an old peer holding the same address causes confusing failures.
CREATE TABLE wg_address_quarantine (
    address     cidr PRIMARY KEY,
    released_at timestamptz NOT NULL DEFAULT now(),
    reusable_at timestamptz NOT NULL
);

-- ─── Every change ever sent to a router ──────────────────────────────────

CREATE TABLE config_revisions (
    id         uuid PRIMARY KEY,
    router_id  uuid        NOT NULL REFERENCES routers(id),
    revision   integer     NOT NULL,
    config     text        NOT NULL,
    diff       text,
    applied_at timestamptz NOT NULL DEFAULT now(),
    applied_by uuid REFERENCES users(id),
    result     text        NOT NULL,
    error      text,

    CONSTRAINT config_revisions_result_valid
        CHECK (result IN ('applied','failed','rolled_back','dry_run')),
    CONSTRAINT config_revisions_unique UNIQUE (router_id, revision)
);

CREATE INDEX config_revisions_router_idx ON config_revisions (router_id, revision DESC);

-- ─── Walled garden checks ────────────────────────────────────────────────
--
-- The PRD names walled garden allowlisting as the number one launch risk. It
-- stays a risk while it is a human checklist. These rows make it a number.

CREATE TABLE garden_checks (
    id         uuid PRIMARY KEY,
    router_id  uuid        NOT NULL REFERENCES routers(id),
    checked_at timestamptz NOT NULL DEFAULT now(),
    passed     boolean     NOT NULL,
    results    jsonb       NOT NULL,
    failed_count integer   NOT NULL DEFAULT 0
);

CREATE INDEX garden_checks_router_idx ON garden_checks (router_id, checked_at DESC);
CREATE INDEX garden_checks_failing_idx ON garden_checks (router_id)
    WHERE NOT passed;

COMMENT ON TABLE garden_checks IS
    'Result of connecting like a real customer with no data and trying every '
    'address from API.md section 11. A router that fails cannot go live.';

-- ─── Audit — who did what ────────────────────────────────────────────────

CREATE TABLE audit_log (
    id          uuid PRIMARY KEY,
    actor_id    uuid,
    actor_type  text        NOT NULL,
    action      text        NOT NULL,
    target_type text,
    target_id   uuid,
    before      jsonb,
    after       jsonb,
    reason      text,
    at          timestamptz NOT NULL DEFAULT now(),

    -- Each row carries the hash of the one before it. Removing or changing a
    -- row breaks the chain, and a nightly job notices.
    prev_hash   bytea,
    hash        bytea       NOT NULL
);

CREATE INDEX audit_log_actor_idx  ON audit_log (actor_id, at DESC);
CREATE INDEX audit_log_target_idx ON audit_log (target_type, target_id, at DESC);
CREATE INDEX audit_log_at_idx     ON audit_log (at DESC);

-- ─── Idempotency — no double charge ──────────────────────────────────────

CREATE TABLE idempotency_keys (
    user_id         uuid        NOT NULL,
    key             text        NOT NULL,
    endpoint        text        NOT NULL,
    request_hash    bytea       NOT NULL,
    response_status integer,
    response_body   jsonb,
    created_at      timestamptz NOT NULL DEFAULT now(),

    -- Scoped to the user on purpose. A key from one user must never return
    -- another user's stored answer.
    PRIMARY KEY (user_id, key)
);

CREATE INDEX idempotency_cleanup_idx ON idempotency_keys (created_at);

COMMENT ON TABLE idempotency_keys IS
    'Yemeni mobile data drops mid-request routinely and the client retries. '
    'Without this, one tap charges the customer twice.';

-- ─── Jobs — PostgreSQL is our queue ──────────────────────────────────────
--
-- No Kafka, no NATS, no Redis. At a few dozen jobs a second this is enough,
-- and a job commits in the SAME transaction as the change that created it,
-- which a separate message bus cannot do.

CREATE TABLE jobs (
    id          uuid PRIMARY KEY,
    kind        text        NOT NULL,
    payload     jsonb       NOT NULL,
    run_after   timestamptz NOT NULL DEFAULT now(),
    attempts    integer     NOT NULL DEFAULT 0,
    max_attempts integer    NOT NULL DEFAULT 10,
    locked_by   text,
    locked_at   timestamptz,
    finished_at timestamptz,
    error       text,
    created_at  timestamptz NOT NULL DEFAULT now()
);

-- Workers take jobs with SELECT ... FOR UPDATE SKIP LOCKED, so many workers
-- can run without ever taking the same job.
CREATE INDEX jobs_ready_idx ON jobs (run_after)
    WHERE finished_at IS NULL AND locked_by IS NULL;

CREATE INDEX jobs_stuck_idx ON jobs (locked_at)
    WHERE finished_at IS NULL AND locked_by IS NOT NULL;

COMMIT;
