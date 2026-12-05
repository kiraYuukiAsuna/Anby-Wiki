BEGIN;

ALTER TABLE system_runtime_config
    ADD COLUMN access_token_ttl_seconds integer NOT NULL DEFAULT 28800
        CHECK (access_token_ttl_seconds BETWEEN 300 AND 604800),
    ADD COLUMN refresh_token_ttl_seconds integer NOT NULL DEFAULT 604800
        CHECK (refresh_token_ttl_seconds BETWEEN 3600 AND 31536000),
    ADD CONSTRAINT system_runtime_config_ttl_order_check
        CHECK (refresh_token_ttl_seconds >= access_token_ttl_seconds);

CREATE TABLE oauth_signing_key (
    kid                    text        PRIMARY KEY,
    algorithm              text        NOT NULL CHECK (algorithm = 'ES256'),
    public_jwk_json        jsonb       NOT NULL,
    private_key_ciphertext text        NOT NULL,
    status                 text        NOT NULL DEFAULT 'active'
                                       CHECK (status IN ('active', 'verify_only', 'retired')),
    created_at             timestamptz NOT NULL DEFAULT now(),
    retired_at             timestamptz
);

CREATE UNIQUE INDEX oauth_signing_key_single_active_idx
    ON oauth_signing_key (status) WHERE status = 'active';

CREATE TABLE oauth_client (
    client_id      text        PRIMARY KEY CHECK (char_length(client_id) BETWEEN 3 AND 64),
    name           text        NOT NULL CHECK (char_length(name) BETWEEN 1 AND 120),
    description    text        NOT NULL DEFAULT '',
    client_type    text        NOT NULL CHECK (client_type IN ('public', 'confidential')),
    secret_hash    bytea,
    secret_prefix  text        NOT NULL DEFAULT '',
    redirect_uris  text[]      NOT NULL DEFAULT '{}',
    allowed_scopes text[]      NOT NULL DEFAULT '{}',
    allowed_grants text[]      NOT NULL DEFAULT '{}',
    is_first_party boolean     NOT NULL DEFAULT false,
    status         text        NOT NULL DEFAULT 'active'
                               CHECK (status IN ('active', 'disabled')),
    created_by     uuid        REFERENCES actor (id) ON DELETE SET NULL,
    created_at     timestamptz NOT NULL DEFAULT now(),
    updated_at     timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT oauth_client_secret_check CHECK (
        (client_type = 'public' AND secret_hash IS NULL) OR
        (client_type = 'confidential' AND secret_hash IS NOT NULL)
    )
);

INSERT INTO oauth_client (
    client_id, name, description, client_type, secret_hash, secret_prefix,
    redirect_uris, allowed_scopes, allowed_grants, is_first_party, status
) VALUES (
    'anby-web',
    'Anby Wiki Web',
    '内置第一方 Web 应用客户端',
    'public',
    NULL,
    '',
    '{}',
    ARRAY['wiki:read', 'wiki:write', 'account:manage', 'cli:manage', 'admin:manage'],
    ARRAY['authorization_code', 'refresh_token'],
    true,
    'active'
), (
    'anby-cli',
    'Anby Wiki CLI',
    '内置第一方命令行与 Agent 客户端',
    'public',
    NULL,
    '',
    ARRAY['http://127.0.0.1/callback', 'http://localhost/callback', 'urn:ietf:wg:oauth:2.0:oob'],
    ARRAY['wiki:read', 'wiki:write'],
    ARRAY['authorization_code', 'refresh_token'],
    true,
    'active'
)
ON CONFLICT (client_id) DO NOTHING;

CREATE TABLE oauth_grant (
    id           uuid        PRIMARY KEY,
    client_id    text        NOT NULL REFERENCES oauth_client (client_id) ON DELETE CASCADE,
    actor_id     uuid        NOT NULL REFERENCES actor (id),
    issued_by    uuid        REFERENCES actor (id) ON DELETE SET NULL,
    label        text        NOT NULL DEFAULT '',
    scope        text        NOT NULL DEFAULT '',
    user_agent   text        NOT NULL DEFAULT '',
    mfa_verified boolean     NOT NULL DEFAULT false,
    last_seen_at timestamptz NOT NULL DEFAULT now(),
    expires_at   timestamptz NOT NULL,
    revoked_at   timestamptz,
    created_at   timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT oauth_grant_expiry_check CHECK (expires_at > created_at)
);

CREATE INDEX oauth_grant_actor_active_idx
    ON oauth_grant (actor_id, expires_at) WHERE revoked_at IS NULL;
