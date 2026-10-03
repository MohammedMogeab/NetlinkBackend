-- 0019 — an operator may have a login of their own
--
-- Until now every role in the system belonged to us or to a customer. The
-- operator — the person whose routers carry all of this and who we owe money to
-- every month — had no way to see anything. They asked a staff member, who read
-- it off the team dashboard and typed it into WhatsApp.
--
-- ─── Why a new role and not 'staff' ──────────────────────────────────────
--
-- Because staff may enrol a router, and POST /v1/admin/routers returns the
-- generated .rsc in the response body with the RADIUS shared secret and the
-- tunnel preshared key in the clear. Handing an operator a staff token to let
-- them read an invoice would hand them that too, and every other operator's
-- name, rates and statements with it.
--
-- So 'operator' is a role that can reach exactly one prefix, /v1/operator/, and
-- every query under it is filtered by the operator the token belongs to.
--
-- ─── Nobody can give themselves this role ────────────────────────────────
--
-- Worth saying plainly, because the 'supplier' role was once self-assignable at
-- registration and that is why Admin.SetUserRole exists.
--
--   * internal/auth/register.go hard-codes role = "customer" and ignores what
--     the client sent. TestRegistrationCannotChooseItsOwnRole tries every role
--     including this one.
--   * store.CreateStaff refuses anything that is not 'staff' or 'admin'.
--   * Admin.SetUserRole's promotableRoles map is {customer, supplier} only.
--
-- The single path to this role is LinkOperatorContact, which is admin-only and
-- audited. Adding the role to the CHECK below does not open a door; it makes
-- one door possible.
--
-- ─── contact_user_id already existed ─────────────────────────────────────
--
-- Since migration 0002, unread by any Go code for its whole life. It is the
-- right column: one operator, one login, and the foreign key means deleting the
-- user is refused while an operator points at it rather than silently orphaning
-- the operator's only way in.

BEGIN;

ALTER TABLE users DROP CONSTRAINT IF EXISTS users_role_valid;

ALTER TABLE users ADD CONSTRAINT users_role_valid
    CHECK (role IN ('customer', 'supplier', 'staff', 'admin', 'operator'));

COMMENT ON COLUMN users.role IS
    'customer and supplier are the app''s roles; staff and admin are ours; '
    'operator is one login per operator, reaching only /v1/operator/ and '
    'scoped to the operator whose contact_user_id points at it. No role is '
    'self-assignable: registration always creates a customer.';

-- ─── One login per operator, and one operator per login ──────────────────
--
-- The column is nullable — most operators have no login yet — so a plain UNIQUE
-- would be wrong only in that it permits many NULLs, which is what we want.
-- PostgreSQL treats NULLs as distinct in a unique index, so this is exactly
-- right as written.
--
-- Why it matters: without it, two operators could point at the same user, and
-- then ScopeFor would find two rows for one token. The query would return the
-- first one, which is to say an arbitrary one, and an operator would be looking
-- at somebody else's money with no error anywhere.
CREATE UNIQUE INDEX IF NOT EXISTS operators_contact_user_unique
    ON operators (contact_user_id)
    WHERE contact_user_id IS NOT NULL;

COMMENT ON COLUMN operators.contact_user_id IS
    'The one login that may read this operator''s statements and usage. '
    'Unique: a token resolves to exactly one operator or to none.';

-- The lookup on every single request under /v1/operator/. Covered by the unique
-- index above, so no second index is created — this comment stands in for the
-- one somebody would otherwise add.

COMMIT;
