-- 0008 — store the access code so the customer can read it back
--
-- A correction to 0003, which kept only an HMAC of the code.
--
-- A one-way hash is the safer instinct, and it is wrong here. There is no
-- password, so the code is the whole credential, and API.md section 2.4
-- requires it to be readable:
--
--     "it is returned on every fetch of the card. The customer needs to be
--      able to read it back."
--
-- Without it, a customer who reinstalls the app or moves to a new phone
-- loses internet they have already paid for. Rotation is a recovery path,
-- but making it the only one turns every new handset into a support call.
--
-- So: encrypted, not hashed, with a key that lives outside the database.
--
-- Three columns, three jobs, two different keys:
--
--     code_lookup     HMAC   find the row              authentication
--     code_mac        HMAC   verify what was typed     authentication
--     code_encrypted  AES    show the owner the code   never on that path
--
-- A stolen backup, a leaked dump or SQL injection yields nothing, because
-- the key is not in the database. A full compromise of a running server does
-- yield the codes — but that attacker can also mint cards and read the
-- traffic, so the codes are not what is lost that day.

BEGIN;

ALTER TABLE cards
    ADD COLUMN code_encrypted bytea;

COMMENT ON COLUMN cards.code_encrypted IS
    'AES-GCM, keyed separately from code_mac and code_lookup. Read only to '
    'show a customer their own code. The authentication path compares HMACs '
    'and never decrypts this, so a RADIUS packet cannot cause the encryption '
    'key to be touched.';

-- Nullable, because a card issued before this migration has no stored code.
-- Those cards still authenticate — code_mac is untouched — but their owner
-- cannot read the code back and has to rotate it. Refusing to make the
-- column NOT NULL is what keeps that a degraded case rather than an outage.

COMMIT;
