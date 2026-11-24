# ADR-0001：Go 工程结构与模块边界

状态：已接受（M0-T02）
日期：2026-07-21

## 背景

实施方案 §2 确立了 Go + TypeScript 单仓库架构，仍需进一步明确 Go 工程的目录结构、模块划分与依赖边界。

## 决策

- 仓库根目录下 `backend/` 采用**单一 Go Module**（`github.com/anby/wiki/backend`），不为 `cmd/api` 与 `cmd/worker` 拆分独立 module。
- 目录约定：
  - `backend/cmd/api`：HTTP API 入口（仅负责依赖装配，不含业务逻辑）。
  - `backend/cmd/worker`：异步 Worker 入口（承担 Outbox 消费、Projection 构建与来源导入）。
  - `backend/internal/<domain>`：领域模块，首批包含 `page`、`knowledge`、`evidence`、`governance`、`projection`，另设 `platform`（配置、日志、数据库与 HTTP 基础设施）。
  - `backend/internal/<domain>` 内部固定分层：`service`（领域服务，唯一权威写入入口）、`repository`（SQL）、`api`（HTTP Handler）、`events`（Outbox 载荷）。
  - `backend/migrations`：显式 SQL 迁移目录（见 ADR-0002）。
- 依赖约束（通过 `go vet` 与代码评审把关，后续可接入 `go-arch-lint`）：
  - `cmd/*` 可依赖全部 `internal/*`；`internal/*` 之间仅允许通过**接口**单向依赖；`platform` 不依赖任何领域模块。
  - HTTP Handler 与 Worker 严禁绕过 `service` 直接调用 `repository` 修改权威状态。
- 前端位于 `apps/web`（Next.js），契约位于 `contracts/`，基础设施位于 `infra/`，与实施方案 §2 的目录边界保持一致。

## 备选方案

- **多 Go Module 仓库**：过早引入多模块版本协调成本，P0 阶段单仓库单 module 已足够清晰。
- **`pkg/` 公共目录**：Go 社区已不再推荐，复用基础设施统一放在 `internal/platform`。

## 影响

- 模块化单体搭配独立 Worker 的部署形态得以从目录结构上固化；未来如需拆服务，可沿 `internal/<domain>` 边界平滑切分。
- 仓库中残留的空目录 `Frontend/`、`Server/` 废弃删除，统一以本结构为准。
