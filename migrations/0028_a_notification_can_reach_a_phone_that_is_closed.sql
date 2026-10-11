-- 0028 — a notification can reach a phone with the app closed
--
-- The bell works: notice.sweep and the purchase path write rows, and the app
-- shows them when it is opened. That is the whole channel today, and it only
-- reaches somebody who happens to open the app.
--
-- The two notifications that matter most are the ones that need acting on
-- BEFORE the customer next opens anything: data nearly gone, plan about to
-- end. A warning that arrives when they next look is a warning that arrives
-- after they were cut off.
--
-- devices.push_token has existed since migration 0007 and nothing has ever
-- written to it. This is the other end: knowing which notifications have
-- already been pushed, so the sender can be run as often as it likes.

BEGIN;

-- ─── What has already gone out ───────────────────────────────────────────
--
-- NULL means "not pushed yet", which is the queue. The alternative — a
-- separate outbox table — would be a second list that has to be kept in step
-- with the notifications it describes, and the way those drift is a customer
-- getting the same push twice or never.
ALTER TABLE notifications
    ADD COLUMN IF NOT EXISTS pushed_at timestamptz;

COMMENT ON COLUMN notifications.pushed_at IS
    'When this was handed to the push service. NULL means it has not been. '
    'Set even when every device rejected it — see push_failed_reason — '
    'because a notification that cannot be delivered must not be retried for '
    'ever against a token that will never work again.';

ALTER TABLE notifications
    ADD COLUMN IF NOT EXISTS push_failed_reason text;

COMMENT ON COLUMN notifications.push_failed_reason IS
    'Why no device received it. The common one is DeviceNotRegistered: the '
    'app was uninstalled. Kept so "they say they never got it" has an answer '
    'other than a shrug.';

-- The queue, which is read every minute: unpushed, oldest first.
--
-- Partial on pushed_at IS NULL, so the index holds only the backlog rather
-- than every notification ever written. On a steady system that is nearly
-- empty, which is the point — the scan is proportional to what is waiting
-- and not to how long the product has existed.
CREATE INDEX IF NOT EXISTS notifications_unpushed_idx
    ON notifications (created_at)
    WHERE pushed_at IS NULL;

COMMENT ON INDEX notifications_unpushed_idx IS
    'The push queue. Partial, so it stays the size of the backlog.';

-- ─── Tokens that stopped working ─────────────────────────────────────────
--
-- A push token dies when the app is uninstalled, when the customer clears
-- its data, or when the store reissues one. The push service says so by name
-- — DeviceNotRegistered — and the only correct response is to stop using it.
--
-- Nulled rather than deleting the device row: the row is the customer's
-- record of a phone that has signed in, and it is what GET /me/devices
-- lists. Deleting it would make a sign-out look like it never happened.
ALTER TABLE devices
    ADD COLUMN IF NOT EXISTS push_token_invalid_at timestamptz;

COMMENT ON COLUMN devices.push_token_invalid_at IS
    'When the push service last told us this token is dead. Set alongside '
    'clearing push_token, so "this phone has no token" and "this phone never '
    'had one" stay distinguishable.';

-- Finding who to push to: a user's devices that have a live token.
CREATE INDEX IF NOT EXISTS devices_pushable_idx
    ON devices (user_id)
    WHERE push_token IS NOT NULL;

COMMIT;
