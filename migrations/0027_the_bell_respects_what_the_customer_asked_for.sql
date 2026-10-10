-- 0027 — a customer can turn off a notification and have it stop
--
-- The app has had alert toggles since it was written. Every one of them was
-- useState: nothing saved them and nothing read them, so they moved and did
-- nothing. They are stored on the device now, which fixed half of it.
--
-- This is the other half. notice.sweep writes low-balance and expiry
-- notifications to EVERY eligible card, so a customer who turned the switch
-- off was still told. A preference the system that acts on it cannot see is
-- not a preference — it is the same lie in a different place, and the fix
-- for one half makes the remaining half harder to notice rather than easier.
--
-- ─── Why on users and not a preferences table ────────────────────────────
--
-- Three booleans with no history and no second owner. A table would buy a
-- join on every sweep and a row that can be missing — and "missing" would
-- then need a default, which is exactly the column default below with extra
-- steps.

BEGIN;

ALTER TABLE users
    ADD COLUMN IF NOT EXISTS alert_low_balance boolean NOT NULL DEFAULT true,
    ADD COLUMN IF NOT EXISTS alert_expiry      boolean NOT NULL DEFAULT true,
    ADD COLUMN IF NOT EXISTS alert_promotions  boolean NOT NULL DEFAULT false;

-- The defaults are a product decision, and they match the app's.
--
-- The two about money are ON: a customer cut off with no warning blames us,
-- not a setting they never opened. Promotions are OFF, because marketing
-- nobody asked for is the fastest way to have the bell ignored — and once it
-- is ignored the two that matter stop working too.
--
-- NOT NULL with a default rather than nullable, so an existing customer gets
-- the warnings rather than a NULL that every query has to remember to
-- COALESCE. Forgetting that COALESCE once means somebody silently stops being
-- told their data is running out.
COMMENT ON COLUMN users.alert_low_balance IS
    'Write a lowBalance notification when this customer runs low. Read by '
    'notice.sweep; a false here is why a card that qualifies is skipped.';

COMMENT ON COLUMN users.alert_expiry IS
    'Write an expiry notification before this customer''s card runs out.';

COMMENT ON COLUMN users.alert_promotions IS
    'Allow marketing in the bell. Off by default and nothing writes these '
    'yet — there is no producer for promo notifications at all.';

COMMIT;
