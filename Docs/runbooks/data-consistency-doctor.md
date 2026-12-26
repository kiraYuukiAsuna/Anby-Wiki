# 数据一致性巡检 Runbook

## 适用范围

`cmd/doctor` 对 PostgreSQL 执行一次性一致性巡检，默认严格只读，适用于发布前门禁、定期健康检查、灾备恢复验收以及线上故障排查。

本工具不替代数据库约束，也不会自动改写权威百科数据；凡涉及 Page、Revision、Entity、Claim、Citation 等权威数据的修复，必须通过 Proposal 或对应领域服务完成。

## 快速执行

在 `backend/` 目录下运行：

```bash
DATABASE_URL='postgres://...' go run ./cmd/doctor
```

输出机器可读的 JSON 报告：

```bash
DATABASE_URL='postgres://...' go run ./cmd/doctor -format json > doctor-report.json
```

自定义 Outbox `claimed` 卡死判定阈值：

```bash
DATABASE_URL='postgres://...' go run ./cmd/doctor -claimed-stuck-after 15m
```

清理过期的 OAuth 凭据可运行下列命令。

```bash
DATABASE_URL='postgres://...' go run ./cmd/doctor -repair-expired-sessions
```

`-repair-expired-sessions` 在单个事务中删除已过期的 `oauth_access_token`、`oauth_refresh_token`，以及已使用或过期的 `oauth_ws_ticket` 和 `oauth_authorization_code`。该命令保留 `oauth_grant` 和权威百科数据。

## 退出码

| 退出码 | 含义 | 值班动作 |
|---|---|---|
| `0` | 无 `error` / `critical` 问题 | 可继续门禁，仍建议人工复核 `warning` 项 |
| `1` | 检出 `error` 或 `critical` 问题 | 阻断发布或恢复验收，按对应 issue code 逐项处置 |
| `2` | 命令行参数错误 | 修正 flag 参数后重试 |
| `3` | 数据库连接、查询或报告输出失败 | 排查运行环境；本次结果不能作为健康证明 |

## 严重级别

| 级别 | 语义 |
|---|---|
| `critical` | 权威内容、不可变保护机制或核心证据链可能已受损，立即阻断 |
| `error` | 引用、投影或异步队列已出现不一致，须修复后重跑验证 |
| `warning` | 存在可安全清理的临时状态或治理质量缺口 |
| `info` | 仅作信息记录，不影响退出码 |

## Issue Code

### 文档与不可变性

| Code | 含义 | 处置 |
|---|---|---|
| `DOC_CURRENT_REVISION_MISSING` | `current_revision_id` 指向不存在的 Revision | 停止写入，经 Page 领域服务或 Proposal 恢复 |
| `DOC_CURRENT_REVISION_OWNER_MISMATCH` | 当前 Revision 不属于对应 Page | 核查发布事务与触发器，经领域服务修复 |
| `DOC_IMMUTABLE_TRIGGER_MISSING` | 16 个不可变/禁删保护触发器之一缺失或被禁用（涵盖 `revision`、`content_snapshot`、`audit_event`、`entity`、`claim`、`asset_revision`、`source_version`、`source_chunk`、`citation`、`proposal_operation`、`import_extraction`、`import_plan`、`component_version`、`bulk_review_batch_item`、`change_tag`、`change_tag_assignment`） | 立即停止权威写入，恢复经审核的 Schema |
| `DOC_CONTENT_INVALID` | `ContentSnapshot` 无法执行规范化（canonicalize） | 隔离受损 Revision，发布替代 Revision |
| `DOC_CONTENT_HASH_MISMATCH` | 规范化 AST 哈希校验不符 | 隔离受损 Revision，审计写入链路 |
| `DOC_CONTENT_SIZE_MISMATCH` | 规范化 AST 字节大小不符 | 审计发布链路 |
| `EVIDENCE_SOURCE_CHUNK_HASH_MISMATCH` | `SourceChunk` 文本哈希不符 | 隔离关联 Citation，补建替代证据 |
| `EVIDENCE_CITATION_QUOTATION_HASH_MISMATCH` | 引文内容与记录哈希不符 | 创建替代 Citation，经 Proposal 替换 |

### 引用与证据

