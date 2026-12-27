# ADR-0011：Web 与网关安全基线

- 状态：部分被 [ADR-0016](0016-early-stage-deployment-simplification.md) 和 [ADR-0020](0020-remove-origin-csrf-and-cross-origin-headers.md) 取代；Cookie 会话部分被 [ADR-0026](0026-oauth2-authorization-server-and-bearer-auth.md) 取代
- 日期：2026-07-23
- Task：M7-T03

## 背景

M7-T02 已建立 `HttpOnly` 服务端 Session，但 `SameSite` 无法单独替代写请求来源校验；与此同时，外部 URL 会经由编辑器、导入流程与证据数据流入浏览器，Next.js 与 Nginx 也需要统一的安全响应头、请求体大小限制、限流及供应链安全门禁。

## 决策

1. 携带 Session Cookie 的 `POST` / `PUT` / `PATCH` / `DELETE` 请求必须经过 API 的 `BrowserWriteGuard` 来源校验：优先检查 `Origin`，缺失时回退从 `Referer` 提取 origin，并要求与 `TRUSTED_ORIGINS` 精确匹配。
2. `TRUSTED_ORIGINS` 严禁通配符、userinfo、path、query 与 fragment。生产环境必填且仅允许 HTTPS；开发环境可显式配置精确的 HTTP `localhost` origin。
3. 未携带 Session Cookie 的 development/test `X-Actor-ID` 请求不走 Cookie CSRF 规则。该例外在生产环境严禁开启，且 Nginx 边界会清空所有受信身份头。
4. Web 侧统一使用 `httpUrlSchema` / `safeHttpUrl` 仅接受绝对 HTTP(S) URL。AST、编辑器与导入表单共用同一份 Zod 规则；AST 与 Citation 渲染阶段再次校验，失败则降级为不可点击纯文本。
5. Next.js 通过 Next 16 `headers()` 下发 CSP、`nosniff`、`frame`、`referrer`、Permissions Policy 及跨源隔离响应头；Nginx 在边界层同步兜底，并按 Host 区分开发态 CSP；HSTS 仅在 Nginx 自身终结 HTTPS 时下发。
6. Nginx 将普通 API 请求体限制为 2 MiB、导入上传入口限制为 11 MiB，业务层继续限制文件内容上限 10 MiB；`auth`、`upload`、`general` 三类接口使用独立的 IP 限流桶。
7. 生产环境启动校验拒绝已知的开发/占位 S3 Secret、过短 Secret、明文 HTTP OIDC，以及空或弱 OIDC Client Secret。
8. CI 锁定 `govulncheck v1.1.4`、`gitleaks v8.28.0`，并执行 `go mod verify` 与 `npm audit --omit=dev --audit-level=high`。真实漏洞严禁加白；`gitleaks` 仅允许对已确认误报配置精确路径豁免。

## 取舍

- Origin 校验不引入前端 Token 状态，契合同源 API 与 `HttpOnly` Session 架构；非浏览器 Cookie 客户端须显式附带可信 `Origin`/`Referer`，或改用后续的非 Cookie 认证方式。
- 静态 CSP 为兼容 Next.js 当前内联 bootstrap 脚本保留 `script-src 'unsafe-inline'`；后续可通过每请求 nonce 进一步收紧，但需权衡强制动态渲染对缓存的影响。
- IP 限流定位为边界防护而非业务配额；多副本部署若需全局配额，应另行引入共享限流服务。
- 安全扫描作为硬性阻断门禁；在上游尚未提供兼容修复前，发布保持阻塞，绝不通过下调 audit level 放行。

## 后续修订

ADR-0022 为支撑复杂 PDF 双轨解析，将导入文件上限提升至 300 MiB，并同步将 API 与 Nginx 的 multipart envelope 上限提升至 301 MiB。独立的 `upload` 限流桶、MIME/magic 校验、恶意签名扫描、对象存储哈希及 Worker 二次复核保持不变；本 ADR 原定的 10/11 MiB 限额不再适用。
