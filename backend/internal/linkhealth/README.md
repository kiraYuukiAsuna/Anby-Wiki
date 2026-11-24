# Link Health

M9-T05 外链健康检查由 Worker 常驻轮询调度，也可运行 `go run ./cmd/worker -check-external-links` 手动触发单批次检查。

## 安全边界

- 仅允许不含用户凭据（userinfo）的绝对 HTTP/HTTPS URL，且端口限定为 80 / 443。
- 初始校验、每次重定向（Redirect）及实际建连（Dial）均会重新解析 DNS；一旦解析结果落入私网、回环、链路本地、组播、CGNAT、文档网段、协议转换、benchmark 或其他保留地址段，立即拒绝。
- HTTP 客户端禁用环境变量代理，最多跟随 5 次重定向，单次响应体读取上限为 64 KiB。
- 仅留存有界内容摘要，不保存也不记录响应正文、查询参数、凭据或 Token。

作者插入 `Bookmark` / `LinkPreview` 时复用同一套 SSRF、重定向与实际 Dial 边界：

- `POST /api/v1/link-previews/resolve` 仅允许已登录用户调用；
- 最多读取 512 KiB HTML，仅提取并压缩 `og:*`、Twitter Card、`description` 与 `<title>` 文本，并按 AST 字段长度限制截断；
- 响应正文不落库、不入日志；净化后的 URL、标题、描述与站点名由编辑器冻结至不可变 Revision，阅读路径绝不向第三方回源。

## 状态与调度

`external_resource.status` 沿用 `unknown` / `ok` / `redirect` / `broken` / `blocked` 五种状态：

- 收到 `2xx` 记为 `ok`；最终 URL 发生变化记为 `redirect`；其他非 `2xx` 记为 `broken`；
- 命中 SSRF 拦截策略记为 `blocked`；网络、TLS 或超时异常记为 `broken`；
- `ok` / `redirect` 状态每 24 小时复查一次并清零连续失败计数；
- 首次发生网络、TLS 或超时失败时在 5 分钟后执行一次短重试，后续连续失败转入常规退避；
- `broken` / `blocked` 从 1 小时起按指数退避，最长间隔 7 天；
- Worker 通过 `FOR UPDATE SKIP LOCKED` 原子领取待检资源并写入 15 分钟租约；每次领取轮换 `lease_token`，完成与重排均凭 token 执行 CAS，避免租约过期的 Worker 覆盖新结果。

## 目标变化

当重定向后的最终 URL 或 HTTP `Link: <...>; rel=canonical` 与原 URL 不一致时，系统会先调用 `ExternalResourceService.Upsert` 登记目标资源，再针对当前 Revision 的每条 `external_link_usage` 幂等创建一条 `retarget_external_link` Proposal。

生成的 Operation 携带 Base Revision 与 Block 哈希，随后交由 `ReviewService.Submit` 执行既有风险策略（跨域替换强制进入人工 ReviewTask）。健康检查本身绝不直接修改 AST、Page 或 Revision。Proposal 创建、Operation 追加与 Submit 分步持久化：遇到中断重试时按幂等键从已有 draft 续做；若编排失败，则将仍持有租约的资源安排在 5 分钟后重试恢复。
