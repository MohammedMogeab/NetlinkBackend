-- 0011 — an admin role, so "staff" stops meaning "everything"
--
-- Until now users.role was one of customer, supplier, staff, and staff was the
-- only role the team had. That made three unrelated things the same permission:
--
--     settle an order            every shift needs it
--     enrol a router             a field engineer needs it
--     set an operator's revenue  share decides who gets paid how much
--     create another staff login
--
-- The last two are not day-to-day work, and they are the two that can be used
-- to take money. Giving them to everybody who needs the first is how a team of
-- three quietly becomes a team of twelve who can all change the payout terms.
--
-- So: admin, a small number of people, and the routes that move money or create
-- logins require it. Everything operational stays staff.
--
-- ─── Why not a permissions table ─────────────────────────────────────────
--
-- Because two roles do not need one. A table of grants is the right shape at
-- twenty permissions and a liability at four: it moves the decision out of the
-- code and into rows nobody reviews, and the first bug is a route that checks a
-- permission nobody ever granted, which fails open if the lookup is wrong.
--
-- When there are enough roles that listing them at each route is unreadable,
-- that is the signal to build the table. Not before.

BEGIN;

-- Re-runnable: the harness applies every file to a database that may already
-- have them, and DROP ... IF EXISTS then ADD is the only way to widen a CHECK.
ALTER TABLE users DROP CONSTRAINT IF EXISTS users_role_valid;

ALTER TABLE users ADD CONSTRAINT users_role_valid
    CHECK (role IN ('customer', 'supplier', 'staff', 'admin'));

COMMENT ON COLUMN users.role IS
    'customer and supplier are self-assignable at registration. staff and '
    'admin are not: they can only be created by an existing admin, because a '
    'role a stranger can choose is not a permission.';

-- ─── The first admin ─────────────────────────────────────────────────────
--
-- Deliberately NOT created here. A migration that inserts a login creates one
-- with a password that is either in this file, in the repository, or the same
-- on every deployment — and the first two are worse than the third.
--
-- `netlink-admin staff add -role admin` creates it, on the server, once. After
-- that admins create each other through the API and every one of them is in
-- audit_log. This first one is the only account that will not be.

COMMIT;
