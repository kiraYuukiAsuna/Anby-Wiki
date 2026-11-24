# projection — Outbox 消费框架（M3-T01）

设计依据：ADR-0003、设计文档 §15（Projection 与自动重建）及 §16（事件与最终一致性）。本包提供 `outbox_event` 表的可靠消费框架；M3-T02 的 Projection Builder 与 M3-T03+ 的各类投影（链接、渲染、搜索等）均以 Handler 形态接入本框架。

## 投递语义：至少一次

在 Handler 返回成功**之前**，事件可能因以下情况被重复投递：

- Worker 进程在 Handler 执行中途或标记 `done` 前崩溃，租约到期后事件被其他实例重新领取；
- 长耗时 Handler 未及时续租，导致租约过期后事件被其他 Consumer 抢占。

本框架不提供恰好一次（exactly-once）保证，**所有 Handler 必须实现幂等**。

## Handler 幂等契约

- 每条 `Event` 携带全局唯一的 `IdempotencyKey`（即事件 ID 的字符串形式），供 Handler 去重。跨进程与重启场景下的幂等必须落到存储层（借助投影表唯一约束与 `UPSERT`，按 `IdempotencyKey` 或 `(projection, source_revision_id)` 去重）。
- **版本防护（设计 §15）**：投影 Handler 在写入前必须核验事件的 `revision_id` 仍为页面当前 Revision，严禁旧 Revision 事件覆盖新投影——该逻辑由 M3-T02 的 Projection Builder 统一兜底。

## 领取与租约

领取动作在单个事务内原子完成并提交：

```sql
SELECT ... FROM outbox_event
WHERE status IN ('pending','claimed')
  AND next_attempt_at <= now()
  AND (status = 'pending' OR claimed_at < now() - $lease)
ORDER BY created_at
LIMIT $batch FOR UPDATE SKIP LOCKED;
-- 同事务：
UPDATE outbox_event SET status='claimed', claimed_at=now(),
       attempt_count=attempt_count+1 WHERE id = ANY($ids);
```

- `FOR UPDATE SKIP LOCKED` 确保多 Consumer 并发时同一行不会被重复领取。
- 领取事务提交后，Handler 在事务外执行；若进程意外崩溃留下 `claimed` 记录，待 `claimed_at < now() - LeaseDuration` 后即可由任意存活 Consumer 重新接管。
- 长耗时 Handler 应定期调用 `Consumer.RenewLease(ctx, eventID)` 刷新 `claimed_at`（间隔须明显短于 `LeaseDuration`），防止中途被抢占。

## 配置与退避参数

| 配置 | 默认 | 说明 |
|---|---|---|
| `BatchSize` | 20 | 单次领取事件上限 |
| `PollInterval` | 500ms | 队列空闲时的轮询间隔 |
| `LeaseDuration` | 30s | 领取租约时长（即崩溃恢复窗口） |
| `MaxAttempts` | 10 | 最大尝试次数（含首次），耗尽后转入死信 |
| `BackoffBase` | 1s | 指数退避基数 |
| `ShutdownTimeout` | 10s | 优雅停机时等待在途事件的最长时间 |

第 `n` 次失败后的退避时长为 `min(BackoffBase * 2^(n-1), 5min)`，并叠加 ±10% jitter。失败后事件状态重置为 `pending` 并更新 `last_error` 与 `next_attempt_at`；当 `attempt_count >= MaxAttempts` 时标记为 `dead`。

## 死信处理流程

`status='dead'` 的事件不会再被自动领取，框架会输出 Error 级结构化日志（含 `event_id`、`event_type`、`attempt_count`、`last_error`）。标准处置流程：

1. 通过监控指标与日志告警感知死信积压（见 M3-T07 `-metrics` 与常驻指标日志）；
2. 人工排查根因并修复（如投影逻辑缺陷或脏数据问题）；
3. 修复上线后执行 `go run ./cmd/worker -replay-dead`，将所有 `dead` 记录的 `status`、`attempt_count` 与 `next_attempt_at` 重置为可立即领取的 `pending`（Builder 仍须保持幂等）。

