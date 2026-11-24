# 可观测性运行手册

## 边界

M7-T04 落实了 ADR-0009 规定的 Metrics 与 Trace 基线，日志沿用 `log/slog`。所有 Prometheus 标签和 Span attributes 均须取自固定枚举或受控配置，严禁写入原始 URL 路径、页面标题、Prompt、来源全文、Token、机密、用户信息或任意业务 ID。

API 与 Worker 各自维护独立的 Prometheus registry，不使用进程全局 registry：

- **API**：复用同一 HTTP 服务，暴露于 `GET /metrics`。
- **Worker**：通过独立地址 `WORKER_METRICS_ADDR`（默认 `:9091`）在根路径直接输出指标。
- **数据库汇总采样**：Worker 每隔 `OBSERVABILITY_DB_INTERVAL`（默认 30 秒，最小 5 秒）执行只读聚合 SQL，采集 Outbox、Projection、Importer 与 AI usage 状态，不触碰任何领域写路径。

## 指标

| 指标 | 标签 | 含义 |
|---|---|---|
| `wiki_http_requests_total` | `service,method,route,status_class` | `route` 取 chi 路由模板，状态码归类为 `2xx` 等区间 |
| `wiki_http_request_duration_seconds` | `service,method,route` | API 请求延迟分布 |
| `wiki_http_panics_total` | `service,route` | Recoverer 中间件捕获的 panic 次数 |
| `wiki_page_publish_duration_seconds` | `service,result` | 页面发布耗时，`result` 仅取 `success` / `failure` |
| `wiki_outbox_events` | `service,status` | `pending` / `claimed` / `retrying` / `dead` / `backlog` 当前计数 |
| `wiki_outbox_oldest_backlog_age_seconds` | `service` | 最老积压事件的等待时长 |
| `wiki_projection_states` | `service,state` | `error` / `stale` 状态投影计数 |
| `wiki_importer_jobs` | `service,status` | 导入任务按当前状态的分布数量 |
| `wiki_importer_job_duration_seconds_sum/count` | `service,status` | 已结束导入任务的累计耗时与样本数 |
| `wiki_importer_stages` | `service,stage,status` | 固定七阶段按状态的分布数量 |
| `wiki_importer_stage_duration_seconds_sum/count` | `service,stage,status` | 已结束阶段的累计耗时与样本数 |
| `wiki_ai_requests` | `service,status` | 持久化 AI usage 记录行数（协议 2 下每次物理尝试占一行） |
| `wiki_ai_tokens` | `service,direction,status` | 已报告 `input` / `output` Token 的累计下界 |
| `wiki_ai_latency_seconds_sum` | `service,status` | AI 请求累计耗时 |

Importer 与 AI 指标直接聚合自持久化表，进程重启不会归零；它们属于 gauge 快照，可利用 `*_sum / *_count` 计算特定状态的历史平均耗时。

## Trace

默认关闭 Trace 导出。启用配置示例：

```bash
OTEL_ENABLED=true
OTEL_EXPORTER_OTLP_ENDPOINT=http://localhost:4317
OTEL_EXPORTER_OTLP_INSECURE=true
OTEL_TRACE_SAMPLE_RATE=1
```

`OTEL_EXPORTER_OTLP_ENDPOINT` 遵循 OpenTelemetry 标准 URL 规范，必须包含 `http://` 或 `https://` scheme；本地开发 Collector 通常搭配 `OTEL_EXPORTER_OTLP_INSECURE=true` 与 `http://` 使用。

关键 Span 约定：

- **HTTP server**：`METHOD /chi/{route}`，支持 W3C `traceparent` 与 `baggage` 透传。
- **Outbox**：`outbox.process`，仅附带受控的 `event_type`。
- **Importer**：`import.process`，仅记录是否领取到任务以及 `url` / `upload` 来源类型。
- **AI**：`ai.generate`，记录配置中的 provider、model、固定结果分类与尝试次数，不记录 Prompt 内容。

