-- 0009 — store the idempotent response verbatim
--
-- A correction to 0006, which made response_body jsonb.
--
-- jsonb is a parsed representation, not the bytes that were sent. PostgreSQL
-- reorders keys, drops whitespace and collapses duplicates, so a response
-- stored as
--
--     {"id":"ord_1","status":"awaitingPayment"}
--
-- comes back as
--
--     {"id": "ord_1", "status": "awaitingPayment"}
--
-- API.md section 1.6 is specific: "return the stored response verbatim, with
-- the original status code". Semantically the two are the same JSON, and the
-- app would not notice — but "verbatim" is the contract, and a store that
-- quietly rewrites what it was given is the wrong shape for a replay.
--
-- text rather than bytea because responses are UTF-8 JSON and a person
-- reading this table while chasing a double-charge should be able to see
-- what was actually returned.

BEGIN;

ALTER TABLE idempotency_keys
    ALTER COLUMN response_body TYPE text
    USING response_body::text;

COMMENT ON COLUMN idempotency_keys.response_body IS
    'The exact bytes returned the first time, replayed unchanged on a retry. '
    'Not jsonb: that would reorder keys and change whitespace, and API.md '
    'section 1.6 asks for the response verbatim.';

COMMIT;
