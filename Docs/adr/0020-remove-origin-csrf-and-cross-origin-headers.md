# ADR-0020：移除 Origin CSRF 门禁与跨源隔离响应头

- 状态：CSRF 部分被 [ADR-0024](0024-native-cross-origin-protection.md) 取代；其余决策保留
- 日期：2026-07-28

## 背景

早期部署阶段直接通过明文 HTTP IP 加 Web 端口对外提供服务。当时携带 Cookie 的写请求依赖 `BrowserWriteGuard` 将 `Origin`/`Referer` 与 `TRUSTED_ORIGINS` 做精确匹配，同时 Web 与 API 会下发 COOP/CORP 响应头。这一组合显著增加了部署配置负担，且 COOP 在非安全（非 HTTPS）HTTP Origin 上会被浏览器忽略并持续产出告警。

## 决策

1. 移除 `BrowserWriteGuard`，携带 Session Cookie 的写请求不再校验 `Origin` 或 `Referer`。
2. 移除 `TRUSTED_ORIGINS` 配置项、对应启动校验及 Compose 环境变量注入。
3. Web 与 API 不再返回 `Cross-Origin-Opener-Policy` 与 `Cross-Origin-Resource-Policy` 响应头。
4. 保留 `HttpOnly`、`SameSite=Lax` Session Cookie、服务端会话认证、角色授权、CSP、`frame`、`nosniff`、请求体大小限制与应用层限流。
5. 本决策不添加 CORS 响应头，也不允许跨 Origin 携凭据直连 API；浏览器继续通过 Next.js 同源 `/api/*` rewrite 访问 Go API。

## 安全影响

`SameSite=Lax` 虽能缓解常见的跨站表单携带 Cookie 风险，但无法替代完整的 CSRF 防护。在宣称商业发布安全门禁关闭前，必须重新评估同步 Token、Fetch Metadata 或恢复精确来源校验；在未建立等价防护前，严禁将 Session Cookie 修改为 `SameSite=None`。

## 取代范围

- 取代 ADR-0011 第 1–3 条决策，以及第 5 条中涉及 COOP/CORP 的部分。
- 取代 ADR-0016 第 5 节中关于 `TRUSTED_ORIGINS` 的配置要求。
