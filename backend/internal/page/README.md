# backend/internal/page — Page 领域服务

本包是 Page 身份与 Revision 发布的唯一权威写入入口（覆盖 M1-T04 页面身份、M1-T05 发布事务、M1-T07 历史/Diff/回滚）。API Handler、Worker 或 Agent 均不得绕过本包直接写入 `page`、`revision`、`content_snapshot` 等权威表。

## 文件

| 文件 | 内容 |
|---|---|
| `types.go` | Page / Alias / Actor / Revision / ContentSnapshot / AuditEvent / OutboxEvent 类型定义与全部哨兵错误 |
| `title.go` | 标题规范化（NFC、大小写折叠、空白折叠与合法性校验） |
| `repository.go` | 手写 SQL 数据访问（ADR-0002），方法均接受可为 `nil` 的 `pgx.Tx` |
| `service.go` | 页面创建、查询、改名、别名解析、重定向及 Actor 写权限校验 |
| `publish.go` | Revision 发布事务（`runPublishTx` 为 Publish 与 Rollback 共用的核心事务逻辑） |
| `history.go` | Revision 历史列表与详情、结构 Diff 以及回滚 |
| `anchor_redirect.go` | 章节锚点解析与带全局成环检测的 `BlockRedirect` 维护（M9-T01） |
| `catalog.go` / `repository_catalog.go` | 页面目录分页检索、筛选与统计查询 |
| `snapshot_storage.go` | 历史 `ContentSnapshot` 向 S3 兼容存储的冷归档与透明回源读取 |
| `translation.go` | 中英双语页面关联、异步翻译任务编排、生命周期与回滚解绑 |

## 发布事务（Service.Publish）

入参为 `PublishParams{PageID, ActorID, ExpectedRevisionID, AST, Summary, IsMinor}`。

事务外前置校验：

1. `checkWriteActor`：确认 Actor 存在、处于 active 状态且类型属于 `{human, bot, system}`（拒绝 `ai` 直接发布）。
2. `buildSnapshot`：验证 AST 为 `type="document"` 且 `schema_version=1` 的合法 AST v1（由 `ast.ValidateJSON` 基于内嵌 JSON Schema 校验）；随后通过 `ast.CanonicalizeJSON` 生成规范字节流，由**服务端**计算 `content_hash = SHA-256(canonical)` 与 `size_bytes = len(canonical)`，不信任客户端传入的任何哈希或大小值。

事务内（`TxManager.InTx`，单事务原子提交）：

1. `SELECT page ... FOR UPDATE` —— 通过行锁将同一页面的并发发布严格串行化；
2. 乐观锁断言 `expected_revision_id == page.current_revision_id`（首次发布要求两者均为 `nil`），不匹配则返回 `ErrStaleRevision`；
3. `INSERT content_snapshot`（写入规范化 AST、哈希与字节大小）；
4. `INSERT revision`（`parent_revision_id` 指向旧 current，`visibility` 默认为 `public`）；
5. `UPDATE page.current_revision_id` —— 由数据库触发器 `page_current_revision_check` 复核目标 Revision 归属本页（兜底不变量 INV-01）；
6. `INSERT audit_event`（事件类型 `revision.published`，payload 包含 `page_id`、`revision_id`、`parent_revision_id`、`content_hash`）；
7. `INSERT outbox_event`（事件类型 `page.revision_published`，payload 在上述字段基础上补充 `schema_version`，初始状态 `pending`、`next_attempt_at = now()`，交由 Worker 按 ADR-0003 异步消费）。

## 并发与失败语义

- **并发发布**：两个携带相同 `expected_revision_id` 的并发请求，行锁确保恰有一个成功，另一个收到 `ErrStaleRevision`（HTTP 409 `stale_revision`），不会发生双写覆盖。
- **失败原子性**：事务内任一步骤失败均整体回滚，不会残留孤立的 snapshot、revision、audit 或 outbox 记录，`current_revision_id` 指针保持不变。
- **不可变性**：Revision 与 ContentSnapshot 发布后严禁修改，由 `000001` 初始化 Schema 的行级触发器拦截 `UPDATE`/`DELETE`；正文变更只能通过追加新 Revision 实现。

## 历史、Diff 与回滚（M1-T07，设计 §3.3/§4.6）

