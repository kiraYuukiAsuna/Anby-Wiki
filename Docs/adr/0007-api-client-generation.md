# ADR-0007：API 客户端生成（OpenAPI Generator）

状态：已接受（M0-T02）
日期：2026-07-21

## 背景

实施方案要求以 OpenAPI 3.1 为唯一权威契约，在 OpenAPI Generator 与 Kiota 中二选一、锁定版本、仅维护一条生成链路，且生成物禁止手改。

## 决策

- **工具选型**：采用 **OpenAPI Generator v7**（generator 为 `typescript-fetch`），通过 `@openapitools/openapi-generator-cli` 经由 npm script 调用，版本号锁定在 `apps/web/package.json`。
- **生成与防漂移**：生成物输出至 `contracts/generated/typescript/`，通过 `make gen-client` 重新生成。补充决定为**将生成物提交入库**，便于代码评审查看 diff 及离线开发；CI 执行漂移检查（重新生成后要求 `git diff --exit-code` 为零差异），确保与契约严格同步。
- **前端调用边界**：前端所有 API 请求均经由生成客户端及薄封装 `apps/web/lib/api.ts`（统一注入 `baseURL`、请求 ID 与错误规范化），页面和 Store 严禁手写 URL 或 DTO。
- **Go 侧策略**：不生成 Server Stub，由手写 Handler 配合 OpenAPI Contract Test（M7 前逐步补全）保证契约一致，减少双端生成物维护面。

## 备选方案

- **Kiota**：链式调用体验良好，但 TypeScript 生态成熟度与示例数量不及 OpenAPI Generator。
- **openapi-typescript**：更轻量，但不在实施方案允许的二选一范围内，且仅生成类型定义而不生成运行时客户端。

## 影响

- M0-T06 借此验证「Next.js 通过生成客户端调用 Go API 健康检查」的端到端链路。
- 契约变更流程固化为：修改 `contracts/openapi` → 重新生成客户端 → 提交生成物 diff → CI 防漂移校验。
