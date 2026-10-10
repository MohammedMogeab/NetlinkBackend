-- 0026 — a ticket can carry a note for the next agent
--
-- support_tickets has existed since 0023 and only the customer could reach
-- it. A ticket landed with a reference the customer could read down a phone
-- line, and the only way to find it again was a database shell — so the help
-- button has been collecting complaints into a hole.
--
-- That is worse than having no help button, because the customer believes
-- somebody is reading.

BEGIN;

-- ─── A note, for us ──────────────────────────────────────────────────────
--
-- Internal. Nothing in the app's contract can carry it: ApiTicket is four
-- fields — id, reference, status, createdAt — so the customer sees the status
-- and never the words. That is the only guarantee that matters here, and it
-- is a guarantee because of what the app cannot render rather than because of
-- a flag somebody has to remember.
--
-- It exists because resolving is the transition that makes a ticket vanish
-- from the queue. "Resolved" with no words is indistinguishable from "closed
-- because the list was long", and the person who needs the difference is the
-- next agent, talking to a customer who does not agree it was resolved.
ALTER TABLE support_tickets
    ADD COLUMN IF NOT EXISTS internal_note text;

COMMENT ON COLUMN support_tickets.internal_note IS
    'For the next agent, never for the customer. ApiTicket cannot carry it, '
    'which is what keeps that true.';

-- ─── Working the queue ───────────────────────────────────────────────────
--
-- The queue is read oldest-first and almost always filtered to open. That is
-- the opposite of every other list in this schema, which are newest-first
-- because they are somebody's own history.
--
-- A queue is not a history. Newest-first puts the oldest complaint on the
-- last page, where it is never answered, and the customer who has waited
-- longest waits longest.
CREATE INDEX IF NOT EXISTS support_tickets_queue_idx
    ON support_tickets (status, created_at);

COMMENT ON INDEX support_tickets_queue_idx IS
    'The support queue: filtered by status, oldest first.';

-- The customer's own list, which is the other way round for the usual reason
-- — it is their history, and the thing they just sent is the thing they are
-- looking for.
CREATE INDEX IF NOT EXISTS support_tickets_user_idx
    ON support_tickets (user_id, created_at DESC);

COMMIT;
