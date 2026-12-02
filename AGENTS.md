# AGENTS.md — Anby Wiki 仓库级开发约定

> 适用于全仓库；前端工作优先遵循 [`apps/web/AGENTS.md`](apps/web/AGENTS.md)。
> 架构与设计：[Docs/WikiDesignOnePage.md](Docs/WikiDesignOnePage.md)、[Docs/adr/README.md](Docs/adr/README.md)。
> 当前能力与遗留事项：[Docs/CurrentImplementationStatus.md](Docs/CurrentImplementationStatus.md)、[Docs/OutstandingIssues.md](Docs/OutstandingIssues.md)。

## 1. 项目速览

人工与 AI 协同维护的现代百科平台：模块化单体 Go API + 异步 Worker + Python AI Kernel + Next.js Web + `anby-wiki` CLI。
权威数据（Page/Revision/Entity/Claim/Source/Citation/Proposal/Account）只能经领域 `service` 在事务内写入；
投影（链接、渲染、引用、搜索）由 PostgreSQL Outbox 驱动的 Worker 构建，可丢弃、可重建。

## 2. 目录与模块边界

| 路径 | 内容 | 关键约束与触发指引 |
|---|---|---|
| `apps/web/` | Next.js 16 + TS 前端 | 前端改动前必读 `apps/web/AGENTS.md` |
| `backend/cmd/api` | HTTP API 入口 | 仅路由与装配，无领域业务逻辑 |
| `backend/cmd/worker` | 异步 Worker 入口 | Outbox 消费、投影重建、导入与翻译编排 |
| `backend/cmd/anby-wiki` | 双模式 CLI | 共享契约校验，覆盖 OpenAPI 与协作 WebSocket |
| `backend/cmd/migrate` | 迁移 CLI | 显式执行，进程启动不自动迁移 |
| `backend/internal/<domain>` | 领域模块 | `service` 是唯一权威写入入口 |
| `backend/internal/platform` | 配置/日志/DB/ID/httpx | 基础层，不反向依赖任何领域模块 |
| `backend/migrations` | 数据库迁移 | `000001` 冻结基线 + `{seq}_{name}.up/down.sql` 连续增量迁移，见 `backend/migrations/README.md` |
| `services/ai-kernel` | FastAPI + Semantic Kernel | 内网模型与 Schema 校验边界，无数据库/存储访问 |
| `contracts/` | 契约 Go 模块（`contracts/embed.go`） | `github.com/anby/wiki/contracts` 直接编译期嵌入 `schemas/` 与 `openapi/` |
| `contracts/openapi` | OpenAPI 3.1 权威契约 | 改动流程见 §4 |
| `contracts/generated/typescript` | 生成的 TS 客户端 | `make gen-client` 产物，禁止手改 |
| `infra/deploy` | 生产 Compose 与 Nginx 模板 | 本地开发免 Docker，部署与运维见 `Deploy.md` |
| `Docs/adr` | 架构决策记录 | 编号只增不复用，跨模块/公共契约决策先写 ADR |
| `Docs/CurrentImplementationStatus.md` | 当前态能力汇总 | 系统能力或运行边界变化时同步更新 |
| `Docs/OutstandingIssues.md` | 待解决问题清单 | 新阻塞登记与关闭条件满足时更新 |

## 3. 常用命令

```bash
make help           # 查看分组公共命令
make bootstrap      # 安装 Go、Web 与 AI Kernel（Python 3.12）依赖
# 本地开发免 Docker：自备 PostgreSQL/Redis/MinIO 与 Poppler，连接串写入 .env（模板见 .env.example）
make migrate-up     # 显式执行全部向上迁移
make dev            # 读取 .env 并启动 API + Worker + Web
make check          # 提交前门禁
make gen-client     # 从 OpenAPI 重新生成 TS 客户端（需 JDK）
make ci             # 本地等价 CI
```

`make check` 执行 `gofmt`、`go vet`、Web 单元测试、TypeScript 类型检查、ESLint、Go/Web 构建、`make migration-check` 与部署静态检查；
`make ci` 在此基础上执行 Go、AI Kernel 与 Web 全量测试、生成客户端漂移检查（`make gen-check`）及安全扫描（详见 [Docs/ci.md](Docs/ci.md)）。

## 4. 不可违反的规则

1. **权威写入只经领域服务**：所有权威状态变更统一调用 `backend/internal/<domain>` 的 `Service` 方法；API handler、Worker、CLI、投影 Builder 不直接拼写修改权威表的 SQL。
2. **版本与证据不可变**：`Revision`、`ContentSnapshot`、`SourceVersion`、`SourceChunk` 与 `Citation` 发布落库后不可修改，修订与回滚一律追加新记录；Projection 保持可丢弃、可按页或全量重建。
3. **契约单向生成**：修改 `contracts/openapi/openapi.yaml` → 运行 `make gen-client` → 提交 `contracts/generated/typescript` diff → 通过 `make gen-check`；禁止反向手改生成物。
4. **公共契约隔离**：非契约任务基于已合入的 `contracts/` 开发业务、Adapter、UI 或测试，不顺手修改公共 Schema 与 OpenAPI。
5. **日志脱敏**：日志、指标与错误诊断只记录稳定状态码与结构化元数据，禁止输出原始来源全文、Prompt、密钥、Token 或个人敏感信息。

## 5. 分支与提交

- 分支聚焦单一变更，命名采用 `<area>-<slug>`。
- 提交信息采用 `<area>: <what>`，正文写明验收命令与影响范围。
- 每个提交须独立通过 `make ci` 中与其相关的门禁。

## 6. Definition of Done

- `make check` 及相关领域单元/集成测试通过；
- 新增或变更 API/事件/Operation 具备版本化定义（`contracts/`），并通过 OpenAPI 校验与 `make gen-check`；
- 数据库变更提供连续编号的 `{seq}_{name}.up.sql` 与 `.down.sql`（保持已冻结的 `000001` 基线不变），通过 `make migration-check` 与隔离空库全量 `up → down → up` 验证，并同步 `infra/deploy/.env.example` 中的 `MIGRATION_EXPECTED_VERSION`；
- 权威写入只经领域服务，异步 Outbox/Worker 路径保持幂等与可重试；
- 实现范围或运行边界变化时同步更新 `Docs/CurrentImplementationStatus.md`；
- 不留无负责人 TODO。
