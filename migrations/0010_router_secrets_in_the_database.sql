-- Router secrets move from SOPS into the database, encrypted.
--
-- 0006 stored a name and kept the value in SOPS:
--
--     radius_clients.secret_ref  'A name, not the secret. The real value
--                                 lives in SOPS.'
--     wg_peers.preshared_key_ref  same
--
-- That is a good instinct and the wrong mechanism, for one reason: SOPS is a
-- git-committed encrypted file, so enrolling a router means editing a file,
-- committing it, and re-running Ansible. Enrolment has to be something an
-- operator does from a dashboard while standing in a shop. It cannot require a
-- git push.
--
-- ─── What replaces it ────────────────────────────────────────────────────
--
-- The same answer as access codes: encrypted at rest with a key that is not in
-- the database. See internal/code/vault.go for the reasoning in full. The short
-- version:
--
--     stolen dump, leaked backup, SQL injection, read-only access
--         -> useless, the key is not there
--
--     full compromise of a running server
--         -> the attacker has the key, but also has clients.conf in plaintext,
--            because FreeRADIUS needs it. The secrets were never the thing
--            protected on that day.
--
-- That second point is why this is not weaker than SOPS. Both leave plaintext
-- on the running server; only the reach of a database dump differs, and both
-- keep it at zero.
--
-- The router id is the AAD, so a row copied onto another router fails to
-- decrypt instead of silently granting that router the first one's secret.
--
-- ─── Why not hash them ───────────────────────────────────────────────────
--
-- Access codes are hashed for the auth path and encrypted only for display. A
-- RADIUS shared secret cannot be hashed at all: FreeRADIUS needs the actual
-- value to validate the Message-Authenticator, and WireGuard needs the actual
-- preshared key. There is nothing to compare against, so encryption is the only
-- option that is not plaintext.

BEGIN;

-- ─── Written to be safely re-runnable ────────────────────────────────────
--
-- IF EXISTS and IF NOT EXISTS throughout. Production applies each migration
-- once, tracked in schema_migrations, so this is not for production's benefit —
-- it is because the test harness re-applies every file to a database that may
-- already have them, tolerating only "already exists" and "duplicate key".
--
-- Written without the guards, this was the first migration to fail there:
--
--     0010: column "secret_ref" of relation "radius_clients" does not exist
--
-- The tempting fix was to add "does not exist" to the harness's tolerated list.
-- That would also swallow a typo'd table name and a column renamed by mistake,
-- turning the harness from a check into a rubber stamp. Making the migration
-- re-runnable costs six words and keeps the harness strict.

-- No routers have been enrolled yet, so there is nothing to migrate and these
-- can be replaced rather than backfilled. If that ever stops being true this
-- migration must not be edited — add another.
ALTER TABLE radius_clients DROP COLUMN IF EXISTS secret_ref;
ALTER TABLE radius_clients ADD COLUMN IF NOT EXISTS secret_encrypted bytea NOT NULL;

COMMENT ON COLUMN radius_clients.secret_encrypted IS
    'AES-GCM, key from PROVISION_VAULT_KEY, router id as additional '
    'authenticated data. One 32-byte secret per router, so a router taken '
    'apart on a bench yields its own secret and no other.';

ALTER TABLE wg_peers DROP COLUMN IF EXISTS preshared_key_ref;
ALTER TABLE wg_peers ADD COLUMN IF NOT EXISTS preshared_key_encrypted bytea NOT NULL;

COMMENT ON COLUMN wg_peers.preshared_key_encrypted IS
    'AES-GCM, same key and AAD as radius_clients.secret_encrypted. This is '
    'WireGuard''s optional second layer on top of the public keys; it is what '
    'keeps a recorded session unreadable if Curve25519 is ever broken.';

-- When each secret was last changed, so rotation can be found and reported
-- rather than remembered. rotated_at already exists on radius_clients.
ALTER TABLE wg_peers ADD COLUMN IF NOT EXISTS rotated_at timestamptz NOT NULL DEFAULT now();

-- ─── The router's own public key ──────────────────────────────────────────
--
-- wg_peers.public_key is NOT NULL, which is right for a finished enrolment and
-- wrong during one: the router generates its private key itself and never sends
-- it, so we learn the public half only after the operator has run the config.
--
-- Enrolment therefore has two steps, and the row exists between them. An empty
-- string is a valid text value and a meaningless public key, so the constraint
-- is that it is either absent or long enough to be real.
ALTER TABLE wg_peers ALTER COLUMN public_key DROP NOT NULL;

ALTER TABLE wg_peers ADD CONSTRAINT wg_peers_public_key_shaped
    CHECK (public_key IS NULL OR length(public_key) = 44);

COMMENT ON COLUMN wg_peers.public_key IS
    'Only the public key, and NULL until the router reports it. The private '
    'key is generated on the router during enrolment and never leaves it. '
    'A Curve25519 key is 32 bytes, which is 44 characters of base64.';

COMMIT;