## 优雅关闭

`Run(ctx)` 在 `ctx` 取消后立即停止领取新批次，同时继续执行在途事件，最长等待 `ShutdownTimeout`。超时后强制取消 Handler 的 `ctx`；未完成的事件保留为 `claimed`，待租约过期后自动重新投递，确保不丢事件。

---

# projection — Projection 通用框架（M3-T02）

设计依据：设计 §15（每个投影须记录来源 Revision，旧 Revision 任务不得覆盖新投影）与 §16（投影失败须记录状态、支持重试与按 Page 重建）。本框架在 M3-T01 消费框架之上封装了 Builder 契约、版本防护、状态簿记与运维重建命令；各业务投影（如 `PageLinkProjection`）均作为 Builder 注册接入。

## Builder 契约

```go
type Builder interface {
    Type() string                                              // 投影类型标识，如 "page_links"
    Rebuild(ctx, tx, pageID, revisionID) error                 // 从权威 AST 重建该页本投影
    HandleEvent(ctx, event) error                              // 处理一条 Outbox 事件
}
```

- `Rebuild` 运行于调用方传入的事务 `tx` 中：`revisionID` 为页面当前 Revision，权威 AST 通过 `RevisionAST(ctx, tx, revisionID)` 在同一事务内读取；返回 error 即回滚整个重建事务。
- `HandleEvent` 的标准实现可直接委托 `HandleRebuildEvent(ctx, pool, b, pageID)`（单事务内读取当前 Revision → 执行 Rebuild → 提交）。
- Builder 必须幂等：对同一 `(pageID, revisionID)` 反复调用 `Rebuild` 应产生一致结果。
- Builder 通过 `Registry` 集中注册（`reg.Register(b)`，传入 `nil` 或重复 `Type` 会直接 panic），在 `cmd/worker` 启动时装配；事件分发与重建命令均通过注册表遍历执行。

## 版本防护语义（设计 §15，INV-04）

使用 `WithVersionGuard(b, pool, logger)` 包装 Builder 后，在处理 `page.revision_published` 事件时会执行前后双重断言：

1. 解析 payload 中的 `revision_id`，**处理前**校验其仍等于 `page.current_revision_id`；
2. 内层处理完成后**再次校验**（防范处理耗时期间页面又发布了新 Revision）。

任一校验未通过即判定为「跳过」：记录 info 日志并将事件标记成功（`done`），避免旧 Revision 任务陷入无效重试或覆盖新投影；最新状态由新 Revision 自己的事件（或 `-rebuild-page`）负责推进。被跳过的 Builder 不更新 `projection_state`。不含 `revision_id` 的事件直接透传给内层 Builder。

`cmd/worker` 通过 `NewRevisionPublishedHandler(pool, registry, logger)` 将 `page.revision_published` 扇出给注册表中的全部 Builder（各自带版本防护）。只要任一 Builder 失败，该 Builder 记入 `error` 状态，整条事件进入退避重试（已成功的 Builder 凭借幂等安全承受重放）。

## projection_state 状态簿记

初始化 Schema 创建了 `projection_state` 表，主键为 `(aggregate_type, aggregate_id, projection_type)`，记录 `source_revision_id`（外键指向 `revision`）、`status`（`ok`/`error`）、`projected_at` 与 `last_error`。写入统一使用 `UpsertState(ctx, q, state)`（`q` 可为 pool 或 tx）及 `OKState` / `ErrorState` 构造器：

- **事件路径**：分发器在 Builder 事务外尽力（best-effort）簿记，写库失败仅记 warn 日志；
- **重建路径**：`RebuildPage` 在重建事务内同步簿记，与投影数据同事务提交或回滚。

## 重建命令（投影可丢弃、可重建）

