# ADR-0026：OAuth 2.0 授权服务器与全端 Bearer 鉴权

- 状态：已接受
- 日期：2026-12-05

## 背景

既有认证体系采用固定 24 小时过期、无自动续期的浏览器 Session Cookie（`anby_session`），CLI 使用独立的长效令牌与兑换接口，且不支持标准 OAuth 2.0 第三方客户端授权流程。为了统一 Web、CLI 与第三方应用/Agent 的鉴权体系、支持无感续期与在线管理令牌有效期，并将认证边界彻底收敛到标准 OAuth 2.0 `Authorization: Bearer`，需要建立内建 OAuth 2.0 Authorization Server 并移除认证 Cookie。

## 决策

1. **内建标准 OAuth 2.0 Authorization Server**：
   - 保留本地账号密码（Argon2id）、TOTP MFA 与恢复码、邮箱验证与密码重置，以及独立系统管理员体系（ADR-0019 / ADR-0025）。
   - 提供 RFC 8414 元数据发现（`GET /.well-known/oauth-authorization-server`）、RFC 7517 公钥发现（`GET /.well-known/jwks.json`）、标准授权同意页（`GET /oauth/authorize` 配合 `GET/POST /api/v1/oauth/authorize`）、RFC 6749 令牌端点（`POST /oauth/token`）、RFC 7009 吊销端点（`POST /oauth/revoke`）与 RFC 7662 自省端点（`POST /oauth/introspect`）。
   - 授权码模式强制 PKCE `S256`（对 HTTP/loopback 回调强制；内置第一方 `anby-cli` 在 `/settings/cli` 生成的 `urn:ietf:wg:oauth:2.0:oob` 一次性高熵授权码走同一授权码表与 `/oauth/token` 兑换路径）。
   - 支持在 `/admin` 系统管理台注册与管理 OAuth Client（`public` / `confidential`、回调地址、允许的 Scope、密钥轮换与停用/删除）；内置第一方客户端 `anby-web` 与 `anby-cli` 不可删除或停用。

2. **标准 JWT Access Token + 服务端状态核验 + 不透明 Refresh Token 轮换**：
   - Access Token 采用 RFC 9068 `at+jwt` 格式，使用 ES256（ECDSA P-256 + SHA-256）签名，签名私钥经 `AI_CONFIG_MASTER_KEY` 的 AES-256-GCM（独立 AAD `anby-wiki/oauth-signing-key/v1/<kid>`）持久化于 `oauth_signing_key`，多实例共享密钥并自动按 `kid` 刷新公钥缓存。
   - JWT 不缓存角色或页面权限；每次请求除验证 ES256 签名与有效期外，仍在数据库核验 `oauth_access_token`、`oauth_grant`、`oauth_client`、MFA 一致性及实时 `actor`/`local_account`/`actor_role`/`page_share` 状态，确保即时吊销与实时授权不变式继续成立。
   - Refresh Token 为高熵不透明令牌（仅存 SHA-256 哈希），每次刷新强制执行 **Refresh Token Rotation** 并检测重放：已消费 Refresh Token 再次提交时立即吊销整个 `oauth_grant` 家族及其下全部 Access/Refresh Token。

3. **令牌有效期由系统管理台在线配置**：
   - 移除 `SESSION_TTL`、`SESSION_COOKIE_NAME`、`SESSION_COOKIE_SECURE` 环境变量。
   - 在 `system_runtime_config` 增加 `access_token_ttl_seconds`（默认 28800 秒 = 8 小时，范围 300–604800）与 `refresh_token_ttl_seconds`（默认 604800 秒 = 7 天，范围 3600–31536000，且须 `>= access_token_ttl_seconds`）。
   - 系统管理员在 `/admin` 经密码与 MFA 重认证后修改，并记录安全审计事件。

4. **全端统一 `Authorization: Bearer`，彻底移除认证 Cookie**：
   - 后端认证中间件仅解析 `Authorization: Bearer <jwt>`（开发/测试环境保留显式开启的 `X-Actor-ID`）与 `X-Wiki-ID` 请求头，不再签发或读取认证 Cookie。
   - 账号安全写入（`/api/v1/account/security`）、系统管理（`/api/v1/system/*`）、CLI 授权码与机器 Actor 管理仅接受第一方 Web 人类令牌（`client_id = anby-web` 且具备对应 Scope），拒绝 CLI 或第三方客户端令牌。
   - Web 前端统一持有与自动单飞刷新 Bearer Token（跨标签页通过 Web Locks 与 `storage` 事件同步），不再使用 Next.js Cookie 路由代理与 SSR Cookie 转发；原私有 SSR 页面改为客户端经统一 API 客户端按 Bearer 加载。
   - 协同编辑 WebSocket 为浏览器新增一次性短效票据接口（`POST /api/v1/pages/{id}/collaboration/tickets`，30 秒单次消费并绑定 `page_id`、`wiki_id` 与 `grant_id`），CLI 仍可直接通过 WS 握手头携带 `Authorization: Bearer`；协作连接运行期同步核验 `oauth_grant` 未被吊销。
   - 服务端渲染 HTML 中的私有媒体与文件直链（`/api/v1/assets/revisions/{id}/content`）在客户端渲染前改写为延迟属性，由客户端经 Bearer API 拉取并挂载 `blob:` URL；资产内容响应改为 `Cache-Control: private, max-age=31536000, immutable`。

5. **CLI 统一接入 OAuth 2.0**：
   - `anby-wiki` 统一通过 `POST /oauth/token` 兑换授权码与自动静默刷新 `refresh_token`，通过 `POST /oauth/revoke` 退出并吊销授权；支持标准 `auth login`（本地回环回调 + PKCE S256）与无头环境 `auth exchange --code`。

## 影响

- 取代 ADR-0010 / ADR-0019 中关于浏览器 `HttpOnly` Session Cookie 与独立长效 CLI Token 的实现细节；ADR-0019 的本地账号/私人 Wiki 与 ADR-0024 的 `http.CrossOriginProtection` 及 ADR-0025 的 MFA/重认证/独立系统管理员边界继续保留。
- 新增 `000008_oauth2_authorization_server.{up,down}.sql` 与 `000009_drop_legacy_auth_tables.{up,down}.sql` 迁移（移除 `auth_session`、`cli_authorization_code`、`cli_access_token` 旧表），同步更新 `infra/deploy/.env.example` 中的 `MIGRATION_EXPECTED_VERSION=9` 与 `scripts/backup/postgres-authority-snapshot.sh`。
- 更新 `contracts/openapi/openapi.yaml` 并重新生成 `contracts/generated/typescript`，移除 `sessionCookie` 与 `cliBearer` 安全方案，统一为 OAuth 2.0 Bearer。
- 宿主机 Nginx 配置与 Next.js rewrites 同步将 `/.well-known/oauth-authorization-server`、`/.well-known/jwks.json` 与 `/oauth/{token,revoke,introspect}` 路由至 Go API，`/oauth/authorize` 由 Web 提供授权同意页。
