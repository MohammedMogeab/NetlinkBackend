-- 0023 — somebody can actually ask for help
--
-- The app has two support screens. SupportScreen lists FAQs, ContactSupport
-- submits a ticket, and both called routes that did not exist — so the help
-- button in a product whose customers are buying internet in a country with
-- unreliable internet did nothing at all.
--
-- The FAQs are served from the API without a table: they are editorial copy,
-- they change when somebody rewrites them rather than when a customer acts,
-- and a table would mean a deploy plus a database write instead of a deploy.
-- Tickets are different — they are a customer's own data, they need a
-- reference the customer can read out, and support has to find them again.

BEGIN;

-- A short reference, not a uuid.
--
-- This number is what somebody reads down a crackly phone line to a support
-- agent. Nobody has ever successfully read a uuid aloud, and asking them to
-- is how the reference stops being used at all.
CREATE SEQUENCE IF NOT EXISTS support_ticket_seq START 1000;

CREATE TABLE IF NOT EXISTS support_tickets (
    id        uuid PRIMARY KEY,
    user_id   uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,

    -- NL-1000, NL-1001. Generated here rather than in Go so two requests
    -- arriving together cannot be handed the same one.
    reference text NOT NULL UNIQUE
        DEFAULT 'NL-' || nextval('support_ticket_seq'),

    subject   text NOT NULL,
    body      text NOT NULL,
    category  text NOT NULL,

    -- What they were doing when it went wrong. Optional, and worth having:
    -- the app attaches them so support does not open with "which order?".
    -- ON DELETE SET NULL rather than CASCADE — a ticket about an order must
    -- outlive the order, or the complaint disappears with the thing complained
    -- about.
    order_id  uuid REFERENCES orders(id) ON DELETE SET NULL,
    card_id   uuid REFERENCES cards(id)  ON DELETE SET NULL,

    status    text NOT NULL DEFAULT 'open',

    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),

    -- Both lists are the app's own unions. A row outside them renders with no
    -- label and no colour, which is a thing somebody notices months later.
    CONSTRAINT support_tickets_status_valid
        CHECK (status IN ('open', 'pending', 'resolved')),
    CONSTRAINT support_tickets_category_valid
        CHECK (category IN ('account', 'buying', 'connecting', 'payment', 'supplier')),

    -- A ticket with no words in it is a row nobody can act on.
    --
    -- A regex and not btrim, because btrim's default character list is spaces
    -- ONLY: a body of tabs and newlines passed the obvious version of this
    -- check, which is exactly what a phone keyboard produces when somebody
    -- taps return a few times and sends. Spelling the whitespace out as an
    -- escape string works but puts literal control characters in this file,
    -- where any reformatting or line-ending change would silently alter them.
    --
    -- [[:space:]] covers every one of them and says what is meant: there has
    -- to be at least one character here that is not whitespace.
    CONSTRAINT support_tickets_has_content
        CHECK (subject ~ '[^[:space:]]' AND body ~ '[^[:space:]]')
);

-- The customer's own list, newest first. The only query the app makes.
CREATE INDEX IF NOT EXISTS support_tickets_user_idx
    ON support_tickets (user_id, created_at DESC);

-- The queue support works from.
CREATE INDEX IF NOT EXISTS support_tickets_open_idx
    ON support_tickets (created_at)
    WHERE status <> 'resolved';

COMMENT ON TABLE support_tickets IS
    'Requests for help from the app. Nothing reads these to a human yet — '
    'there is no support screen in the team dashboard — so until there is, '
    'the queue has to be watched deliberately. A ticket that nobody answers '
    'is worse than a button that is honestly absent.';

COMMIT;