| Code | 含义 |
|---|---|
| `REF_PAGE_ORPHAN` | Current AST 引用了不存在的 Page |
| `REF_ENTITY_ORPHAN` | Current AST 引用了不存在的 Entity |
| `REF_CLAIM_ORPHAN` | Current AST 引用了不存在的 Claim |
| `REF_CITATION_ORPHAN` | Current AST 引用了不存在的 Citation |
| `REF_ASSET_REVISION_ORPHAN` | Current AST 媒体块引用了不存在的 `AssetRevision` |
| `REF_ACTOR_ORPHAN` | Current AST Mention 引用了不存在的 Actor |
| `EVIDENCE_CLAIM_SOURCE_ORPHAN` | `ClaimSource` 关联的 Claim 或 Citation 缺失 |
| `EVIDENCE_CITATION_VERSION_ORPHAN` | Citation 关联的 `SourceVersion` 或 `Source` 缺失 |
| `EVIDENCE_CITATION_CHUNK_VERSION_MISMATCH` | Citation 与 `SourceChunk` 不属于同一 `SourceVersion` |
| `EVIDENCE_PUBLISHED_CLAIM_WITHOUT_SOURCE` | 已发布 Claim 缺少证据来源（`warning`） |

所有权威引用问题均须经由 Proposal 或领域服务修复，严禁直接手改 AST JSON、`ClaimSource` 或 `Citation`。

### 投影与 Search

| Code | 含义 |
|---|---|
| `PROJECTION_STATE_MISSING` | 已发布页面缺少对应 Builder 的状态记录 |
| `PROJECTION_STATE_ERROR` | Builder 状态为 `error` |
| `PROJECTION_SOURCE_REVISION_STALE` | 状态记录的来源版本落后于 Current Revision |
| `PROJECTION_ROW_SOURCE_REVISION_STALE` | 投影数据行的来源版本落后于 Current Revision |
| `SEARCH_SOURCE_REVISION_STALE` | Search 文档的来源版本落后于 Current Revision |

巡检覆盖 Worker 注册的全部 11 类页面投影，包括 `related_pages` 和 `rendered_sections`。分节检查同时核对章节内容和块定位表的来源版本。先确认权威数据健康，再重建受影响的页面。

确认同一页面不存在 `DOC_*` / `REF_*` 级 `critical` 问题后，使用既有 Worker Rebuilder 修复：

```bash
DATABASE_URL='postgres://...' go run ./cmd/worker -rebuild-page <page-uuid>
DATABASE_URL='postgres://...' go run ./cmd/worker -rebuild-all
```

重建完成后必须复跑 `doctor` 验证；严禁为消除告警而直接修改 `projection_state`。

### Outbox 与 Auth

| Code | 含义 | 处置 |
|---|---|---|
| `OUTBOX_CLAIM_STUCK` | 事件处于 `claimed` 状态超时或 `claimed_at` 为空 | 确认无存活消费者仍持有该租约后，按 Outbox 恢复流程处置 |
| `OUTBOX_DEAD` | 事件已进入死信（`dead`） | 排查 `last_error` 并修复根因，再按 Worker 重放流程恢复 |
| `AUTH_SESSION_EXPIRED` | 存在过期令牌或可清理的 WebSocket 票据 | 可显式执行 `-repair-expired-sessions` 清理 |
| `AUTH_CLI_CODE_EXPIRED` | 存在已使用或过期的 OAuth 授权码 | 同上 |

`doctor` 既不会自动重放死信事件，也不会自动释放卡死的 `claimed` 事件。

## JSON 稳定性

- 当前报告格式 `version` 为 `m9-t08-v1`。
- 自动化脚本应基于 `code` 与 `severity` 做判定，切勿解析中文 `message`。
- `issues` 数组按 `code`、`resource_type`、`resource_id` 稳定排序。
- 报告内容不包含 AST 正文、来源原文、Token、登录机密、`last_error` 或个人敏感信息。

## 已知 Blocker

- 验证 `asset_revision.content_hash` 对应的真实对象字节需要只读访问对象存储并流式计算摘要；本工具目前仅连接 PostgreSQL，暂不覆盖对象存储字节级核验。
- 权威数据损坏尚无 `doctor` 自动修复路径；在对应 Proposal/领域服务运维工具完善前，所有 `critical` 问题均作为发布阻断项处理。
