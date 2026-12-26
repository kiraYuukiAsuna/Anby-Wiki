# 安全基线

## Production 配置

production 启动前必须满足：

- 公开注册由系统管理台 `/admin`（持久化于 `system_runtime_config`）在线控制；
  `AUTH_REGISTRATION_ENABLED` 仅作为数据库尚未写入运行配置时的初始默认值。一键部署完成引导账号初始化后自动关闭公开注册，每个新账号创建独立私人 Wiki 并成为其管理员。
- `AUTH_DEV_HEADER_ENABLED=false`。全站采用纯前端 OAuth 2.0 Bearer 认证，不依赖认证 Cookie；公网生产仍必须在外层代理提供 HTTPS，防止 Bearer Token 与登录凭据明文传输。
- `S3_ACCESS_KEY`/`S3_SECRET_KEY`、`MEILI_MASTER_KEY` 与 `AI_KERNEL_INTERNAL_TOKEN` 不使用开发值或模板中的 `replace-with-*` 占位值；机密长度至少 12 字符。`AI_CONFIG_MASTER_KEY` 必须为 32 字节随机密钥的 base64（通过独立 AAD 的 AES-256-GCM 加密 AI Provider 密钥、OAuth ES256 签名私钥、TOTP 密钥与系统 SMTP 密码）。

## 浏览器写请求（CSRF 防护）

[ADR-0024](adr/0024-native-cross-origin-protection.md) 使用 Go 标准库
`http.CrossOriginProtection`，在认证与业务处理前统一保护非安全方法。
注册、登录、退出、`/oauth/token`、`/oauth/revoke` 和 `/oauth/introspect` 同样受校验，不以已有认证身份作为启用条件。

- 优先检查 `Sec-Fetch-Site`，只允许 `same-origin` 和 `none`；同站点的其他端口或
  子域属于不同来源，不放行 `same-site`。
- 缺少 Fetch Metadata 时，比较 `Origin` 的 Host 与请求 Host；不匹配或 `null`
  Origin 返回结构化 `forbidden/403` 和请求 ID。
- GET、HEAD、OPTIONS 允许；两种来源头均缺失的 CLI、Worker 与后端第三方客户端
  调用继续执行认证、Scope/角色授权和领域校验。
- 不配置来源白名单或路径绕过，不使用客户端提供的 `X-Forwarded-Host` 放行请求。
  生产 Nginx 保留公开 Host，Next.js 同源 rewrite 保留浏览器来源头。

全站按 [ADR-0026](adr/0026-oauth2-authorization-server-and-bearer-auth.md) 使用纯
`Authorization: Bearer` 认证（`fetch` 设为 `credentials: "omit"`），无认证 Cookie。浏览器访问同源 API，不启用 CORS。WebSocket 握手使用独立 Origin 校验、
页面权限校验，以及 30 秒一次性 Ticket（浏览器）或 Bearer Token（CLI）。私有媒体内容
接口强制核验目标资产所属 Wiki 或页面分享权限，响应 `Cache-Control: private, max-age=31536000, immutable`，由前端经 Bearer 拉取为
`blob:` URL 渲染。搜索查询严格校验 Wiki 归属并在分页前按当前身份可读页面集合过滤。来源校验不替代认证、授权或读取方法的无副作用约束。

## 本地账号、MFA 与系统管理

详见 [ADR-0025](adr/0025-account-security-and-system-administration.md) 与
[账号安全与系统管理](AccountSecurity.md)：

