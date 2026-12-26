# PostgreSQL 与对象存储备份恢复 Runbook

> 本 Runbook 为运维人员手动执行的灾备流程，不属于 `scripts/deploy-production.sh`。日常部署不会创建、保留或轮换此处的备份，部署成功后的清理脚本也不会扫描你指定的 `BACKUP_DIR`。备份介质、保留周期与静态加密由部署方另行负责。

## 安全边界

- 恢复操作仅允许在显式设置 `RESTORE_ENVIRONMENT=drill` 时执行，若检测到 `ENV`、`APP_ENV` 或 `ANBY_ENV` 为 `production`/`prod` 将立即拒绝。
- PostgreSQL 目标库名必须是不存在的新库且匹配 `wiki_restore_[a-z0-9_]+`；脚本绝不覆盖已有数据库，也不会对既有库执行 `dropdb`。
- 对象存储目标桶必须是不存在、与源桶不同且名称包含 `-restore-` 的新桶。
- 确认令牌与目标资源名强绑定，防止误复用旧命令导致操作错库或错桶。
- 凭据一律经由 `PGPASSWORD`/`.pgpass`、`AWS_*` 或 `S3_*` 环境变量注入。严禁开启 `set -x`，严禁将含敏感信息的命令或环境变量贴入工单。
- PostgreSQL 备份包含 `local_account`、`oauth_grant`、`oauth_signing_key`、`system_mail_config` 等敏感数据，备份目录须采用加密存储、最小权限与定期清理策略；脚本内的 `umask 077` 不能替代静态加密。

## PostgreSQL 备份

要求本地 PostgreSQL 客户端主版本与服务端兼容，且在整个 dump 及权威快照导出期间停止应用写入。设置 `BACKUP_WRITE_QUIESCED=YES` 仅代表人工确认，不会自动切断业务流量。

```bash
export PATH="/opt/homebrew/opt/postgresql@17/bin:$PATH"
export PGHOST=127.0.0.1
export PGPORT=55432
export PGUSER=wiki
export SOURCE_DB_NAME=wiki
export BACKUP_DIR=/secure/backups/anby-pg-$(date -u +%Y%m%dT%H%M%SZ)
export BACKUP_WRITE_QUIESCED=YES

/bin/sh scripts/backup/postgres-backup.sh
```

备份产物：

| 文件 | 用途 |
|---|---|
| `database.dump` | `pg_dump` custom-format 备份文件 |
| `database.dump.sha256` | `database.dump` 的 SHA-256 校验值 |
| `authority.tsv` | 74 张权威表（含 `oauth_grant` 等持久授权与配置表）的行数及确定性全行 SHA-256 |
| `authority.tsv.sha256` | 权威快照文件的 SHA-256 校验值 |
| `metadata.env` | 备份格式、Schema 与 PostgreSQL 版本、时间戳及实测 RPO（不含连接串或机密） |

脚本在单个 `REPEATABLE READ` 只读事务内流式导出权威行，并在本地按表计算 SHA-256，不依赖 `pgcrypto` 扩展。投影表、Outbox、AI 用量遥测与短期认证令牌/授权码/票据不计入权威快照。

## PostgreSQL 恢复演练

先选定一个从未使用过的新库名。默认策略为「失败时清理新建库，成功后保留以供人工核验」；若希望演练结束后自动清理，请设置 `RESTORE_CLEANUP=always`。

```bash
export PATH="/opt/homebrew/opt/postgresql@17/bin:$PATH"
export PGHOST=127.0.0.1
export PGPORT=55432
export PGUSER=wiki
export PGSSLMODE=disable
export BACKUP_DIR=/secure/backups/anby-pg-20260723T070105Z
export RESTORE_DB_NAME=wiki_restore_m7t06_20260723
export RESTORE_REPORT_DIR=/secure/reports/wiki_restore_m7t06_20260723
export RESTORE_ENVIRONMENT=drill
export RESTORE_CONFIRM="CREATE_NEW_DATABASE:$RESTORE_DB_NAME"
export RESTORE_CLEANUP=always

/bin/sh scripts/backup/postgres-restore-verify.sh
```

固定执行顺序：