```bash
# 重建指定页面的全部已注册投影（未发布页面跳过；页面不存在退出码 1）
go run ./cmd/worker -rebuild-page <page-uuid>

# 全量重放：分页扫描全部活页面逐页重建，单页失败收集进报告继续，
# 有失败时退出码 1
go run ./cmd/worker -rebuild-all
```

两个命令均为一次性任务，执行完毕即退出，不进入常驻消费循环。对应的程序级 API 为 `Rebuilder.RebuildPage(ctx, pageID) (rebuilt bool, err error)`（未发布页面返回 `(false, nil)` 并记 info 日志）与 `Rebuilder.RebuildAll(ctx) (*RebuildReport, error)`（报告包含 `Total` / `Rebuilt` / `Skipped` / `Failed` 及逐页失败明细）。

---

# projection — 页面链接与目录投影（M3-T03）

设计依据：设计 §18.9（页面关系投影）、§9/§18.1（章节锚点）、§17.3（关系查询走投影表）。相关表定义于唯一初始化 Schema；两个 Builder 均在 `cmd/worker` 的 `registerBuilders` 中注册，事件路径（`page.revision_published`）与 `RebuildPage`/`RebuildAll` 共享同一份 `Rebuild` 实现。

## PageLinksBuilder（type `page_links`）

遍历 AST 收集全部 `page_reference` 行内节点并写入 `page_link_projection`（`external_link` 由 M3-T06 独立处理）：

- **已解析引用（设计 §5.1）**：`resolution_status='resolved'`，`target_page_id` 取自 AST，若有 `target_heading_block_id` 则写入 `target_anchor_block_id`，`display_text` 取节点的 `display_text`；
- **未解析引用（设计 §5.2）**：`resolution_status='unresolved'`，`target_namespace_id` 在落库时通过子查询将 AST 的 `target_namespace`（namespace key）解析为同 Wiki 下的 namespace ID（无法解析时存 `NULL`），`target_title` 与 `display_text` 均记录 `normalized_title`（未解析节点不含 `display_text` 字段）。

定位键由两部分组成：`source_block_id` 为所属 Block ID，`source_node_id` 为行内节点在 Block `content` 中的序号路径字符串（v1 行内层为扁平数组，即下标的十进制表示）。

写入策略：在事务内先 `DELETE WHERE source_page_id` 再全量重插，保证幂等与随时可重建。

## OutlineBuilder（type `document_outline`）

按文档顺序遍历 `heading` Block，在同一事务内同步写入两张结构同构的表（`page_anchor` 额外包含 `current_slug`）：

- `document_outline_projection`：阅读页目录（TOC）数据源；
- `page_anchor`：章节锚点表（设计 §9 约定 `page_id + heading_block_id` 为权威身份，slug 仅作展示地址）。

推导规则（`buildOutlineRows`，纯函数计算）：

- **parent**：利用层级栈推导——持续弹栈直至栈顶 `level < 当前 level`，此时栈顶即为父节点；遇跳级标题（如 H1 后直接接 H3）时，父节点指向最近更低层级的标题（H1）；
- **position_key**：同级从 1 起递增的序号路径（如 `'1.2.3'`），栈深度即路径层级，同级重复出现时在既有计数上递增（例如 H1→H2→H2 生成 `1`、`1.1`、`1.2`）；
- **title**：提取标题纯文本——`text`/`inline_code` 取 `text`，`page_reference` 取 `display_text`（未解析时取 `normalized_title`），`external_link` 取 `display_text`。

写入策略：事务内两表均采用 `DELETE WHERE page_id` 全删重插，保证幂等。

## 锚点 slug 规则（`slug.go`，确定性纯函数）

`anchorSlug(title)` 按以下四步计算：

1. Unicode 小写折叠（逐 rune 执行 `unicode.ToLower`）；
2. 将空白字符与连字符统一折叠为单个连字符，并去除首尾连字符；
3. 保留所有 Unicode 字母（`unicode.IsLetter`，CJK 等字符原样保留、不转拼音）与数字，过滤其余标点、符号与下划线；
4. 若结果为空，则回退为 `section`。

