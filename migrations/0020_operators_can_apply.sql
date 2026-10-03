-- 0020 — an operator can ask to join, without anybody creating them first
--
-- Until now the only way to become an operator was for somebody on the team to
-- type you in. The website's "join NetLink" button pointed at
-- mailto:hello@netlinks.dev, a mailbox that does not exist, so in practice there
-- was no way in at all.
--
-- ─── This is an application, not an account ──────────────────────────────
--
-- Worth being blunt about, because the table name is the only thing stopping
-- somebody from treating these rows as operators later.
--
-- A row here grants NOTHING. It creates no operator, no login, no role, no
-- access to anything. It is a request, written down.
--
-- The reason is that the operator role reads money: what we owe, what each shop
-- earned, every statement with its per-day breakdown. If filling in a public
-- web form produced that role, then filling in a public web form is the attack.
-- So approval is a person on our side pressing a button, and that button is
-- what creates the operator, the site and the login — in one audited action.
--
-- ─── Nothing here is trusted ─────────────────────────────────────────────
--
-- Every column below was typed by a stranger into a form on the open internet.
-- legal_name is not a legal name until somebody checks it. The counts are
-- claims. They exist to help the team decide who to call first, and they are
-- copied into real tables only by the approval, never read as fact.
--
-- ─── Why the phone number is the only unique thing ───────────────────────
--
-- A partial unique index on phone for applications still open. Without it, one
-- person pressing submit four times is four rows and four phone calls, and the
-- team cannot tell an impatient applicant from four shops in one street.
--
-- Partial, so that a rejected application does not block the same person from
-- applying again a year later when they have the router we told them to get.

BEGIN;

CREATE TABLE IF NOT EXISTS operator_applications (
    id              uuid PRIMARY KEY,

    -- What they say they are.
    legal_name      text        NOT NULL,
    contact_name    text        NOT NULL,
    phone           text        NOT NULL,
    email           text,
    city            text        NOT NULL,
    district        text,

    -- What they say they have. Claims, for triage.
    shops           integer     NOT NULL DEFAULT 1,
    routers         integer     NOT NULL DEFAULT 1,
    upstream        text,
    note            text,

    -- Which language the form was filled in, so whoever calls them back knows
    -- which one to open with. A small thing that is invisible until the day
    -- somebody calls an Arabic-only shop owner in English.
    locale          text        NOT NULL DEFAULT 'ar',

    status          text        NOT NULL DEFAULT 'new',

    -- Set by the approval, and the only link between this table and anything
    -- real. NULL on every row that has not been approved.
    operator_id     uuid        REFERENCES operators(id),

    reviewed_by     uuid        REFERENCES users(id),
    reviewed_at     timestamptz,
    review_note     text,

    created_at      timestamptz NOT NULL DEFAULT now(),

    CONSTRAINT operator_applications_status_valid
        CHECK (status IN ('new', 'contacted', 'approved', 'rejected')),

    -- An approved application must point at what it created, and nothing else
    -- may. Without this, approving twice makes a second operator and the first
    -- one is orphaned with the money still attached to it.
    CONSTRAINT operator_applications_approved_has_operator
        CHECK ((status = 'approved') = (operator_id IS NOT NULL)),

    -- A reviewed row has a reviewer and a time, or it has neither. The same
    -- rule the claim columns in 0016 have, for the same reason: half-written
    -- state is state nobody can report on.
    CONSTRAINT operator_applications_review_is_whole
        CHECK ((reviewed_by IS NULL) = (reviewed_at IS NULL)),

    CONSTRAINT operator_applications_counts_sane
        CHECK (shops BETWEEN 1 AND 10000 AND routers BETWEEN 1 AND 100000)
);

-- One open application per phone number. See the note above.
CREATE UNIQUE INDEX IF NOT EXISTS operator_applications_open_phone
    ON operator_applications (phone)
    WHERE status IN ('new', 'contacted');

-- The team's queue: oldest first is the order they should be called in.
CREATE INDEX IF NOT EXISTS operator_applications_queue
    ON operator_applications (created_at)
    WHERE status IN ('new', 'contacted');

CREATE INDEX IF NOT EXISTS operator_applications_city
    ON operator_applications (city, created_at DESC);

COMMENT ON TABLE operator_applications IS
    'Requests to join, from the public form on netlinks.dev. A row here grants '
    'nothing at all — no operator, no login, no role. Approval is a person '
    'pressing a button, and that is what creates the real records.';

COMMENT ON COLUMN operator_applications.legal_name IS
    'What the applicant typed. Not verified, not a legal name until somebody '
    'checks it, and never displayed anywhere a customer can see.';

COMMENT ON COLUMN operator_applications.operator_id IS
    'The operator this application created, set only by approval. The CHECK '
    'ties it to the status so an approved row cannot exist without one, which '
    'is what makes approving twice impossible to do quietly.';

COMMIT;
