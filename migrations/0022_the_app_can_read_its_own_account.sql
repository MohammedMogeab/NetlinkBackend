-- 0022 — the account screens get something to read
--
-- The phone app calls 54 endpoints and 18 of them exist. This migration is the
-- storage half of closing the worst of that gap: everything under /v1/me.
--
-- Measured, not guessed. The app's own code is the specification here, and two
-- of these columns exist because it already expects them.
--
-- ─── Why this is urgent and not cosmetic ─────────────────────────────────
--
-- src/shared/data/useAuth.ts restores a session by calling GET /me. There is no
-- such route, so the 404 lands in its catch, which calls signOut(). The app
-- therefore signs you out every time it is opened. Nothing else restores a
-- session. That alone makes it unshippable, and it is fixed by a route that
-- reads one row.

BEGIN;

-- ─── What a reseller types at sign-up is currently thrown away ───────────
--
-- RegisterInput carries BusinessName and City, internal/auth/register.go keeps
-- them in the pending-registration payload, and completeRegistration then
-- builds a User without them — because there is nowhere to put them. The
-- comment there says they are kept so "a real reseller signing up is exactly
-- the person we want to be able to find afterwards and promote", which is
-- precisely what does not happen.
--
-- The app reads both back on ApiUser and lets them be edited through
-- UpdateProfileRequest, so the round trip has been broken at the database the
-- whole time.
ALTER TABLE users ADD COLUMN IF NOT EXISTS business_name text;
ALTER TABLE users ADD COLUMN IF NOT EXISTS city          text;

COMMENT ON COLUMN users.business_name IS
    'A reseller''s shop name, from sign-up or the profile screen. Null for '
    'ordinary customers.';

-- ─── Deleting an account, the way the app already describes it ───────────
--
-- EditProfileScreen says, in a comment next to the button:
--
--     Opens a 30-day window rather than deleting outright, then signs out.
--     Signing back in during that window cancels it.
--
-- So that is the contract, and these two columns are it. A window rather than
-- an immediate delete because the request arrives from a phone, often by
-- accident, and because a customer with unspent data on a card should have a
-- way back. Google Play requires the path to exist, not that it be instant.
--
-- Two columns rather than one: requested_at is when they asked, scheduled_for
-- is when it happens. They differ by the grace period, and keeping both means
-- changing the period later does not rewrite history for people already in it.
ALTER TABLE users ADD COLUMN IF NOT EXISTS deletion_requested_at  timestamptz;
ALTER TABLE users ADD COLUMN IF NOT EXISTS deletion_scheduled_for timestamptz;

COMMENT ON COLUMN users.deletion_scheduled_for IS
    'When the account.purge job will anonymise this account. Cleared if they '
    'sign in again before then, which is how cancelling works — see '
    'internal/auth/service.go Login.';

-- Both set or both null. A scheduled_for with no requested_at would be an
-- account quietly queued for deletion that nobody asked to delete.
ALTER TABLE users DROP CONSTRAINT IF EXISTS users_deletion_pair;
ALTER TABLE users ADD CONSTRAINT users_deletion_pair CHECK (
    (deletion_requested_at IS NULL) = (deletion_scheduled_for IS NULL)
);

-- The purge job's only query: accounts whose window has closed. Partial, so it
-- indexes the handful of rows in a window rather than every user in Yemen.
CREATE INDEX IF NOT EXISTS users_deletion_due_idx
    ON users (deletion_scheduled_for)
    WHERE deletion_scheduled_for IS NOT NULL;

-- ─── What a purged account's phone number becomes ────────────────────────
--
-- phone_e164 is NOT NULL, UNIQUE, and CHECKed against ^\+[1-9][0-9]{7,14}$,
-- so a purge cannot simply clear it. It must not keep the real number either:
-- the point of the request was to stop holding it, and a number left in place
-- also blocks that person from ever registering again.
--
-- So the row gets a number from this sequence, which satisfies the pattern
-- (+99 and twelve digits is fourteen, inside the allowed eight to fifteen)
-- and can never collide with a real one, because +99 is not a dialable
-- country code.
--
-- A sequence rather than something derived from the user id. The obvious
-- derivation is a slice of the uuid — and uuid v7's leading bits are a
-- millisecond timestamp, so two accounts purged from the same night's job
-- would collide outright. That mistake has already been made once in this
-- codebase; a sequence cannot make it.
CREATE SEQUENCE IF NOT EXISTS purged_account_seq;

COMMENT ON SEQUENCE purged_account_seq IS
    'Supplies the placeholder phone number a purged account keeps, so the '
    'row can stay (orders and cards reference it) without holding a real '
    'number or blocking its re-registration. See store.Me.PurgeDue.';

-- ─── Notifications ───────────────────────────────────────────────────────
--
-- There was no table, so the bell on the home screen has always read zero and
-- the notifications screen has always been empty. Both of those are
-- indistinguishable from "you have no notifications", which is why this was
-- never reported as broken.
--
-- The types are the app's NotificationType union, written out rather than left
-- as free text: a row this table cannot describe is a row the app renders with
-- no icon and no colour.
CREATE TABLE IF NOT EXISTS notifications (
    id         uuid PRIMARY KEY,
    user_id    uuid        NOT NULL REFERENCES users(id) ON DELETE CASCADE,

    type       text        NOT NULL,

    -- Both languages, in one row. The alternative is a row per locale and a
    -- join, for two short strings that are written once and never queried on.
    -- Shaped like packages.name, which solved the same problem the same way.
    title_ar   text        NOT NULL,
    title_en   text        NOT NULL,
    body_ar    text        NOT NULL,
    body_en    text        NOT NULL,

    -- e.g. netlink://cards/<id>. Null when there is nowhere useful to go.
    deep_link  text,

    read_at    timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),

    CONSTRAINT notifications_type_valid CHECK (type IN (
        'purchase', 'lowBalance', 'expiry', 'promo', 'system', 'voucherReceived'
    ))
);

-- The list query is "this user's, newest first", and the badge is "how many
-- unread". One index serves both: the partial one would not cover the list.
CREATE INDEX IF NOT EXISTS notifications_user_idx
    ON notifications (user_id, created_at DESC);

CREATE INDEX IF NOT EXISTS notifications_unread_idx
    ON notifications (user_id)
    WHERE read_at IS NULL;

COMMENT ON TABLE notifications IS
    'What the bell shows. Written by whatever causes them — today only a '
    'completed purchase. An empty table is a true answer, which is more than '
    'the missing endpoint managed.';

COMMIT;