开启 Tracing 时，若 Exporter 初始化失败会直接阻断进程启动；进程退出时最长等待 5 秒完成 flush 与 shutdown。

## 本地运行

开发环境不再内置 Docker 观测 profile。先按 `Deploy.md` 准备好外部依赖并启动 API 与 Worker：

```bash
sh scripts/dev.sh api worker
```

- API metrics：<http://localhost:8080/metrics>
- Worker metrics：<http://localhost:9091/>

如需接入 Prometheus 或 OTLP Collector，请自行部署并对接上述指标端点及 `OTEL_EXPORTER_OTLP_ENDPOINT`；应用仅依赖标准 Prometheus / OTLP 协议，不绑定特定观测平台。

## 告警与检查

仓库不内置 Prometheus 告警规则文件。对接外部观测系统时，告警至少应覆盖：目标宕机（target down）、API 5xx 比例与 p95 延迟、发布 p95 延迟、Outbox 积压老化与死信、Projection error 以及 Importer failure。M7-T05 与 ADR-0012 约定的内部 Beta 初始基线为：API 5xx `<1%`、API p95 `<=1s`、发布 p95 `<=2s`；待容量基准或真实流量出现稳定偏差时，再经后续 ADR 校准。

应用内的 Metrics 与 Tracing 配置随 `make build-go` 编译校验；运行期连通性仍须在目标环境人工确认指标端点、OTLP 链路与告警规则生效。

针对模型供应商边界的监控还应覆盖 `rate_limited`、`quota_exhausted`、`timeout`、`:usage_unreported` 以及 `ai.usage_record_failed=true`；出现未知用量或审计落库失败时，绝不能按零成本计入预算。当前 Prometheus 指标未拆分未知用量标签，需结合只读 Usage 查询与 Trace 补足（严禁把请求 ID 写入 Prometheus 标签）。告警接收器、实际投递与响应值班责任仍由外部观测系统配置与落实。

在协议 2 下，Usage ID 可与供应商侧的 `X-Client-Request-Id` 逐笔核对。实际费用核算还需对照供应商提供的缓存分项、峰谷时段定价、结算币种及最终账单——共享账号的余额变动仅反映净扣减。账号与管理员连接测试已切换为经 Gateway 持久审计的文字/图片探针（使用独立版本化的 `ai-config-extraction-probe-v1` 与 `ai-config-vision-probe-v1`，每个 API 进程最多 4 个在途调用；该补充改动尚待发布）。当前固定拓扑的并发上限维持为最多 2 API / 2 Worker、2 个导入任务、8 个导入模型调用（其他模型入口另计），该上限依赖运维严格控制副本数；在开放共享账号或启用自动扩容前，必须先落地全局租约、背压机制及负责人签字的账号预算。

当前固定拓扑以「受控 HTTP 故障注入 + 真实模型回归 + 持久用量对账」作为供应商边界验收标准，不主动压榨或洪泛共享账号。完整逐笔账单核对、独立人工极小区域抽查与外部告警实际投递按既定范围取舍纳入后续运维回归，不应误解为已完成实测；在接入正式告警接收器、扩大共享账号范围或上线自动扩容时须补做验证，且未知用量始终保留标记，不得计为零成本。

## 故障排查

1. **`up == 0`**：确认 API 与 Worker 正在宿主机正常监听，并检查外部 Prometheus 的抓取目标与网络连通性。
2. **Outbox 积压老化或死信上升**：先排查 Worker 日志与 `wiki_projection_states`，再按需使用 `worker -metrics`、`worker -check-consistency` 或受控死信重放。
3. **Importer 失败率上升**：先通过固定 `stage` / `status` 指标定位问题阶段，再结合日志中的 `job_id` 串联细节（指标与 Span 本身不携带 `job_id`）。
4. **Trace 缺失**：依次检查 `OTEL_ENABLED`、OTLP Endpoint 与 insecure 配置，以及 Collector 侧运行日志。
