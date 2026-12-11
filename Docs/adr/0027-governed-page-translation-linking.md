# ADR-0027：受治理的双语页面译文关联（`link_page_translation`）

- 状态：已接受
- 日期：2026-12-12

## 背景

既有中英双语能力（`page_translation` 表）仅支持通过 `POST /api/v1/pages/{id}/translations`（或导入发布自动入队）触发服务端 Worker 调用站点模型完成槽位翻译并写入关联关系，`page_translation.event_id` 为 `NOT NULL` 外键指向 `outbox_event(id)`。当外部受治理 Agent 或人工编辑通过 `Proposal` 直接创建或维护中英双语页面时，无法将两个页面原子写入 `page_translation`，导致阅读页缺少顶栏中/英语言切换及按用户默认阅读语言自动落位能力。

## 决策

1. **允许已完成的直连译文关系不绑定异步 Outbox 事件**：
   - 新增连续迁移 `000010_page_translation_direct_link.{up,down}.sql`，将 `page_translation.event_id` 放宽为可空，并新增表级约束 `CHECK ((status = 'done' AND target_page_id IS NOT NULL) OR event_id IS NOT NULL)`，保持所有未完成异步翻译任务（`pending`/`failed`）必须绑定有效 Outbox 事件的不变式。
   - `page.Service.translation` 查询改用 `LEFT JOIN outbox_event`，确保无异步事件的已完成直连译文双向可见；异步 Worker 的 `CompleteTranslation`/`FailTranslation` 显式拒绝零值 `event_id`。

2. **新增 `ProposalOperation` v1 类型 `link_page_translation`**：
   - `target` 要求 `{ wiki_id, page_id }`（源页面，支持同一 `Proposal` 内预分配的 `create_page` UUID 或既有已发布页面）。
   - `payload` 要求 `{ target_page_id }`（目标译文页面，同样支持同批次 `create_page` UUID 或既有已发布页面）。
   - 在 `ApplyService` 中于页面创建与正文发布阶段之后执行，保障源/目标页面均已落库且持有 `current_revision_id`；操作要求执行者对源页与目标页同时具备编辑权限。
   - 领域写入只经 `page.Service.LinkTranslationInTx`：按固定 UUID 顺序加行锁防死锁，校验两页同 Wiki、未删除、均已发布且分属相反受支持语言（`en` ↔ `zh-Hans`）；若源页存在未完成的 `pending`/`failed` 异步翻译请求则原子替换为已完成直连关系（同时使在途异步翻译安全失效）；若任一页面已存在冲突的活跃译文绑定则返回 `page.ErrTranslationConflict`（HTTP 409）。

3. **完整审计与整批补偿回滚**：
   - `LinkTranslationInTx` 在事务内记录 `page.translation_linked` 审计事件（携带 `change_batch_id`、`source_page_id` 与 `target_page_id`）。
   - `RollbackService` 回放 `page.translation_linked` 逆操作时调用 `page.Service.RollbackLinkedTranslationInTx`，核验该直连行未被后续修改后移除绑定并记录 `page.translation_unlinked`；与同批次 `create_page` 一起回滚时先解绑再软删除页面。

## 影响

- 新增 `000010_page_translation_direct_link.{up,down}.sql`，同步更新 `infra/deploy/.env.example` 中 `MIGRATION_EXPECTED_VERSION=10`。
- 更新 `contracts/schemas/proposal-operation/v1/operation.schema.json` 与 `contracts/openapi/openapi.yaml`，并经 `make gen-client` 同步 `contracts/generated/typescript`。
- `apps/web` 提案详情组件识别 `link_page_translation` 展示中文操作标签与目标页摘要；既有阅读页语言切换与默认语言自动跳转直接复用 `listPageTranslations`，无需额外接口。