1. 校验 `database.dump`、权威快照 SHA-256 与备份目录完整性；
2. 确认源库与目标库不同且目标库不存在，随后执行 `createdb` 与 `pg_restore --exit-on-error`；
3. 比对恢复库与备份包的权威表行数及 SHA-256；
4. 运行首次只读 `cmd/doctor` 巡检；
5. 使用 PostgreSQL Search 后端运行 `cmd/worker -rebuild-all` 重建投影；
6. 运行第二次 `cmd/doctor`，并再次比对权威表行数与 SHA-256；
7. 写出 `restore-metrics.env`，并按 `RESTORE_CLEANUP` 策略决定是否删除本次新建的演练库。

若首次 `doctor` 仅报告需按常规流程重放的 `dead` Outbox 事件，可显式追加：

```bash
export RESTORE_REPLAY_DEAD=YES
```

此时脚本会保留首次 `doctor` 报告，对新恢复库执行 `cmd/worker -replay-dead` 后再全量重建。若最终 `doctor` 仍存在 `error`/`critical` 问题，整体演练判定失败。严禁借该选项掩盖 `DOC_*`、`REF_*`、证据链或其他权威数据异常。

## 对象存储备份

优先使用 AWS CLI；未安装时可设置 `OBJECT_CLI=mc` 改用 MinIO Client。Endpoint、存储桶名与访问凭据均从环境变量读取。

```bash
export S3_ENDPOINT=https://s3.example.internal
export S3_BUCKET=wiki-assets
export S3_REGION=us-east-1
export S3_ACCESS_KEY=...
export S3_SECRET_KEY=...
export OBJECT_CLI=aws
export BACKUP_DIR=/secure/backups/anby-objects-$(date -u +%Y%m%dT%H%M%SZ)

/bin/sh scripts/backup/object-storage-backup.sh
```

产物包含 `objects/`、`manifest.tsv`、`manifest.tsv.sha256` 与 `metadata.env`。`manifest.tsv` 每行仅记录 SHA-256、字节数与对象键，不包含对象正文、Endpoint 或凭据。

## 对象存储恢复演练

```bash
export BACKUP_DIR=/secure/backups/anby-objects-20260723T070000Z
export RESTORE_BUCKET=wiki-assets-restore-20260723
export RESTORE_ENVIRONMENT=drill
export OBJECT_RESTORE_CONFIRM="CREATE_NEW_BUCKET:$RESTORE_BUCKET"
export OBJECT_RESTORE_REPORT=/secure/reports/wiki-assets-restore-20260723.env
export OBJECT_RESTORE_CLEANUP=always

/bin/sh scripts/backup/object-storage-restore-verify.sh
```

恢复演练先校验 `manifest.tsv` 自身及本地镜像，再创建新存储桶、上传全部对象、重新下载至临时目录并重算 manifest。一旦出现对象缺失、多余对象、大小不符或 SHA-256 差异即宣告失败。失败时默认仅清理本次脚本新建的桶，绝不删除预先存在的存储桶。

## RPO/RTO 口径

- **PostgreSQL RPO**：从写入静默开始至备份包完成校验的实测耗时；持续写入的生产系统应配置 WAL/PITR，切勿将本脚本的静默窗口当作持续备份方案。
- **对象存储 RPO**：从存储桶镜像开始至 manifest 校验完成的耗时；若镜像期间存在并发写入，应依赖存储桶版本控制（versioning）或一致性快照能力。
- **RTO**：从新建恢复资源开始，直至数据恢复、完整性校验、Projection/Search 全量重建与最终 `doctor` 全部通过的总时长。
- 数据量较小时，`go run` 的编译耗时会在 RTO 中占比偏高；生产环境正式测算应使用同版本预编译的 `doctor` 与 `worker` 二进制。

## 失败处置

- **校验和或权威快照不符**：立即隔离该备份包，禁止用于恢复或上线；排查静默窗口内是否存在漏网写入后重新备份。
- **首次 `doctor` 失败**：留存报告；权威数据异常须经 Proposal 或领域服务修复，`dead` Outbox 仅可按显式重放流程处置。
- **投影重建失败**：保留恢复库与报告，排查 Builder 或 Search 后端异常，切勿手改 `projection_state`。
- **最终 `doctor` 失败**：判定恢复验收不通过，禁止切流。
- **资源清理失败**：核对报告中的目标名称，确认确为本次演练新建的资源后再手动删除，禁止使用通配符或模糊匹配批量删除。
