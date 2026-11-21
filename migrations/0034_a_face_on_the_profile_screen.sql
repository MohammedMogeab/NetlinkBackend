-- A face on the profile screen.
--
-- ─── Why this table exists ───────────────────────────────────────────────
--
-- EditProfileScreen has shown a "change photo" control since it was written.
-- It has no handler. Tapping it does nothing, which a customer reads as a
-- broken app rather than an unfinished one. There was nowhere to put a photo,
-- so there was nothing to handle.
--
-- ─── Why in the database and not in a bucket ─────────────────────────────
--
-- Object storage is the usual answer and it is the wrong one at this size.
--
-- What is stored here is not a photograph. The phone resizes to 192x192
-- before uploading and the server re-encodes, so a row is about six
-- kilobytes. Ten thousand customers is sixty megabytes — this whole database
-- was twenty-eight megabytes the day this was written.
--
-- Hetzner Object Storage bills a minimum of 64 kB per object, so a 6 kB
-- avatar would be billed at ten times its size, on top of $7.99 a month.
-- Cloudflare R2 would be free at this volume and is the right tool when
-- NetLink stores something that is actually a file — package images, the CDN
-- that cdn_domain has been reserved for, support attachments at full size.
--
-- The deciding argument is backups. pgbackrest ships this database to
-- Helsinki every night and a restore has been proven. A bucket is outside
-- that, so choosing one means building and testing a second backup path, and
-- the thing nobody backs up is the thing that is eventually lost.
--
-- ─── Why a table and not a column on users ───────────────────────────────
--
-- users is read on every authentication. It should not carry image bytes
-- that almost no code path wants, and TOAST only hides that cost, it does not
-- remove it.
--
-- ON DELETE CASCADE is load-bearing rather than tidy. The privacy policy
-- promises that deleting an account deletes what we hold, and a file on a
-- disk somewhere keeps that promise only if somebody remembers to write the
-- code. A foreign key keeps it whether anybody remembers or not.

BEGIN;

CREATE TABLE user_avatars (
    user_id uuid PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,

    -- Always image/jpeg. The column exists so that changing format later is a
    -- migration rather than an archaeology exercise, not because anything
    -- writes a second value today.
    content_type text NOT NULL DEFAULT 'image/jpeg',

    -- The re-encoded image. Never the bytes the customer uploaded.
    --
    -- Re-encoding is the security of this feature, not a nicety. It is what
    -- stops the server storing and serving a file a stranger composed, and it
    -- discards EXIF — which carries GPS coordinates. Customers photograph
    -- themselves at home.
    bytes bytea NOT NULL,

    updated_at timestamptz NOT NULL DEFAULT now(),

    -- A ceiling the application also enforces. Two checks rather than one
    -- because the application can be bypassed by a future migration, a
    -- backfill, or somebody at a psql prompt, and sixty-four kilobytes of
    -- avatar is already eight times what the encoder should ever produce.
    CONSTRAINT user_avatars_size CHECK (octet_length(bytes) BETWEEN 1 AND 65536)
);

COMMENT ON TABLE user_avatars IS
    'Profile photos, re-encoded to 192x192 JPEG. Roughly 6 kB per row. '
    'In the database so that pgbackrest covers them and so that deleting an '
    'account deletes them.';

COMMENT ON COLUMN user_avatars.bytes IS
    'Re-encoded by the server, never the uploaded bytes. Re-encoding strips '
    'EXIF, including GPS.';

COMMIT;