`slugAssigner` 负责同页去重：按文档顺序依次分配，重复的基础 slug 追加 `-2`、`-3` 后缀（同时规避与「基础 slug 自身已带数字后缀」的标题发生碰撞）。同一文档按相同遍历顺序始终产出完全一致的 slug 集合。

## 投影查询 API（`query.go` + cmd/api，设计 §17.3）

以下接口仅查询当前登录 Wiki（OpenAPI tag `projection`），直接读取投影表而不扫描 AST，数据保持最终一致：

- `GET /api/v1/pages/{id}/backlinks?cursor=&page_size=`：返回指向本页的已解析引用来源（来源页 ID、标题、`source_block_id`、`display_text`），按 `(source_page_id, source_block_id, source_node_id)` 升序游标分页；
- `GET /api/v1/pages/{id}/outline`：联查 `document_outline` 与 `page_anchor`，返回含 `slug` 与 `position_key` 的目录树，按 `position_key` 数值序排列，供阅读页 TOC 渲染；
- `GET /api/v1/pages/{id}/references`：仅当 `citation_usage` 追平 Current Revision 时返回 `ready=true`；按全文首次出现顺序合并同一 Citation，返回 Source/Version 元数据、Locator、核对引文及全部正文出现位置，支撑统一编号与 a/b/c 多点回链；
- `GET /api/v1/pages/{id}/related`：只读 `page_related_projection`，最多返回 12 个可解释的相关页候选及推荐理由；结果绑定 Current Revision，陈旧投影不会冒充当前结果。

错误语义与阅读接口保持一致：页面不存在返回 `404`，软删除返回 `410`，游标非法返回 `400`。

## RelatedPagesBuilder（type `related_pages`）

`builder_related.go` 综合可重建的页面链接、权威 Collection 成员、页面主 Entity 及 Entity 图谱边计算确定性得分，并将正文链接、反链/双向链接、共同 Collection、同一主 Entity 与一跳图谱关系生成可展示的推荐理由。每个 Collection 最多采样 24 个稳定候选，最终每页只落盘得分最高的 12 条，防止超大 Collection 导致单页构建成本失控。

页面发布与链接解析、Collection 成员替换、Page–Entity 绑定调整、Claim 图谱变动、Entity 合并/回滚及页面删除，都会触发受影响页面重建；重建前会先对旧关联邻居做快照并一并刷新，确保关系解除后不残留陈旧推荐。该表与 `projection_state` 均属于可随时清空重建的派生数据，绝不反向修改 Page、Collection、Entity 或 Claim。

页面的 Collection 反向归属则由 Collection 领域的 `GET /api/v1/pages/{id}/collections` 提供，涵盖直接页面成员、主 Entity 成员与动态规则命中并标明 `membership_source`，并非 Related 投影的派生权威状态。

---

# projection — 未解析链接 Resolver（M3-T04）

设计依据：设计 §5.2（后台 Resolver 在新页面创建后自动尝试解析未解析的页面引用）与 §15（旧 Revision 任务不得覆盖新投影）。实现位于 `resolver.go`。

## 原则：只影响投影，不改权威 AST

Resolver 的自动解析**仅更新 `page_link_projection`**（展示层）：命中唯一目标后，将 `resolution_status` 置为 `resolved` 并填充 `target_page_id`。`ContentSnapshot` 与 AST 中的原始引用保持未解析形态，直至人工或 Proposal 显式改写——严格遵守「投影可丢弃重建、权威内容不经投影反写」原则（设计 §3.1）。

## 触发点

1. **`page.created` / `page.renamed` 事件**（由 `page` 领域在创建/改名事务内写入 Outbox，payload 携带 `namespace_id` 与 `normalized_title`）：按 `(target_namespace_id, target_title = normalized_title)` 检索 `page_link_projection` 中的 `unresolved` 行并尝试解析。改名仅针对新标题触发——已解析行绑定的是稳定 `target_page_id` 而非标题，旧标题上已 `resolved` 的行无需变动。
2. **`page.revision_published` 路径的 hook（`WrapPublishedHandler`）**：在所有 Builder 分发成功后，针对该页当前 Revision 投影中的全部未解析行再执行一次 `ResolvePageLinks(ctx, pageID)`。

