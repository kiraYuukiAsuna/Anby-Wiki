BEGIN;

ALTER TABLE dataset_view DROP CONSTRAINT dataset_view_config_keys_check;
ALTER TABLE dataset_view DROP CONSTRAINT dataset_view_view_type_check;

-- The previous release already accepts sorts and groups, including multi-field views.
UPDATE dataset_view
SET config_json = config_json || jsonb_build_object('view_mode', view_type),
    view_type = CASE WHEN view_type = 'gallery' THEN 'cards' ELSE 'table' END
WHERE view_type NOT IN ('table', 'cards', 'chart');

ALTER TABLE dataset_view ADD CONSTRAINT dataset_view_view_type_check
    CHECK (view_type IN ('table', 'cards', 'chart'));

COMMIT;
