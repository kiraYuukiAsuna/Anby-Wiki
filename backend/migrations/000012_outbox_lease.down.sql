BEGIN;

ALTER TABLE outbox_event DROP COLUMN lease_id;

COMMIT;
