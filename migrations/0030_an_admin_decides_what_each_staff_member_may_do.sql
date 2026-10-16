-- 0030 — an admin decides what each staff member may do
--
-- ─── What "staff" means today ────────────────────────────────────────────
--
-- Everything. The role is a flat CHECK — customer, supplier, staff, admin —
-- and RequireAnyRole compares one string. So the newest person hired to
-- answer support tickets can also enrol routers, and POST /v1/admin/routers
-- answers with the RADIUS shared secret and the tunnel preshared key in the
-- clear.
--
-- internal/auth/audience.go already says this out loud about phones: "a lost
-- phone is a lost router fleet". The same sentence is true of a new hire, and
-- nothing in the system has been able to express "support, but not routers".
--
-- ─── Why a grant table and not more roles ────────────────────────────────
--
-- Adding 'support' and 'operations' roles moves the problem rather than
-- solving it: the next person needs support plus statements, and there is no
-- role for that, so somebody is made admin "just for today".
--
-- Grants per person answer that without inventing a role per combination. An
-- admin ticks boxes; the boxes are the permissions below.
--
-- ─── Why admin is not in this table ──────────────────────────────────────
--
-- An admin passes every check by virtue of being an admin, in code, not by
-- holding rows here. Two reasons. A permission accidentally revoked from the
-- last admin would lock everybody out of the thing that grants permissions,
-- which is unrecoverable without a database console. And "who may change
-- permissions" must not itself be a permission, or it can be granted away.

BEGIN;

CREATE TABLE IF NOT EXISTS staff_permissions (
    user_id    uuid        NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    permission text        NOT NULL,

    -- Who granted it, and when. A grant is a decision about what somebody is
    -- allowed to touch, so "who decided this" has to have an answer later.
    -- The audit log carries the same fact; this is the one a screen can read
    -- without scanning a hash chain.
    granted_by uuid        REFERENCES users(id) ON DELETE SET NULL,
    granted_at timestamptz NOT NULL DEFAULT now(),

    PRIMARY KEY (user_id, permission)
);

COMMENT ON TABLE staff_permissions IS
    'What one staff member may do, beyond simply being staff. An admin needs '
    'no rows here — admin passes every check in code, so that the ability to '
    'grant permissions can never itself be revoked.';

COMMENT ON COLUMN staff_permissions.permission IS
    'A key like operators.read or routers.write. Deliberately not a foreign '
    'key to a permissions table: the authoritative list lives in Go, next to '
    'the routes it guards, where adding a route and forgetting the permission '
    'is a compile-time concern rather than a migration.';

-- Reading "may this person do X" happens on every admin request, so it is
-- the one access pattern worth an index. The primary key already serves it
-- (user_id first), which is why there is no second index here — written down
-- so nobody adds a redundant one later.

-- ─── The backfill, which is the dangerous part ───────────────────────────
--
-- Every staff member today can do everything a staff member can do. Shipping
-- an empty table would silently take that away at the moment of deploy: the
-- support queue would 403 for the whole team, during business hours, with no
-- error message that explains why.
--
-- So existing staff are granted exactly what they already had. This is not a
-- security decision being dodged — it preserves the status quo, and the
-- admin can then take permissions away deliberately, one person at a time,
-- with an audit row for each.
--
-- New staff created after this migration start with nothing and are granted
-- what they need. That is the right default for everybody who is not already
-- relying on the old behaviour.
INSERT INTO staff_permissions (user_id, permission, granted_by)
SELECT u.id, p.permission, NULL
  FROM users u
 CROSS JOIN (VALUES
        ('operators.read'),
        ('sites.read'), ('sites.write'),
        ('routers.read'), ('routers.write'),
        ('packages.read'),
        ('users.read'),
        ('support.read'), ('support.write'),
        ('statements.read'),
        ('applications.read'), ('applications.write')
      ) AS p(permission)
 WHERE u.role = 'staff'
ON CONFLICT DO NOTHING;

COMMIT;
