# Anby Wiki

人工与 AI 协作维护的现代百科平台，核心模型涵盖结构化 Block AST、Page/Revision、Entity/Claim、Source/Citation、Proposal/Review 与 Projection/Search。

当前运行版本使用数据库迁移 **12**、Go API 与 Worker、Next.js 16.4.6 和 AI Kernel NDJSON v2。已有实例升级前请先阅读[升级说明](Deploy.md#升级到数据库版本-12)和[契约变更](Docs/adr/0028-current-contracts-and-outbox-leases.md)。

## 文档

- [整体设计方案](Docs/WikiDesignOnePage.md)
- [实施方案](Docs/WikiImplementationPlan.md)
- [当前实现状态](Docs/CurrentImplementationStatus.md)
- [待解决问题](Docs/OutstandingIssues.md)
- [Agent JSON CLI](Docs/AgentCLI.md)
- [开发与部署指南](Deploy.md)
- [生产部署 Runbook](Docs/runbooks/deployment.md)
- [手工灾备与恢复演练](Docs/runbooks/backup-restore.md)
- [ADR 索引](Docs/adr/README.md)

## 快速开始

开发工具包括 Go（见 `backend/go.mod`）、Node.js 22、npm、Python 3.12、Make、POSIX Shell 与 Poppler。还需要可连接的 PostgreSQL、Redis 与 S3 兼容对象存储。开发环境不使用 Docker，这三个组件需自行准备，并将连接信息写入 `.env`。

```bash
cp .env.example .env   # 填入外部依赖连接串
make bootstrap         # 安装 Go、Web 与 AI Kernel 依赖
make migrate-up        # 显式执行数据库迁移
make dev               # 启动 API / Worker / Web
```

详细说明（含生产 Docker 部署）见 [Deploy.md](Deploy.md)。

## 命令行工具

`backend/cmd/anby-wiki` 支持人类子命令与 Agent JSON 两种调用方式，覆盖后端 OpenAPI 的全部接口（operation），并支持 Yjs 协作 WebSocket。不传子命令时进入 Agent JSON 模式，每次读取一个 JSON 对象并输出一个 JSON 结果。

```bash
make cli-build
bin/anby-wiki --help
bin/anby-wiki auth login --base-url http://localhost:3000
printf '%s\n' '{"action":"operations.list"}' | bin/anby-wiki
printf '%s\n' '{"action":"operation.describe","operation_id":"createPage"}' | bin/anby-wiki
```

`--help` 提供总览说明；查看具体后端 API 的参数、请求体与响应结构请使用 `operation.describe`，实际调用统一走 `operation.call`。授权码在站点后台 `/settings/cli` 创建，完整协议见 [Docs/AgentCLI.md](Docs/AgentCLI.md)。

## 目录

```text
apps/web/                Next.js 前端
backend/                 Go API + Worker（模块化单体）
backend/cmd/anby-wiki/   双模式 CLI
services/ai-kernel/      FastAPI 模型调用与回执服务
contracts/               OpenAPI 3.1 契约、JSON Schema、生成客户端
infra/deploy/            生产 Compose 清单与部署模板
Docs/                    设计、当前状态、ADR、运维与安全文档
```

## 质量门禁

```bash
make help         # 查看按职责分组的全部公共命令
make check        # 静态检查、构建、契约与部署脚本检查
make gen-client   # 从 OpenAPI 重新生成 TS 客户端（生成物禁止手改）
make ci           # 测试 + check + 生成物漂移 + 安全扫描
```
