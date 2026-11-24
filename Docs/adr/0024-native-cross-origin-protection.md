# ADR-0024：使用 Go 标准库保护浏览器写请求

- 状态：已接受
- 日期：2026-10-30
- 取代：ADR-0020 中移除浏览器写请求 CSRF 校验的决策

## 决策

API 路由统一接入 Go 标准库 `net/http.CrossOriginProtection`，在认证与业务逻辑之前拦截跨源写请求。不配置可信来源白名单或路径豁免规则；被拒请求统一返回结构化 `403`（`forbidden`）及 `request_id`。注册、登录、退出与 CLI 授权码兑换均受保护，不以请求是否携带 Session Cookie 为前提。

标准库校验规则如下：优先检查 `Sec-Fetch-Site`，仅放行 `same-origin` 与 `none`，其余值一律拒绝；当缺少 Fetch Metadata 时，回退比对 `Origin` 的 Host 与请求 Host，不匹配或 `Origin: null` 一律拒绝。`GET`、`HEAD`、`OPTIONS` 请求予以放行；同时缺失两种浏览器来源头的请求按非浏览器或同源请求放行，并继续执行原有认证、角色授权与领域校验。

浏览器保持访问同源 API。生产 Nginx 透传公开 Host，Next.js 同源 rewrite 保留浏览器发送的 Fetch Metadata；绝不信任客户端伪造的 `X-Forwarded-Host` 来放行请求。不再恢复 `TRUSTED_ORIGINS`、旧版自定义门禁、CORS、COOP 或 CORP 配置。

## 边界与验证

跨源来源校验不能替代会话认证或角色授权。CLI、Worker 与 Server Component 的无来源头请求继续正常可用；WebSocket 的 `GET` 握手沿用独立的 Origin 与页面权限校验。所有业务读取方法均不得产生权威状态变更副作用。

验证范围需覆盖：同源写入放行、同站点跨端口/子域写入拒绝、`Origin` 回退校验、公共认证路由保护、结构化错误与 `request_id` 返回、CLI 认证兼容，以及真实浏览器经同源 rewrite 完成登录、编辑、上传与跨源拦截。生产部署后的同等验收及证书恢复演练另行记录。
