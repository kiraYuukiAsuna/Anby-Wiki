BEGIN;

DROP TABLE IF EXISTS oauth_ws_ticket;
DROP TABLE IF EXISTS oauth_refresh_token;
DROP TABLE IF EXISTS oauth_access_token;
DROP TABLE IF EXISTS oauth_authorization_code;
DROP TABLE IF EXISTS oauth_grant;
DROP TABLE IF EXISTS oauth_client;
DROP TABLE IF EXISTS oauth_signing_key;

ALTER TABLE system_runtime_config
    DROP CONSTRAINT IF EXISTS system_runtime_config_ttl_order_check,
    DROP COLUMN IF EXISTS refresh_token_ttl_seconds,
    DROP COLUMN IF EXISTS access_token_ttl_seconds;

COMMIT;
