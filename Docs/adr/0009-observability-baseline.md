# ADR-0009：可观测性基线

状态：已实现（M7-T04）
日期：2026-07-23

## 背景

实施方案要求具备结构化日志、分布式 Trace 与指标（Metrics），并支持按 `request_id`、`job_id`、`page_id`、`revision_id`、`change_batch_id` 串联全链路排查。

## 决策

- **日志**：采用 Go 标准库 `log/slog` 搭配 JSON Handler，默认输出 `level`、`time`、`msg`、`service`、`request_id`，领域操作按需补充 `page_id`、`revision_id`、`change_batch_id`、`job_id`。**严禁**记录来源全文、Prompt、密钥、Token 或个人敏感信息（实施方案 §4.3）。
- **Trace**：接入 OpenTelemetry Go SDK，由 `internal/platform/observability` 提供初始化与 HTTP/DB 中间件；P0 支持导出至 stdout 或 OTLP（本地可选配 Jaeger all-in-one），不绑定具体后端。
- **Metrics**：采用 Prometheus `client_golang` 暴露 `/metrics` 端点；M0 先覆盖 Go Runtime 与 HTTP 请求延迟/计数，投影积压、导入耗时等业务指标随对应里程碑补齐。
- **请求 ID**：由 Nginx 生成或透传 `X-Request-ID`，API 中间件写入 `context` 与响应头，前端生成客户端在薄封装层（ADR-0007）自动透传。
- **前端**：M0 阶段仅保障请求 ID 透传与错误边界日志，不引入前端 APM。

## 备选方案

- **`zap` / `zerolog`**：极限性能更优，但标准库 `slog` 零外部依赖且完全满足需求。
- **Datadog 等商业 APM**：P0 阶段无相应预算与引入必要。

## 影响

- M0-T06 的健康检查接口即可演示完整的 `request_id` 串联。
- M7-T04 已落齐独立 Prometheus registry、API/Worker 指标、OTLP 初始化、数据库定时汇总采集与告警基线。
- Prometheus 标签与 Span attributes 仅允许固定枚举或受控配置，绝不携带原始路径、正文、Prompt、凭据、个人信息或业务 ID。
- Worker 的持久化指标通过低频只读聚合 SQL 采集（默认每 30 秒刷新），不侵入各领域写路径。
- 本地 OTel Collector 默认采用 debug exporter，不耦合 Jaeger 或商业 Trace 平台。
- 完整指标目录、配置项与排障指南详见 `Docs/observability.md`。
