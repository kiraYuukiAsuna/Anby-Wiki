# 安全基线

## Production 配置

生产环境启动前必须满足以下前置条件：

- 公开注册默认关闭。需要受控创建账号时显式设置 `AUTH_REGISTRATION_ENABLED=true`；每个新账号会自动创建独立私人 Wiki 并成为其管理员，创建完成后应立即改回 `false`。
- `AUTH_DEV_HEADER_ENABLED=false`。外层提供 HTTPS 时必须设置 `SESSION_COOKIE_SECURE=true`；仅明文本地或封闭测试环境允许设为 `false`。
- `S3_ACCESS_KEY`、`S3_SECRET_KEY` 与 `MEILI_MASTER_KEY` 严禁沿用开发默认值或模板中的 `replace-with-*` 占位符，且长度至少为 12 个字符。

## 浏览器写请求

遵循 [ADR-0024](adr/0024-native-cross-origin-protection.md)，后端使用 Go 标准库 `http.CrossOriginProtection`，在认证与业务逻辑之前统一拦截非安全 HTTP 方法。注册、登录、退出与授权码兑换同样纳入保护，不以请求已携带 Cookie 或已登录为启用前提。

- 优先校验 `Sec-Fetch-Site`，仅放行 `same-origin` 与 `none`；同站点的其他端口或子域名均视为跨源，不放行 `same-site`。
- 缺少 Fetch Metadata 时，校验 `Origin` 的 Host 与当前请求 Host 一致；不匹配或 `Origin: null` 时返回结构化 `403`（`forbidden`）及请求 ID。
- 放行 `GET`、`HEAD`、`OPTIONS`；同时缺失两种浏览器来源头的 CLI、Worker 与 Server Component 请求继续按既有认证、角色授权与领域校验执行。
- 不配置来源白名单或路径豁免，也不信任客户端传入的 `X-Forwarded-Host`。生产 Nginx 保留公开 Host，Next.js 同源 rewrite 透传浏览器原始来源头。

Session Cookie 保持 `HttpOnly`、`Secure` 与 `SameSite=Lax`（本地 HTTP 开发环境关闭 `Secure`）。浏览器访问同源 API，不启用 CORS。WebSocket 的 `GET` 握手继续执行独立的 Origin 校验与页面权限检查。来源校验不能替代认证、授权，也不能免除读取接口保持无副作用的约束。

## 本地账号

- 用户名与邮箱规范化后在数据库分别设唯一约束；登录失败提示不区分账号不存在、密码错误或账号停用，防止账号枚举。
- 密码长度限定 12–128 字符，使用 Argon2id（64 MiB 内存、3 次迭代、并行度 2、16 字节随机 salt、32 字节密钥）生成带参数的哈希字符串落库，绝不在日志中输出密码或哈希。
- 账号注册、Actor 初始化、初始角色授予与首个 Session 创建在单个事务内原子完成；借助数据库 advisory lock 确保并发注册时仅首个账号获得管理员角色。
- Session 令牌由 32 字节 CSPRNG 生成，客户端仅持有 `HttpOnly` Cookie，数据库仅存其 SHA-256 摘要；退出登录时立即写入 `revoked_at`。
- 邮箱验证、密码找回、MFA 与登录设备管理尚未落地，详见 [待解决问题](OutstandingIssues.md)。

## URL 与渲染

- 编辑器外链、导入 URL 与 AST `external_link` 统一复用 `apps/web/lib/http-url.ts`，仅放行绝对 `http:`/`https:` 地址。
- AST 与 Citation 渲染层再次调用 `safeHttpUrl`，遇到异常或危险协议时降级为不可点击纯文本。
- 严禁将未校验 URL 直接写入 `href`。仅专用组件 `ServerRenderedDocument` 可挂载后端基于已校验 AST 逐值转义生成的 `rendered_html` 投影；严禁把用户原始 HTML、Prompt、Source 全文或任意 API 字符串传入 `dangerouslySetInnerHTML`。

## 应用边界控制

- 普通 API 请求体上限为 2 MiB；`/api/v1/import-jobs/uploads` 的 envelope 上限为 301 MiB，业务文件上限为 300 MiB，并同步受独立 Redis 限流桶、MIME/magic 校验、恶意签名扫描与内容哈希复核约束。
- `auth`、`upload`、`general` 三类流量由 Go + Redis 分别限流，超限返回 `429`；Redis 不可达时放行并记告警日志。
- Go API 自动清空 `X-Authenticated-User`、`X-Auth-Request-User`、`X-Remote-User`；除显式开启本地开发模式外，一并清空 `X-Actor-ID`。
- Web 与 API 分别输出 CSP、`nosniff`、`frame` 与 `referrer` 安全响应头；Web 额外设置 Permissions Policy，仅在 `localhost` 环境下为 Next.js HMR 保留 `unsafe-eval`。COOP/CORP 已依 ADR-0020 移除。
- Compose 本身不终结 TLS，因此应用层不发送 HSTS；当外层代理负责 HSTS 时，必须同步启用 `SESSION_COOKIE_SECURE=true`。

## 扫描与已知阻塞

`make security` 串联以下检查项：

- `go mod verify`
- `govulncheck v1.1.4`
- `npm audit --omit=dev --audit-level=high`
- `gitleaks v8.28.0`

2026-07-23 扫描检出并修复了 Go 侧三个漏洞：`GO-2026-5970`（`x/text`）、`GO-2026-4945`（`go-jose`）与 `GO-2026-4394`（`go.opentelemetry.io/otel/sdk`）。

2026-07-31 门禁检出并修复了 gRPC `GO-2026-6061` 与 OpenTelemetry `GO-2026-5158` 的可达调用链：

- gRPC 升级至 `v1.82.1`，OpenTelemetry Go v1 套件统一升级至 `v1.44.0`；
- `x/crypto`、`x/net`、`x/sys` 与 `genproto` 沿兼容依赖链同步更新；
- `govulncheck@latest` 与 CI 锁定的 `govulncheck v1.1.4` 均确认 0 个可达漏洞。

Web 安全依赖同步治理情况：

- Next.js 与 `eslint-config-next` 升级至 `16.4.3`，并通过受控 npm override 固定 PostCSS `8.5.25`、Sharp `0.35.5` 与 `source-map-js` `1.2.2`；
- Zod 升级至 `4.6.7`，修复超大受约束集合校验引发的内存耗尽漏洞；
- `shadcn` 移入 `devDependencies`；MCP/Hono、`shell-quote` 与 `brace-expansion` 均锁定至已修复版本；
- 针对 `brace-expansion` v5 变更 CommonJS 导出形态的问题，安装期幂等补丁脚本仅精准适配 ESLint 9 依赖的 `minimatch@3` 导入语句；遇到未知源码时主动报错并要求人工复核；
- npm 生产依赖通过 `npm audit --omit=dev --audit-level=high` 持续审计；`npm ci`、typecheck、Lint、OpenAPI 生成与 production build 均按 CI 流程分别验收。

当前 Go 构建基线为 `1.26.10`，核心安全依赖版本为 OpenTelemetry Go `1.45.0`、gRPC `1.83.1`、`golang.org/x/net` `0.62.0`、`golang.org/x/text` `0.43.0`。后续每次依赖变更均须以 `govulncheck` 的真实可达调用链扫描结果为准，不能仅凭版本号文字判定安全状态。

`.gitleaks.toml` 仅精确豁免 Next.js 的 `.next` 生成目录以及部署模板中的两个完整字面占位符，不豁免整个 `.env.example`，其余规则与源码均接受全量扫描。
