-- 0017 — disconnects that were actually sent
--
-- Migration 0012 added disconnect_requested_at and said this, plainly:
--
--     The CoA client reads these. Then the gap closes without a schema change.
--
-- It was half true. The decision was recorded and nothing read it, so for five
-- migrations `disconnect_requested_at` was a column that looked like a feature —
-- exactly the pattern this codebase keeps finding. internal/coa closes it.
--
-- ─── Why "requested" and "sent" are separate ─────────────────────────────
--
-- Because they fail separately, and the difference is the only thing that says
-- where to look:
--
--   requested, not sent      we decided and could not deliver: the tunnel is
--                            down, the router is off, the secret is wrong
--   sent, session still open the router took the packet and did nothing, which
--                            is a RouterOS or configuration problem
--   not requested            nothing decided this session should end
--
-- One timestamp could not tell those apart, and "the customer is still online"
-- is the same symptom for all three.
--
-- ─── Why the result is text and not a boolean ────────────────────────────
--
-- A Disconnect-NAK is not a failure. It means the router has no such session,
-- which normally means the customer had already gone — the outcome we wanted,
-- reached without us. A boolean would record that as failure and put it in front
-- of somebody at 3am for nothing.

BEGIN;

ALTER TABLE sessions ADD COLUMN IF NOT EXISTS disconnect_sent_at timestamptz;
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS disconnect_result text;
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS disconnect_attempts integer NOT NULL DEFAULT 0;

COMMENT ON COLUMN sessions.disconnect_sent_at IS
    'When a Disconnect-Request was last put on the wire for this session. NULL '
    'with disconnect_requested_at set means we decided to end it and could not '
    'deliver the packet — the tunnel, the router, or the shared secret.';

COMMENT ON COLUMN sessions.disconnect_result IS
    'What the router said: acked, refused (Disconnect-NAK, meaning it has no '
    'such session, which is usually success reached without us), or the error. '
    'Text rather than a boolean because "refused" is not a failure.';

COMMENT ON COLUMN sessions.disconnect_attempts IS
    'How many times delivery has been tried. Bounds retrying: a router that is '
    'switched off would otherwise be retried for ever, and the session ends on '
    'its own when the reaper closes it.';

-- The queue the sender drains. Partial and narrow: the interesting set is tiny
-- and sessions is the fastest growing table in the system.
DROP INDEX IF EXISTS sessions_disconnect_pending_idx;

CREATE INDEX IF NOT EXISTS sessions_disconnect_pending_idx
    ON sessions (disconnect_requested_at)
    WHERE ended_at IS NULL
      AND disconnect_requested_at IS NOT NULL
      AND disconnect_result IS DISTINCT FROM 'acked';

-- 0012's comment on this column says the CoA client reads it "once it exists".
-- It exists. Corrected here rather than by editing 0012, because the migration
-- runner refuses a file whose checksum changed after it was applied — and it is
-- right to: a migration is a record of what was done, not a document to keep
-- tidy.
COMMENT ON COLUMN sessions.disconnect_requested_at IS
    'Set when this session should be ended. Drained by the session.disconnect '
    'job through internal/coa. Never cleared: it is a record of what was '
    'decided, not a queue flag — disconnect_result is what says whether it was '
    'delivered.';

COMMIT;