- 用户名和邮箱规范化后分别做数据库唯一约束；登录与密码恢复响应均不区分账号是否存在、密码错误或账号停用，防止账号枚举。
- 密码要求 12–128 个字符，使用 Argon2id（64 MiB、3 次迭代、并行度 2、16-byte 随机 salt、32-byte key）保存带参数哈希字符串，不记录明文密码或哈希。
- 注册、Actor 创建、初始角色和首个 OAuth 授权（`anby-web`）在同一事务中完成；数据库 advisory lock 保证并发注册安全性。
- **OAuth 2.0 令牌与签名**：Access Token 采用 ES256（ECDSA P-256）签名的 RFC 9068 `at+jwt`（私钥经 `AI_CONFIG_MASTER_KEY` 加密存库，公钥经 `/.well-known/jwks.json` 暴露），服务端每次请求实时核验签名、数据库 `oauth_access_token` / `oauth_grant` / `oauth_client` 状态、MFA 一致性与实时角色权限（不在 JWT 中缓存角色）；Refresh Token 为高熵不透明随机值，仅保存 SHA-256，严格单次轮换，检测到旧 Refresh Token 重放时立即吊销整个 Grant 家族。Access/Refresh Token 有效期由系统管理员在 `/admin` 在线配置（默认 8 小时 / 7 天）。
- **TOTP MFA 与恢复码**：采用 RFC 6238（SHA-1、6 位、30 秒时间步，容许前后 1 步），持久记录最后消费时间步以拒绝重放；启用 MFA 的账号密码登录仅签发 5 分钟、最多 5 次尝试的 MFA challenge。绑定时生成 10 个一次性恢复码（各 80 位随机熵，仅存哈希，单次事务消费，重新生成使旧码失效）。
- **邮箱验证与密码恢复**：验证链接（30 分钟有效）与恢复令牌（15 分钟有效）为 256 位随机值，数据库仅保存 SHA-256，通过 URL fragment 传递并仅在 `POST` 确认时消费；每账号每类邮件限每分钟 1 次、每日 20 次。密码恢复仅限已验证邮箱，且保留已有 MFA 第二凭证要求。
- **重认证、安全冷却与凭证吊销**：个人中心安全写入、OAuth 授权确认与 `/admin` 系统配置修改仅接受第一方 Web OAuth Bearer 令牌（`client_id = anby-web` 且具备对应 Scope，拒绝 CLI、第三方 OAuth 客户端或开发头），并强制重新验证当前密码及已启用的 MFA；连续 5 次验证失败锁定安全操作 10 分钟。修改/重置密码、确认邮箱变更、启停 MFA 或撤销全部授权时，原子吊销所有 OAuth Grant、Access/Refresh Token、WS Ticket 及本人与所属机器 Actor 的待兑换授权码。
- **独立系统管理员（`local_account.system_admin`）**：独立于 Wiki 管理员，管理全站注册开关、OAuth 2.0 令牌有效期、第三方 OAuth 客户端、强制 TLS/STARTTLS 的 SMTP 配置与安全审计（初始 `admin` 权限不可撤销）；系统管理员不能绕过用户 MFA、代改密码或读取他人私人 Wiki。

## URL 与渲染

- 编辑器外链、导入 URL、AST `external_link` 共用 `apps/web/lib/http-url.ts`，只接受绝对 `http:`/`https:`。
- AST 和 Citation 渲染再次调用 `safeHttpUrl`；异常或危险协议降级为不可点击文本。
- 禁止直接把未校验 URL 写入 `href`。只有专用 `ServerRenderedDocument` 可挂载
  后端从已校验 AST 生成并逐值转义的 `rendered_html` 投影；不得把用户原始 HTML、
  Prompt、Source 全文或任意 API 字符串交给 `dangerouslySetInnerHTML`。

## 应用边界控制与客户端 IP 识别

- 普通 API 请求体上限 2 MiB；`/api/v1/import-jobs/uploads` envelope 上限 301 MiB，
  业务文件上限为 300 MiB。上传受独立 Redis 速率桶、MIME/magic、恶意签名和内容哈希复核约束。
- auth、upload、general API 由 Go + Redis 固定窗口分别限流，超限返回 429 与 `Retry-After`；Redis 不可达时放行并记录告警。
- **右侧可信代理链（`TRUSTED_PROXY_IPS`）**：限流与请求源客户端 IP 默认取直连对端地址；仅当直连对端精确匹配 `TRUSTED_PROXY_IPS`（不支持 CIDR 网段）时，按从右往左顺序扫描 `X-Forwarded-For` 并取首个非可信代理地址，畸形转发链回退直连对端，统一归一化 IPv6/IPv4 映射表示。
- Go API 清空 `X-Authenticated-User`、`X-Auth-Request-User`、`X-Remote-User`；除显式本地开发模式外也清空 `X-Actor-ID`。
- Web 与 API 分别设置 CSP、nosniff、frame 和 referrer 头；Web 另设置 Permissions Policy，localhost CSP 仅为 Next HMR 保留 `unsafe-eval`。COOP/CORP 按 ADR-0020 不启用。
- Compose 不终结 TLS，因此应用不发送 HSTS；由外层 TLS 边界负责 HTTPS 与 HSTS。

## 依赖与密钥扫描门禁

`make security` 执行：

- `go mod verify`
- `govulncheck v1.1.4`
- `npm audit --omit=dev --audit-level=high`
- `gitleaks v8.28.0`

当前依赖安全基线：

- Go 构建基线为 `1.26.10`（含 `golang.org/x/net v0.62.0`、`golang.org/x/text v0.43.0`、gRPC `v1.83.1`、OpenTelemetry Go `v1.45.0`），以 `govulncheck` 实际可达调用链零漏洞作为阻断门禁。
- Web 基于 Next.js `16.4.6` 与 Zod `4.6.7`，在 `apps/web/package.json` 的 `overrides` 中固定已修复的 `postcss`、`sharp`、`source-map-js`、`nanoid`、`shell-quote`、`@hono/node-server`、`@modelcontextprotocol/sdk` 与 `brace-expansion`（含针对 `minimatch@^3` 的 `1.1.12` 作用域覆盖），`npm audit --omit=dev --audit-level=high` 零高危/严重漏洞。
- `.gitleaks.toml` 仅精确豁免 Next `.next` 本地生成目录与部署模板中的完整字面占位值，源码与其余模板项全量扫描。
