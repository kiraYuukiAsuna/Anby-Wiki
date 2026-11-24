# SQL 初始化 Schema

本目录由 `backend/cmd/migrate`（golang-migrate v4）显式执行，应用进程启动时不会自动修改数据库结构。

当前处于 Release Candidate（RC）阶段，允许对不兼容环境执行显式空库重建，因此迁移历史收口为单一初始化版本：

```text
000001_initial_schema.up.sql
000001_initial_schema.down.sql
```

`up` 脚本一次性创建完整的 Schema、约束、索引、触发器及以下固定种子数据：

- System Actor。私人 Wiki、7 个 Namespace、默认 ChangeTag、内置 Component 以及普通用户 Actor 均在账号注册的领域事务中创建，不作为全局种子预置。
- 10 个基础 EntityType、14 个基础 Property，以及 Citation 不可变证据身份的唯一索引。
- `editor`、`reviewer`、`applier`、`admin` 四个内置 Role。

`down` 脚本会删除完整 Schema，仅限本地开发及尚未承载生产数据的环境使用；执行后会永久清空全部业务数据。

## Release-candidate 规则

- Schema 调整直接修改 `000001_initial_schema.up.sql`，并同步维护对应的完整逆向脚本 `down`。
- 不新增增量迁移版本，也不兼容旧版开发库；结构变更后直接重建本地数据库。
- 初始化脚本必须完整通过「空库 `up` → 完整 `down` → 再次 `up`」验证。
- 部署门禁（gate）的 `expected`/`min`/`max` 版本均固定为 `1`。
- 生产环境运行期间严禁执行 `down`；修改后的 `000001` 不可用于在线升级已有数据库，发生不兼容变更时必须显式重建对应环境。
- 一旦进入数据保留承诺阶段，必须冻结 `000001`，恢复只增不改的增量迁移策略，并同步更新本说明与 `AGENTS.md`。

## 命令

```bash
make pg-reset       # 重建本地 PostgreSQL 并应用初始化 Schema
make migrate-up     # 对已启动的数据库执行初始化
make migrate-down   # 完整删除当前 Schema（仅一个版本）
```
