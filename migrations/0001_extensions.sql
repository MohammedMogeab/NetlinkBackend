-- 0001 — extensions
--
-- Migrations are forward-only. We never roll one back in production; we write
-- a new migration that corrects the last one. Rolling back a schema while
-- customers are connected is a fantasy.

BEGIN;

-- TimescaleDB. Turns usage_events into a table split by time, with automatic
-- compression and pre-calculated totals. This is what stops reports from
-- reading millions of rows.
CREATE EXTENSION IF NOT EXISTS timescaledb;

-- For the hash-chained audit log and the code HMAC.
CREATE EXTENSION IF NOT EXISTS pgcrypto;

COMMIT;