## 解析语义

- **候选集合**：该 namespace 下 `normalized_title` 命中的活跃页面，与别名表（`page_alias`）命中的活跃页面取 `UNION` 去重。
- **恰好一个候选**：更新匹配的 `unresolved` 行，置为 `resolution_status='resolved', target_page_id=候选`。
- **多个候选（歧义）**：保持 `unresolved` 并记 info 日志（附候选数），不做猜测性绑定，将消歧交由人工或 Proposal 处理。
- **版本防护（设计 §15）**：仅更新 `source_revision_id` 仍等于来源页 `current_revision_id` 的行，避免迟到的生命周期事件污染旧 Revision 投影。
- **幂等性**：候选匹配与更新均基于数据库现状（不依赖事件外部状态），重复投递结果完全一致。

## 决策：乱序兜底走 published hook

`page.created` 事件可能早于引用页的 `page.revision_published` 被消费（此时投影行尚未生成，属于正常的 no-op）。为确保两种事件到达顺序都能收敛到最终一致，`published` 分发完成后会固定调用一次 `ResolvePageLinks`，对该页当前 Revision 投影中的每个未解析 `(namespace, title)` 重新匹配候选。以每次发布多一次轻量查询的代价，换取对事件乱序的完全免疫。

## Worker 注册（cmd/worker）

```go
resolver := projection.NewLinkResolver(pool, logger)
consumer.Register(page.OutboxEventPageCreated, resolver)
consumer.Register(page.OutboxEventPageRenamed, resolver)
consumer.Register(page.OutboxEventRevisionPublished,
    resolver.WrapPublishedHandler(projection.NewRevisionPublishedHandler(pool, registry, logger)))
```

---

# projection — RenderedPage 渲染投影（M3-T05）

设计依据：设计 §15（投影记录来源 Revision）与 §17.1（阅读路径：`CDN → RenderedPage Cache → RenderedPage Storage → PostgreSQL ContentSnapshot`）。`rendered_page` 定义于唯一初始化 Schema，实现位于 `builder_render.go`。

## RenderedPageBuilder（type `rendered_page`）

`Rebuild` 流程：在事务内通过 `RevisionAST` 读取当前 Revision 的权威 AST → 调用 `render.RenderHTML` 生成安全 HTML 片段 → 使用 `INSERT ... ON CONFLICT (page_id) DO UPDATE` 覆盖写入（每页一行，记录 `renderer_version = render.RendererVersion` 与 `content_hash = ast.ContentHash(doc)`，与 `content_snapshot` 的哈希同源）。

- **阅读路径优先级**：`cmd/api/reading.go` 优先查询投影（`page.Service.RenderedHTML`），命中即直接返回 HTML，跳过 AST 解析与渲染。
- **受控降级兜底**：以下任一条件不满足即视为未命中，自动降级为从 `ContentSnapshot` 实时渲染（沿用 M1-T06 行为，响应格式完全不变）：
  1. 投影行不存在（Worker 尚未追平或投影被清理）；
  2. 投影的 `revision_id` 不等于页面当前 Revision（版本防护，绝不返回陈旧 HTML）；
  3. 投影的 `renderer_version` 不等于当前 `render.RendererVersion`。
- **`renderer_version` 升级行为**：渲染器升版后，所有旧投影行因条件 3 自动失效，阅读接口无缝降级为实时渲染，不存在脏读窗口；投影随后借由新发布事件逐页刷新，或通过 `-rebuild-all` 全量重建。
- **覆盖与版本防护**：直接调用 `Rebuild` 会以传入 Revision 覆盖写；事件分发路径上的「旧 Revision 不得覆盖新渲染」由 M3-T02 的 `WithVersionGuard` 双重断言保障，`RebuildPage` 则在行锁内读取当前 Revision。
- **幂等性**：对同一 `(pageID, revisionID)` 重复执行 `Rebuild` 产出完全一致的记录（仅刷新 `created_at`），可安全承受至少一次投递。

