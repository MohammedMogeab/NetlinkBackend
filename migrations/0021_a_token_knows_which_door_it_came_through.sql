-- 0021 — a session remembers which front door it was opened at
--
-- ─── What was wrong ──────────────────────────────────────────────────────
--
-- One door. Every role signed in at POST /v1/auth/login and got the same kind
-- of token, and the role on it decided what it could reach. So a staff member
-- could sign into the phone app, and did: that is how this was found.
--
-- Nothing was escalated — RequireAnyRole still refuses a customer at /v1/admin/
-- — but the phone then held a staff token. Staff may enrol routers, and
-- POST /v1/admin/routers answers with the RADIUS shared secret and the tunnel
-- preshared key in the clear. A lost phone was a lost router fleet.
--
-- migration 0019 already wrote the rule down, in a comment, enforced nowhere:
--
--     customer and supplier are the app's roles; staff and admin are ours;
--     operator is one login per operator, reaching only /v1/operator/
--
-- internal/auth/audience.go is now that sentence as code. This migration is
-- the half of it the database has to hold.
--
-- ─── Why the audience lives on the refresh token ─────────────────────────
--
-- The access token carries it too, but an access token lasts fifteen minutes
-- and a refresh token mints replacements for ninety days. If the audience were
-- not stored, Refresh would have to choose one every quarter-hour — and any
-- choice but the original lets a phone's token quietly become something else.
-- Storing it makes the audience a property of the sign-in, decided once.
--
-- It travels with the family exactly as device_id already does.

BEGIN;

ALTER TABLE refresh_tokens
    ADD COLUMN IF NOT EXISTS audience text NOT NULL DEFAULT 'app';

-- The default is 'app' and not NULL because 'app' is the weakest of the three:
-- an insert that somehow forgets to say what it is for gets the token that can
-- do least. auth.Service.issue always passes it explicitly; this is the
-- backstop, pointed in the safe direction.
ALTER TABLE refresh_tokens
    DROP CONSTRAINT IF EXISTS refresh_tokens_audience_valid;

ALTER TABLE refresh_tokens
    ADD CONSTRAINT refresh_tokens_audience_valid
    CHECK (audience IN ('app', 'console', 'operator'));

COMMENT ON COLUMN refresh_tokens.audience IS
    'Which client this session was opened at: app (customer, supplier), '
    'console (staff, admin) or operator. Fixed at sign-in and carried through '
    'every rotation, so a session cannot change what it may reach by being '
    'refreshed. See internal/auth/audience.go.';

-- ─── Every team session that exists today is ended ───────────────────────
--
-- Not housekeeping. These are precisely the sessions minted under the old rule
-- — the ones that might be sitting on a phone right now, which is the thing
-- this whole change exists to prevent. Backfilling them to 'console' would
-- preserve the problem for up to ninety days and call it a migration.
--
-- Customers and suppliers are left alone: their sessions were always app
-- sessions, the new default says so, and signing out the customer base to fix
-- a staff mistake would be a poor trade.
--
-- The cost is that everybody on the team, and every operator, signs in once
-- more. They will be signing in at the right door this time.
UPDATE refresh_tokens rt
   SET revoked_at = now(),
       revoked_by = 'audience_introduced'
  FROM users u
 WHERE u.id = rt.user_id
   AND rt.revoked_at IS NULL
   AND u.role IN ('staff', 'admin', 'operator');

COMMIT;
