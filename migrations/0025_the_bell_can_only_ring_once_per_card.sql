-- 0025 — a notification can say which card it is about, and only say it once
--
-- The notifications table has existed since 0022 and nothing has ever written
-- to it. store.Me.Notify has no callers outside its own test, so the bell has
-- always shown zero and the screen has always been empty — and both of those
-- are indistinguishable from "you have no notifications", which is why nobody
-- reported it.
--
-- Two of the six types cannot be written safely without this migration.
--
-- 'purchase' and 'voucherReceived' happen once, at a moment, inside the
-- transaction that caused them. A job cannot produce them twice because
-- nothing re-runs that moment.
--
-- 'lowBalance' and 'expiry' are different: they are a CONDITION, not an event.
-- A job that looks for cards running low finds the same card every time it
-- runs. Without somewhere to record "already said this", a customer with one
-- nearly-empty card gets a notification every fifteen minutes for a week,
-- which is how an app gets uninstalled.

BEGIN;

ALTER TABLE notifications
    ADD COLUMN IF NOT EXISTS card_id uuid REFERENCES cards(id) ON DELETE CASCADE;

COMMENT ON COLUMN notifications.card_id IS
    'The card this is about, for the types where that is the thing. NULL for '
    'promo and system, which are about the account or about nothing.';

-- One notification of each type per card, ever.
--
-- ─── Why "ever" is the right window, and not "per week" ──────────────────
--
-- It looks too strict. It is correct, and the reason is the top-up design: a
-- top-up does not add to a card, it issues a NEW card and marks the old one
-- 'replaced', carrying the remaining balance forward. So a customer who runs
-- low, tops up, and runs low again is on a different card the second time and
-- gets told again.
--
-- A time window would need a decision about how long, would still notify twice
-- about the same card, and would stop working the day somebody changes how
-- top-ups work. This cannot drift from the thing it is deduplicating.
--
-- Partial, because promo and system notifications have no card and there can
-- be any number of them.
CREATE UNIQUE INDEX IF NOT EXISTS notifications_one_per_card_idx
    ON notifications (card_id, type)
    WHERE card_id IS NOT NULL;

COMMENT ON INDEX notifications_one_per_card_idx IS
    'Stops a nightly condition check from saying the same thing every night. '
    'A top-up issues a new card, so the customer is told again about that one.';

-- ─── The lower bound a card has to cross to be "low" ─────────────────────
--
-- An OVERRIDE, not the rule. "Nearly out" is not the same number for a 1 GB
-- card and a 100 GB one, so a package can name its own figure — but the
-- default has to be a default and not a NULL.
--
-- ─── Why NULL is not "never warn" ────────────────────────────────────────
--
-- That was the first version of this column and it was wrong. A backfill can
-- only reach the packages that exist when it runs; every package created
-- afterwards would arrive as NULL, and "never warn" is not what somebody
-- means when they forget to fill in a field. The failure is silent and lands
-- on the customer, who runs out of data with no warning and no idea why their
-- neighbour got one.
--
-- So NULL means "ten per cent of what the card was granted", computed in the
-- query. An unlimited package needs no exclusion here at all: it has no
-- balance to run low, and the check already requires a limit to exist.
ALTER TABLE packages
    ADD COLUMN IF NOT EXISTS low_balance_bytes bigint;

ALTER TABLE packages
    DROP CONSTRAINT IF EXISTS packages_low_balance_sane;

ALTER TABLE packages
    ADD CONSTRAINT packages_low_balance_sane CHECK (
        low_balance_bytes IS NULL
        OR (low_balance_bytes > 0
            AND (data_limit_bytes IS NULL OR low_balance_bytes < data_limit_bytes)));

COMMENT ON COLUMN packages.low_balance_bytes IS
    'Warn the customer when fewer than this many bytes remain. Must be less '
    'than the package''s own limit — a threshold at or above it would fire the '
    'moment the card was issued. NULL means use the default, which is ten per '
    'cent of the grant; it does NOT mean never warn, because that is what a '
    'forgotten field would silently have meant.';

-- ─── Finding the cards to warn about ─────────────────────────────────────
--
-- The expiry check reads "active cards expiring soon", which cards_expiry_idx
-- from 0003 already serves. The low-balance check reads card_balances, which
-- has no index for "nearly empty" and does not want one: the condition is a
-- comparison between two columns, so no index can answer it and the job has to
-- scan. That is acceptable at this size and worth writing down before somebody
-- adds an index that cannot be used.

COMMIT;