- `ListRevisions(ctx, pageID, cursor, limit)`：按 `(created_at DESC, id DESC)` 游标分页（命中索引 `revision_page_history_idx`；遵循 ADR-0008 不依赖 UUID 时间序，游标显式包含 `created_at` 与 `id`，经 base64url 编码为 `"unixnano:id"`，格式非法返回 `ErrInvalidCursor`）。每条记录冗余快照的 `content_hash` 与 `schema_version`，不读取 AST 大字段。
- `GetRevision(ctx, pageID, revisionID)`：返回单版详情（含快照 AST）。若 Revision 不存在或不属于指定页面，统一返回 `ErrRevisionNotFound`，避免跨页泄露存在性。
- `DiffRevisions(ctx, pageID, fromID, toID)`：以 `from` 为基线、`to` 为目标调用 `ast.Diff` 返回结构化 Diff；当 `from == to` 时返回空 `changes`。
- `Rollback(ctx, RollbackParams{PageID, TargetRevisionID, ActorID, Summary})`：**回滚不会原地修改历史 Revision**。系统读取目标历史快照的 AST，复用发布核心 `runPublishTx`（启用 `useCurrentExpected`，直接以行锁内读到的 current 为基线）追加一条新 Revision（`parent = 锁内 current`）。行锁会将回滚与并发发布串行化，因此回滚自身不会因过期失败，而交错到达且携带旧基线的并发 Publish 会收到 `ErrStaleRevision`。审计事件记为 `revision.rolled_back`（payload 附带 `rolled_back_to`），Outbox 仍发出 `page.revision_published` 以驱动下游投影重建。`summary` 默认为「回滚到 {target_revision_id}」，调用方可自行覆盖。

### 决策：回滚的 ContentSnapshot 去重

回滚目标内容的 canonical hash 必然与原目标版本一致。`runPublishTx` 在 `dedupSnapshot` 模式下会先按 `(content_hash, schema_version)` 查重（索引 `content_snapshot_hash_idx`）：命中则**复用已有快照行**，避免重复存储；未命中再插入新行。Revision 本身始终新建以保持历史链完整，旧 Revision 与旧快照均不被改动（INV-02）。内容寻址复用在全局生效（不限于当前页面），只要哈希相同即可保证规范化内容完全一致。

## 页面生命周期事件（M3-T04，设计 §5.2/§16）

`CreatePage` 与 `RenamePage` 均在与页面写入**同一事务**内追加审计与 Outbox 事件（通过 `emitPageEvent`，模式与发布事务一致），用于驱动 `projection` 中的未解析链接 Resolver：

| 操作 | `event_type`（audit 与 outbox 相同） | payload |
|---|---|---|
| `CreatePage` | `page.created` | `page_id` / `wiki_id` / `namespace_id` / `normalized_title` / `display_title` |
| `RenamePage`（规范化标题实际变化） | `page.renamed` | 同上 + `old_normalized_title` |

当 `RenamePage` 仅改动显示名而规范化标题不变时，标题占用未发生变化，因此不创建别名也不发送事件。消费端语义（例如歧义保持 unresolved、绝不反写权威 AST）详见 `backend/internal/projection/README.md` 的「未解析链接 Resolver（M3-T04）」一节。

## 稳定锚点与 BlockRedirect（M9-T01）

- 锚点解析顺序固定为：当前 slug → 历史 alias → BlockRedirect 链 → 目标当前 slug。重定向链上限 16 跳，成环返回 `ErrBlockRedirectLoop`，悬空目标返回 `ErrAnchorNotFound`。
- `CreateBlockRedirect` 在事务内获取命名的 `pg_advisory_xact_lock`，将整张 redirect 图的成环检测与 upsert 串行化。反方向的 `A → B` 与 `B → A` 并发写入时恰有一个成功，另一个在看到已提交边后返回 `ErrBlockRedirectLoop`；更长链路及改写已有 source 均遵循同样边界。
- 咨询锁仅作用于 BlockRedirect 权威写事务，并在事务提交或回滚时自动释放；只读锚点解析不加锁，不影响读取性能与语义。

## 错误码映射（cmd/api → 契约 Error 模型）

| 哨兵错误 | HTTP | `code` |
|---|---|---|
| `ErrInvalidTitle` / `ErrInvalidAST` / `ErrInvalidCursor` | 400 | `validation_failed` |
| `ErrInvalidActor` / `ErrActorNotAllowed` | 403 | `forbidden` |
| `ErrPageNotFound` / `ErrNamespaceNotFound` / `ErrRevisionNotFound` | 404 | `not_found` |
| `ErrTitleConflict` | 409 | `conflict` |
| `ErrStaleRevision` | 409 | `stale_revision` |
| `ErrRedirectLoop` / `ErrRedirectTooDeep` | 422 | `validation_failed` |
| 其他 | 500 | `internal` |

错误响应体统一由 `backend/internal/platform/httpx` 输出，其中的 `request_id` 取自 RequestID 中间件写入的上下文，与响应头 `X-Request-ID` 保持一致。
