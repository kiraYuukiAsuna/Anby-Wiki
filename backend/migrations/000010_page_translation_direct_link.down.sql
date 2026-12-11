BEGIN;

ALTER TABLE page_translation
    DROP CONSTRAINT IF EXISTS page_translation_event_or_done_check;

DELETE FROM page_translation
WHERE event_id IS NULL;

ALTER TABLE page_translation
    ALTER COLUMN event_id SET NOT NULL;

COMMIT;
