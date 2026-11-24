# ADR-0008：ID 策略（UUIDv7）

状态：已接受（M0-T02）
日期：2026-07-21

## 背景

Page、Revision、Block、Entity、Claim、Source、Citation 等核心对象均需要全局稳定的 ID（设计 §3.2），需统一生成机制、存储类型与 API 序列化格式。

## 决策

- **格式与生成**：统一采用时间有序的 **UUIDv7**，在应用侧生成（Go 侧使用 `google/uuid` v1.6+ 的 `uuid.NewV7`，前端 Block ID 使用 `uuid` npm 包 v9+）。
- **数据库存储**：采用 PostgreSQL 原生 `uuid` 类型。
- **API / JSON 序列化**：标准 36 字符小写连字符格式。
- **不依赖数据库默认值**：业务主键不使用 `gen_random_uuid()` 默认值，改由领域服务在事务内生成，方便同步构造 Outbox 载荷与幂等键。
- **AST Block ID**：同样采用 UUIDv7 字符串，由编辑器 Adapter 或 AI Patch Engine 生成，Schema 中以 `format: uuid` 校验。
- **排序约定**：诸如 Revision 历史等排序场景不依赖 UUID 时间序，显式按 `(created_at, id)` 排序。

## 备选方案

- **UUIDv4**：完全随机分布会导致 B-tree 索引插入碎片化，不利于十万级以上的 Revision 表。
- **ULID / KSUID**：字符串字典序友好，但 PostgreSQL 缺乏原生类型，生态弱于 UUIDv7。
- **自增 `bigint`**：暴露业务规模，且不利于编辑器离线/本地生成 Block ID 等多写入方场景。

## 影响

- 所有数据库迁移中的主键列统一声明为 `uuid PRIMARY KEY`（无外键语义的特殊列除外）。
- `platform/id` 提供唯一生成入口，统一基于系统时钟生成 UUIDv7。
