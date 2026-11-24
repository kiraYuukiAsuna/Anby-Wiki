# ADR-0002：SQL 迁移与数据访问

状态：已接受（M0-T02）
日期：2026-07-21

## 背景

实施方案明确要求采用「Go Repository + 显式 SQL Migration」，确保复杂事务、约束与索引全程可审查，同时不引入多数据库抽象层。

## 决策

- **迁移工具**：采用 **golang-migrate/migrate v4**（CLI 与 Go 库同源）。迁移脚本存放在 `backend/migrations`，命名格式为 `{seq}_{name}.up.sql` 与 `{seq}_{name}.down.sql`，序号全局唯一、只增不改。
- **迁移所有权**：同一时间仅允许一个任务新增迁移文件（实施方案 §8.2）；若出现合并冲突，后合入分支须顺延重排序号。
- **执行时机**：应用启动**不自动执行迁移**，而是通过 `make migrate-up` 或部署流水线的迁移门禁显式触发。
- **数据访问**：采用 **jackc/pgx v5**（`pgxpool`）搭配手写 Repository，SQL 字符串直接内联在 Repository 文件中，便于逐行代码评审。
- **事务编排**：Repository 方法接收 `context.Context` 与 `pgx.Tx` 接口（由 `platform/db` 提供 `TxManager`），跨表原子写入（如发布事务）由领域服务在单一事务中统一编排。
- **不引入 ORM 与 sqlc**：P0 阶段显式 SQL 优先于代码生成，减少一条生成物维护链路。

## 备选方案

- **goose**：能力相当，但 `golang-migrate` 的 dirty-state 处理与 CLI 生态更成熟。
- **sqlc**：类型安全更佳，但会额外增加生成物漂移检查成本，P1 阶段再按需评估。
- **GORM**：违背「显式 SQL 可审查」原则，予以排除。

## 影响

- 每个包含迁移的任务都必须成对提供 `up`/`down` SQL，并在 Task Packet 中说明空库升级、存量库升级与回滚三种场景。
- CI 新增迁移检查门禁：校验序号唯一性、`up`/`down` 成对性以及空库完整升级能力。

## Release-candidate 修订（2026-10-26）

当前产品仍处于允许显式重建数据的 Release Candidate（RC）阶段，历史迁移已收口为唯一的 `000001_initial_schema.up.sql` / `000001_initial_schema.down.sql`。Schema 变更直接同步修改这两份脚本，并完整验证「空库初始化 → 完整清库 → 再次初始化」，暂不新增增量版本。生产运行中严禁执行 `down`；发生不兼容变更时必须通过受控空库重建发布，不可将修改后的 `000001` 当作在线增量迁移使用。

一旦进入数据保留承诺阶段，本修订自动终止：冻结 `000001`，恢复本 ADR 原定的只增不改增量迁移策略。
