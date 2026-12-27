# ADR-0010：OIDC 与服务端会话

状态：已接受（M7-T02；OIDC 部分被 [ADR-0016](0016-early-stage-deployment-simplification.md) 取代，Cookie 会话部分被 [ADR-0026](0026-oauth2-authorization-server-and-bearer-auth.md) 取代）
日期：2026-07-23

## 背景

P0 Beta 需要接入真实身份认证系统，将外部用户稳定映射为领域 Actor，以取代 Handler 直接读取 `X-Actor-ID` 的过渡方案。认证设计既不能将 IdP Token 暴露给浏览器，也不能让权限缓存延迟角色撤销、Actor 停用或页面保护变更的生效。

## 决策

- 采用通用 OpenID Connect Discovery 与 Authorization Code 流程，强制开启 PKCE `S256`、`state` 与 `nonce`。
- `state` 绑定至一个 `HttpOnly`、`SameSite=Lax` 的短期浏览器 Cookie；登录事务一次性消费，默认 10 分钟过期。
- ID Token 使用 Discovery 获取的签名公钥与 Client ID 校验，仅在验证通过后采信 `iss`、`sub` 与显示名。
- `(issuer, subject)` 经由 `external_identity` 唯一映射到一个 `human` Actor。身份映射与 Session 创建均通过 `internal/auth.Service` 在事务内完成，HTTP Handler 不直接写权威表。
- 浏览器仅持有高熵不透明 Session Cookie，数据库只存令牌的 SHA-256 哈希；Cookie 设置 `HttpOnly`、`SameSite=Lax`，生产环境强制 `Secure`。服务端不持久化 Access Token 或 ID Token。
- 认证中间件将 `ActorID`、Actor 类型与认证方式写入请求 Context，写接口 Handler 只从 Context 读取 Actor。
- Session 不缓存 Role、权限、PageProtection 或授权版本号。`AuthorizationService` 在每次鉴权时实时查询 `Actor`、`ActorRole` 与 `PageProtection`，确保角色撤销、页面保护调整在下一次鉴权即时生效，Actor 停用与 Session 吊销在下一个请求即时生效。
- `X-Actor-ID` 仅保留为显式开启的 development/test 调试适配器；生产配置开启该项时拒绝启动，且生产环境强制要求 OIDC 与 Secure Cookie。
- 认证日志仅记录稳定错误类别与 `request_id`，绝不记录 Token、授权码、`state`、`nonce`、PKCE verifier、`issuer`/`subject`、邮箱或显示名。
- 浏览器协议统一收口于 `/api/v1/auth`：`GET login` 发起 OIDC 跳转，`GET callback` 建立 Session，`GET session` 返回当前 Actor 的 `actor_id`、`actor_type`、`display_name`、`method`，`POST logout` 吊销 Session 并清除 Cookie。
- OpenAPI 与生成客户端不暴露 Actor ID 入参。Web 端通过 SWR 读取 Session，写请求仅携带同源 Cookie；Nginx 在 `/api` 代理边界无条件清除外部传入的 `X-Actor-ID`。

## 备选方案

- **浏览器保存 IdP Access Token**：扩大 Token 泄露风险，且将应用会话生命周期耦合至特定 IdP，予以拒绝。
- **自包含 JWT 会话**：难以做到即时吊销，且容易将角色塞入 Claim 造成权限缓存延迟，予以拒绝。
- **基于 TTL 缓存 `ActorRole`**：存在撤权时间窗口，违背即时失效要求，P0 不采用。若未来容量压测证实必须缓存，须另立 ADR 引入单调授权版本或可靠失效事件，不可单纯依赖 TTL。
- **继续信任 Nginx 注入的身份头**：代理绕过或错误拓扑即可造成身份伪造，不能作为 Go API 的生产信任边界。

## 影响

- OIDC Discovery 在 API 启动阶段执行；启用 OIDC 但 Discovery 失败时直接拒绝启动。
- 回滚 `000015` 迁移会删除 Session 与外部身份映射并令所有在线用户登出，但保留 Actor 记录与审计归属。
- `/api/v1/auth/login` 与 `/api/v1/auth/callback` 为浏览器重定向端点；`session` 与 `logout` 纳入 OpenAPI `AuthApi` 契约。
- CSRF Token、CSP 与 Nginx 限流交由 M7-T03 落实；本 ADR 的 SameSite Cookie、`POST logout` 与身份头清洗仅构成基础防线，不替代 M7-T03 的完整安全验收。
