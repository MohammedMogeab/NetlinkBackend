-- A screenshot attached to a support ticket.
--
-- The button existed on the Contact Support screen from the day it was
-- written: an icon, the label إرفاق لقطة شاشة, and a Pressable with no
-- onPress. Nothing happened when it was tapped, and there was nowhere for a
-- file to go if it had — support_tickets has no column for one. It was a
-- label, at both ends, for weeks.
--
-- Stored here rather than in object storage, for the same reason as
-- user_avatars in 0034: a few hundred kilobytes in a row that is already
-- being read costs nothing, and an object store is a second system that can
-- be down, mis-credentialled or unreachable at the moment somebody is trying
-- to report that something is broken. If support ever needs full-resolution
-- attachments or many per ticket, that is the point to move them out, and the
-- column is easy to leave behind.
--
-- One per ticket. A customer with two screenshots opens two tickets, which is
-- rarer than the complexity of a second table is worth.

ALTER TABLE support_tickets
    ADD COLUMN screenshot bytea,
    ADD COLUMN screenshot_content_type text;

-- The API re-encodes everything to JPEG and refuses anything larger, so this
-- is the floor under that, not the mechanism. The API check can be bypassed
-- by a future code path; this one cannot.
ALTER TABLE support_tickets
    ADD CONSTRAINT support_tickets_screenshot_size
        CHECK (screenshot IS NULL OR octet_length(screenshot) BETWEEN 1 AND 409600),
    ADD CONSTRAINT support_tickets_screenshot_pair
        CHECK ((screenshot IS NULL) = (screenshot_content_type IS NULL));

COMMENT ON COLUMN support_tickets.screenshot IS
    'A JPEG the server re-encoded. Never the bytes the customer uploaded.';