---

# projection — 外链使用投影（M3-T06）

设计依据：设计 §8（普通外链与引用来源复用 `ExternalResource`）、§15（投影可重建）与 §18.9（页面关系投影）。`external_link_usage` 定义于唯一初始化 Schema，实现位于 `builder_links_ext.go`，Builder 类型为 `external_links`。

## 构建语义

Builder 遍历当前 Revision AST 中的全部 `external_link` 节点：

1. 调用 Evidence 领域唯一的 `NormalizeURL` 进行规范化；
2. 通过 `evidence.ExternalResourceService.UpsertInTx` 按 `normalized_url` 幂等写入 `external_resource`（`original_url` 保留首次出现原文）；
3. 在同一事务内执行 `DELETE WHERE page_id` 后重新插入 usage 行：`block_id` 记所属 Block ID，`node_id` 记块内行内下标的十进制字符串，`link_role='inline'`。

遇到非法或非 `http`/`https` 的单个 URL 时记 warn 日志并跳过，不阻断同页其他合法链接的投影；若遇到数据库或领域错误，则回滚整页 Builder 事务。重复事件、按页重建与全量重建复用同一幂等实现，并同样受 M3-T02 Revision 版本防护约束。

## 资源生命周期与 INV-12

`external_link_usage` 属于可丢弃的派生投影，而 `external_resource` 是 Source 与普通外链共用的权威资源：当页面移除某个外链时，仅删除对应的 usage 记录，保留 `external_resource` 行，不做投影反向清理。

健康检查经由 `evidence.UpdateExternalResourceStatus` 仅更新资源自身的 `status`、HTTP 状态码、内容哈希、canonical/redirect 信息与检查时间，不写入 Page、Revision 或 Outbox，确保外部链接可用性波动不会伪造正文版本。

---

# projection — 运维与一致性工具（M3-T07）

实现位于 `ops.go` 与 `cmd/worker`。所有运维数据均直接查询 `outbox_event`、`projection_state` 与 Page Current，不另建第二套状态存储。

## 指标

常驻 Worker 启动后立即采集一次指标，随后每 30 秒输出一条结构化指标日志；也可按需单次采集：

```bash
go run ./cmd/worker -metrics
```

输出指标字段包括：`outbox_backlog` / `pending` / `claimed` / `retrying` / `dead`、`outbox_oldest_backlog_seconds`、`projection_error_states`、`projection_stale_states`。其中积压数定义为 `pending + claimed`，延迟取最老积压事件的等待时长，`stale` 表示投影记录的 `source_revision_id` 已落后于 Page Current（或页面已删除/不存在）。

## 一致性抽检

```bash
go run ./cmd/worker -check-consistency -sample-size 100
```

按稳定排序抽取最多 N 个活跃已发布页面，逐页核对全部已注册 Builder 的 `projection_state`：若出现记录缺失、`status=error` 或 `source_revision_id` 落后于 Current，均记为异常并在结束时返回退出码 `1`。运维人员可依据报告中的 `page_id` 与 `projection_type` 执行 `-rebuild-page` 定点修复。该抽检专门用于捕获运行期控制面漂移。

---

# projection — 知识与证据使用投影（M4-T07）

唯一初始化 Schema 创建了 `entity_mention_projection`、`claim_usage` 与 `citation_usage` 三张投影表；`builder_knowledge.go` 将对应三类 AST 行内引用注册为独立 Builder：`entity_mentions`、`claim_usage` 与 `citation_usage`。每个 Builder 均按 `page_id` 全删重插，并由 M3 版本防护确保仅反映 Current Revision。

当前登录 Wiki 内的反向查询 API：