CREATE INDEX oauth_grant_client_idx ON oauth_grant (client_id, actor_id);
CREATE INDEX oauth_grant_expires_idx ON oauth_grant (expires_at);

CREATE TABLE oauth_authorization_code (
    id                    uuid        PRIMARY KEY,
    code_hash             bytea       NOT NULL UNIQUE,
    client_id             text        NOT NULL REFERENCES oauth_client (client_id) ON DELETE CASCADE,
    actor_id              uuid        NOT NULL REFERENCES actor (id),
    issued_by             uuid        REFERENCES actor (id) ON DELETE SET NULL,
    label                 text        NOT NULL DEFAULT '',
    redirect_uri          text        NOT NULL,
    scope                 text        NOT NULL DEFAULT '',
    code_challenge        text        NOT NULL DEFAULT '',
    code_challenge_method text        NOT NULL DEFAULT ''
                                      CHECK (code_challenge_method IN ('', 'S256')),
    state                 text        NOT NULL DEFAULT '',
    mfa_verified          boolean     NOT NULL DEFAULT false,
    expires_at            timestamptz NOT NULL,
    used_at               timestamptz,
    created_at            timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT oauth_authorization_code_expiry_check CHECK (expires_at > created_at)
);

CREATE INDEX oauth_authorization_code_actor_idx
    ON oauth_authorization_code (actor_id, expires_at) WHERE used_at IS NULL;
CREATE INDEX oauth_authorization_code_expires_idx
    ON oauth_authorization_code (expires_at);

CREATE TABLE oauth_access_token (
    id           uuid        PRIMARY KEY,
    grant_id     uuid        NOT NULL REFERENCES oauth_grant (id) ON DELETE CASCADE,
    token_hash   bytea       NOT NULL UNIQUE,
    token_prefix text        NOT NULL DEFAULT '',
    actor_id     uuid        NOT NULL REFERENCES actor (id),
    client_id    text        NOT NULL REFERENCES oauth_client (client_id) ON DELETE CASCADE,
    scope        text        NOT NULL DEFAULT '',
    expires_at   timestamptz NOT NULL,
    revoked_at   timestamptz,
    created_at   timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT oauth_access_token_expiry_check CHECK (expires_at > created_at)
);

CREATE INDEX oauth_access_token_grant_idx ON oauth_access_token (grant_id);
CREATE INDEX oauth_access_token_actor_active_idx
    ON oauth_access_token (actor_id, expires_at) WHERE revoked_at IS NULL;
CREATE INDEX oauth_access_token_expires_idx ON oauth_access_token (expires_at);

CREATE TABLE oauth_refresh_token (
    id             uuid        PRIMARY KEY,
    grant_id       uuid        NOT NULL REFERENCES oauth_grant (id) ON DELETE CASCADE,
    token_hash     bytea       NOT NULL UNIQUE,
    token_prefix   text        NOT NULL DEFAULT '',
    actor_id       uuid        NOT NULL REFERENCES actor (id),
    client_id      text        NOT NULL REFERENCES oauth_client (client_id) ON DELETE CASCADE,
    scope          text        NOT NULL DEFAULT '',
    replaced_by_id uuid        REFERENCES oauth_refresh_token (id) ON DELETE SET NULL,
    expires_at     timestamptz NOT NULL,
    used_at        timestamptz,
    revoked_at     timestamptz,
    created_at     timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT oauth_refresh_token_expiry_check CHECK (expires_at > created_at)
);

CREATE INDEX oauth_refresh_token_grant_idx ON oauth_refresh_token (grant_id);
CREATE INDEX oauth_refresh_token_expires_idx ON oauth_refresh_token (expires_at);

CREATE TABLE oauth_ws_ticket (
    ticket_hash bytea       PRIMARY KEY,
    grant_id    uuid        NOT NULL REFERENCES oauth_grant (id) ON DELETE CASCADE,
    actor_id    uuid        NOT NULL REFERENCES actor (id),
    wiki_id     uuid        NOT NULL REFERENCES wiki_site (id),
    page_id     uuid        NOT NULL REFERENCES page (id) ON DELETE CASCADE,
    expires_at  timestamptz NOT NULL,
    used_at     timestamptz,
    created_at  timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT oauth_ws_ticket_expiry_check CHECK (expires_at > created_at)
);

CREATE INDEX oauth_ws_ticket_expires_idx ON oauth_ws_ticket (expires_at);

COMMIT;
