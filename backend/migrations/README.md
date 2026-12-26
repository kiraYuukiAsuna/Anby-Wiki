# 数据库迁移

本目录由 `backend/cmd/migrate`（golang-migrate v4）显式执行，应用启动不会自动修改数据库。

## 演进规范

- `000001_initial_schema.up/down.sql` 为已冻结的基线 Schema，包含核心权威表、投影表、不可变触发器与内置基础种子。
- 后续所有 Schema 或种子演进均采用只增不改的连续编号迁移：`{seq}_{name}.up.sql` 与 `{seq}_{name}.down.sql`（目前为 `000002`..`000012`）。
- 每个迁移必须提供对应的逆向 `down` 脚本，包裹在显式事务（`BEGIN; ... COMMIT;`）内，并通过空库全量 `up → down → up` 校验。
- 新增迁移时同步更新 `infra/deploy/.env.example` 中的 `MIGRATION_EXPECTED_VERSION`；若新增权威表，同步更新 `scripts/backup/postgres-authority-snapshot.sh`。
- Go 集成测试统一经 `backend/internal/platform/testmigrate` 顺序执行全部迁移。

## 当前版本 12

- `000011_native_dataset_views` 把 `config_json.view_mode` 提升为 `view_type`，把单字段排序、分组转换成数组。类型映射有歧义或单双字段并存时整笔迁移失败。降级时恢复三种基础类型和扩展类型标记，已有的多字段配置继续保留。
- `000012_outbox_lease` 新增可空 `lease_id`。旧进程退出后，仍处于 `claimed` 的任务在超时重领时获得新租约。升级时须停止旧 Worker。
- 生产环境只做前向迁移。`down` 用于隔离回归测试。详见[升级说明](../../Deploy.md#升级到数据库版本-12)。

## 常用命令

```bash
make pg-reset          # 重建本地 PostgreSQL 并应用全部迁移
make migrate-up        # 应用全部向上迁移
make migrate-down      # 回滚最近一步迁移
make migration-check   # 校验迁移文件命名、成对与连续性
```
