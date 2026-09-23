-- 0007 — sessions, refresh tokens, OTP
--
-- API.md section 3: short-lived access tokens, long-lived refresh tokens,
-- and the refresh token is rotated on every use.
--
-- Section 12.4 adds the part that matters: if a token that has already been
-- rotated is presented again, treat it as theft and revoke the whole family.
--
-- Why a family. Rotation alone does not detect theft. If an attacker steals
-- a refresh token and uses it first, the real customer's next refresh fails
-- and they simply sign in again — the attacker keeps a working session and
-- nobody notices. Tracking the chain means the second use of any link
-- invalidates every token descended from the same original sign-in.

BEGIN;

-- ─── Devices ─────────────────────────────────────────────────────────────

CREATE TABLE devices (
    id              uuid PRIMARY KEY,
    user_id         uuid        NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    installation_id text        NOT NULL,
    name            text,
    platform        text,
    os_version      text,
    app_version     text,
    push_token      text,
    last_active_at  timestamptz NOT NULL DEFAULT now(),
    created_at      timestamptz NOT NULL DEFAULT now(),

    -- One row per installation per user, so a reinstall does not pile up
    -- entries in the customer's device list.
    UNIQUE (user_id, installation_id)
);

CREATE INDEX devices_user_idx ON devices (user_id, last_active_at DESC);

-- ─── Refresh tokens ──────────────────────────────────────────────────────

CREATE TABLE refresh_tokens (
    id         uuid PRIMARY KEY,

    -- Every token from one sign-in shares a family. Revoking the family
    -- ends the whole chain at once.
    family_id  uuid        NOT NULL,

    user_id    uuid        NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    device_id  uuid        REFERENCES devices(id) ON DELETE SET NULL,

    -- The token is never stored. This is SHA-256 of it: a stolen database
    -- dump cannot be replayed as a session.
    token_hash bytea       NOT NULL UNIQUE,

    issued_at  timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL,

    -- Set the first time this token is exchanged. A second exchange of the
    -- same token is theft, and revokes the family.
    used_at    timestamptz,

    -- Why it is dead: rotated | logout | reuse_detected | password_change |
    -- device_removed | admin
    revoked_at timestamptz,
    revoked_by text
);

CREATE INDEX refresh_tokens_family_idx ON refresh_tokens (family_id);
CREATE INDEX refresh_tokens_user_idx   ON refresh_tokens (user_id);

-- Used by the cleanup job. Partial, so it indexes only the rows that are
-- still live rather than every token ever issued.
CREATE INDEX refresh_tokens_live_idx ON refresh_tokens (expires_at)
    WHERE revoked_at IS NULL;

COMMENT ON COLUMN refresh_tokens.used_at IS
    'Rotation alone does not detect theft: if the attacker refreshes first, '
    'the customer just signs in again and the attacker keeps their session. '
    'A second use of the same token is what exposes it.';

-- ─── OTP ─────────────────────────────────────────────────────────────────

CREATE TABLE otp_challenges (
    id                 uuid PRIMARY KEY,
    purpose            text        NOT NULL,
    phone_e164         text        NOT NULL,

    -- Hashed, like everything else that authenticates. An OTP is short, so
    -- what protects it is the attempt limit rather than the hash.
    code_hash          bytea       NOT NULL,

    -- Carries the pending registration until the phone is verified. The
    -- account does not exist until then — API.md section 3.1.
    payload            jsonb,

    attempts_remaining integer     NOT NULL DEFAULT 5,
    resend_count       integer     NOT NULL DEFAULT 0,
    last_sent_at       timestamptz NOT NULL DEFAULT now(),
    expires_at         timestamptz NOT NULL,
    consumed_at        timestamptz,
    created_at         timestamptz NOT NULL DEFAULT now(),

    CONSTRAINT otp_purpose_valid
        CHECK (purpose IN ('register','login','password_reset','phone_change')),
    CONSTRAINT otp_attempts_not_negative
        CHECK (attempts_remaining >= 0)
);

CREATE INDEX otp_phone_idx ON otp_challenges (phone_e164, created_at DESC);
CREATE INDEX otp_cleanup_idx ON otp_challenges (expires_at)
    WHERE consumed_at IS NULL;

COMMENT ON TABLE otp_challenges IS
    'A registration lives here until the phone is verified. Creating the '
    'user first would let anyone occupy a phone number they do not own.';

COMMIT;