- `GET /api/v1/entities/{id}/mentions`
- `GET /api/v1/claims/{id}/usages`
- `GET /api/v1/citations/{id}/usages`
- `GET /api/v1/sources/{id}/usages`：按 Current Page 聚合使用位置，并汇总总页面数、Block 数、Citation 数与引用位置总数；
- `GET /api/v1/sources/{id}/usages/{page_id}`：按需展开指定页面的 Block / Node / Citation 审计明细。

前三个接口均按 `(page_id, block_id, node_id)` 游标分页，返回页面 ID、标题、`revision_id`、`block_id`、`node_id`；Entity 额外返回 `mention_text`，Citation 保留可空 `claim_id`。查询 SQL 只读投影表并要求投影版本等于页面 Current Revision，绝不解析或扫描 AST JSON；投影尚未就绪时返回空列表，而非同步回源计算。

---

# projection — Component 信息框依赖（M9-T03）

`component_dependency` 定义于唯一初始化 Schema。`ComponentDependencyBuilder` 从 Current Revision 的 `ComponentBlock` 提取并记录冻结组件版本与 Entity 依赖；`ClaimUsageBuilder` 同步将信息框当前实际渲染出的已发布 Claim 写入 `claim_usage`。

Knowledge Service 在 Claim 创建、替代、业务状态/验证状态变更或来源变动时，于同一事务内发出 `claim.changed` 事件。Consumer 按 subject Entity 合并同批次事件，避免同一实体的批量变更引发重复的图谱与信息框重建。Worker 仅查询当前 Revision 的 `claim_usage` 与 `component_dependency`，按页加锁后重建依赖、ClaimUsage 与 RenderedPage——全程不扫描 AST JSON，不产生新 Revision，且重复事件完全幂等。

# projection — 搜索投影（M7-T01）

`search_document` 定义于唯一初始化 Schema。`SearchBuilder` 从 Current Revision AST 提取正文，并汇总页面标题、历史别名、语言、命名空间以及主 Entity 的标签、描述与别名。投影行记录 `source_revision_id`，发布事件走通用 `WithVersionGuard`，页面创建与改名事件则同步刷新元数据。

`internal/search.SearchAdapter` 是 API 与具体搜索引擎之间的窄抽象接口。P0 的 `PostgresAdapter` 基于加权 `tsvector`、`websearch_to_tsquery` 与 GIN 索引实现，支持按 `title` / `alias` / `body` / `entity` 字段检索及按 `namespace` / `language` / `entity_type` 元数据过滤；针对中文正文与短词，在 FTS 之外提供转义字面匹配兜底。高亮结果仅输出带 `[[...]]` 标记的纯文本，由 Web 端拆分为 React 文本节点安全渲染，不信任也不注入原始 HTML。

执行全量重建前，`SearchBuilder` 会先清空搜索文档，再由 `RebuildAll` 扫描全部活跃页面的 Current Revision 逐一重建，防止软删除页面或历史脏文档残留。查询侧仅读搜索投影，不实时扫描 AST；投影积压、错误与陈旧状态沿用统一的 Outbox 与 `projection_state` 运维体系。

## 当前搜索后端（ADR-0006）

`search_document` 表继续保留为可重建 staging 与开发环境回退方案。生产环境强制使用 `SEARCH_BACKEND=meilisearch`：Builder 先提交 PostgreSQL 投影，再在 Page 行锁及 Current Revision 复核保护下写入远端文档并等待 Meilisearch task 到达终态。旧 Revision 的失败重试不会覆盖新索引，同步失败交由 Outbox 按至少一次语义自动重试。

显式的按页重建与全量重建会同步恢复 PostgreSQL staging 与当前配置的 Search Adapter。由于 PostgreSQL FTS 在 100k 页面基准下未达内部 Beta 吞吐门槛，生产环境严禁静默降级；目标硬件上的 Meilisearch 容量表现与中文语义召回仍按 `Docs/OutstandingIssues.md` 跟踪验收。
