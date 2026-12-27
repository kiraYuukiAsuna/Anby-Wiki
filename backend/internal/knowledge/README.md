# knowledge — Entity（M4-T02）与 Claim（M4-T03）领域服务

## Entity 领域服务（M4-T02）

Entity 身份与标签/别名/页面绑定、Property/Claim/ClaimSource 生命周期的**唯一权威写入入口**。
风格与边界同 `internal/page`：
手写 SQL（ADR-0002）、Querier 模式、哨兵错误 + `%w` 包装、跨表写入走 `db.TxManager` 单事务。
M4-T08 的 HTTP 层仅调用本 Service 的只读方法，不绕过领域边界：
`GET /api/v1/entities/{id}` 与 `GET /api/v1/claims/{id}`；前端详情页同时读取
M4-T07 使用投影，保持权威详情与可重建关系查询分离。

### 模型

| 类型 | 表 | 说明 |
|---|---|---|
| `Entity` | `entity` | 稳定身份。`canonical_key` 每 wiki 唯一（规范化：NFC + 折叠空白 + 小写，复用 `page.NormalizeTitle`）；`status`: active/merged/deleted |
| `EntityLabel` | `entity_label` | 多语言标签（PK = entity+language+label）。落库形态 NFC + trim + 折叠空白（保留大小写）；同 entity+language 至多一个 `is_primary`，DB 部分唯一索引 `entity_label_primary_key` 兜底 |
| `EntityAlias` | `entity_alias` | 别名。`alias` 保留书写，`normalized_alias` 按标题同规则规范化；同实体规范化重复拒绝（服务层在实体行锁内前置检查） |
| `EntityType` | `entity_type` | 初始化 Schema 固定 UUID 种子（person/organization/…/software），按 `type_key` 解析 |
| `PageEntityBinding` | `page_entity_binding` | 页面-实体绑定，role ∈ primary/mentioned（PK = page+entity+role） |

不变量：实体始终保有 ≥1 个主标签（CreateEntity 校验；RemoveLabel 拒绝删除仅剩的主标签）。

### 搜索语义（`SearchEntities`）

Entity 选择器保留权威数据直连查询（不引入 pg_trgm），用于精确选择稳定身份；
页面全文检索由可重建 `search_document` 投影及 PostgreSQL/Meilisearch 后端承担：

1. 查询串先按标题同规则规范化；
2. **exact 阶段**：`canonical_key` 相等 → 标签规范化相等（`lower(label)`，标签落库已 NFC + 折叠空白，严格可比）→ `normalized_alias` 相等；
3. **fuzzy 阶段**：上述三者的 ILIKE 前缀/包含（`%`/`_`/`\` 已转义）。

每个实体只返回一次，结果带 `MatchedOn`（canonical/label/alias）与 `Exact` 标记；
排序 = 阶段顺序：exact 优先，同阶段内 canonical → label → alias。
`TypeKey` 可选过滤；`Limit` 缺省 20、上限 100；默认仅 active 实体，
`IncludeMerged` 时含 merged（deleted 永远排除）。

### 合并、一致性与联邦边界

- **同名不自动合并**（MT-M4-NO-AUTOMERGE）：创建只按 `canonical_key` 判重；
  标签/别名相同的已有实体不影响创建，搜索返回全部候选。
- **Entity 合并与回滚（`entity_merge.go`）**：显式合并经 `MergeEntity` / `MergeEntityInTx`（支持经 `Proposal` 原子应用与 `RollbackEntityMerge` 整批补偿回滚）记录不可变的 `EntityMerge`、`EntityMergeLabelMap` 与 `EntityMergeClaimMap` 账本，将旧实体置为 `merged` 并维护 `merged_into_entity_id`；Worker 同步修补失效引用，合并后的实体拒绝标签/别名/绑定写操作（`ErrEntityMerged`），搜索默认排除。
- **事实一致性与跨 Wiki 联邦（`consistency.go` / `federation.go`）**：支持基于 Subject 的事实一致性扫描（单值冲突、多首选值、已核验无证据、合并目标等）及跨 Wiki 联邦身份映射与信任等级管理。

### Actor、审计与页面绑定

`CreateEntity`、标签、别名与页面绑定写入都复用 page 包的 Actor 校验：
human/bot/system 可写，ai 拒绝（`page.ErrActorNotAllowed`），不存在/停用报
`page.ErrInvalidActor`。元数据变更在同一事务写不可变 AuditEvent 与 Outbox。

`BindPage`/`UnbindPage` 同时维护 `page.primary_entity_id` 与
`page_entity_binding(role=primary)`；延迟约束触发器在提交点验证两者一致，
且服务层拒绝跨 Wiki Page/Entity 绑定。

治理 `set_page_entity_binding` 通过 `BindPageInTx` 进入同一权威边界，使主绑定、
Page 指针、Audit、Outbox 与 ChangeBatch 原子提交。审计账本保存被替换的完整绑定，
整批回滚会在确认当前绑定仍等于预期值后恢复旧 Entity/语言；不会覆盖批次之后的
人工修改。绑定变化会使搜索与 Related pages 等依赖投影失效重建；信息框绑定属于
权威页面 AST，导入会在同一 Proposal 中同步插入或替换，手工流程则由编辑器显式操作。

已知实现差异：

- PG `lower()` 与 Go `strings.ToLower` 在极少数 Unicode 大小写规则上有差异，exact 标签匹配以 PG 为准。

---

## Claim 领域服务（M4-T03）

`claim.go` / `claim_types.go` / `claim_repository.go`：Property/Claim/ClaimSource 的权威写入。
与 Entity 服务共用 `Service` 装配与事务/行锁约定。

### 模型

| 类型 | 表 | 说明 |
|---|---|---|
| `Property` | `property` | 谓词定义（内置固定 UUID 种子 26 个，覆盖基础分类、作品/RFC 规范属性以及人物、组织、软件、事件与概念属性）。`value_type` ∈ string/number/date/entity/coordinate/composite；`subject_type_id`/`target_type_id` 列约束与 `schema_json.subject_type`/`target_type`（type_key 形态）由服务层并列校验 |
| `Claim` | `claim` | 结构化事实。业务状态与验证状态正交（设计 §6.5）；`superseded_by` 指向链上下一个 claim；有效时间双开区间（DB `claim_valid_time_check` 兜底，服务层先给 `ErrInvalidValidTime`）；当前内置 Entity 谓词均非自反，subject=target 由服务层与 `claim_no_self_reference_check` 双重拒绝 |
| `ClaimSource` | `claim_source` | claim↔citation 关联（PK = claim+citation）。校验 citation_id、support_type 与 Citation 存在性；DB 外键并发兜底 |

### 值类型形态（value_json）

| value_type | value_json 形态 | 服务层校验 |
|---|---|---|
| `string` | JSON string | 非空串 |
| `number` | JSON number | 拒绝 NaN/Inf |
| `date` | JSON string（RFC3339 date，`YYYY-MM-DD`） | `time.Parse("2006-01-02")` |
| `entity` | `{"entity_id": "<uuid>"}`，冗余 `target_entity_id` 列 | 目标实体存在且 active；类型匹配 `target_type_id`/`schema_json.target_type` |
| `coordinate` | `{"lat": <number>, "lon": <number>}` | lat∈[-90,90]，lon∈[-180,180]，拒绝 NaN/Inf |
| `composite` | 自由 JSON object | 必须是 object；`schema_json.value` 非空时按完整 JSON Schema 2020-12 校验 |

入参用 `Value` 包装（`StringValue`/`NumberValue`/`DateValue`/`EntityValue`/`CoordinateValue`/`CompositeValue` 构造），
按 property 的 value_type 取对应字段。`schema_json.value` 与
`schema_json.qualifiers` 均由 JSON Schema 2020-12 引擎编译、校验并启用格式断言。

### 业务状态机（claim.status）

```text
           PublishClaim            RejectClaim
proposed ────────────► published  ◄──────────  （仅 proposed 有出边）
   │                      │
   │                      ├─ DeprecateClaim ──► deprecated（终态）
   │                      └─ SupersedeClaim ──► superseded（终态，仅经 Supersede 链产生）
   └── RejectClaim ──► rejected（终态）
```

- 初始状态：`origin_type=human` → published；`ai`/`import` → proposed。
  HTTP 写入经 Proposal 审核与 Apply 事务；AI/import Claim 由治理 Apply 在批准后发布。
- rejected/deprecated/superseded 为终态；公开流转方法从不以 superseded 为目标。
- 单值不变量：`is_multivalued=false` 时同 subject+property 至多一个 published——
  CreateClaim 创建侧拒绝（提示先 Supersede），PublishClaim 发布侧兜底（防御性），
  计数均在 subject 实体行锁内，序列化并发。
- 非自反不变量：Entity 值不能指回同一 subject。Create/Supersede 与 Entity Merge
  都在领域事务中校验；数据库 CHECK 最终兜底，错误使用 `ErrSelfReferentialClaim` 或
  `ErrInvalidEntityMerge` 返回。

### 验证状态（claim.verification_status，与业务状态正交）

`unverified`（初始）/ `ai_checked` / `human_verified` / `disputed`。
权限矩阵（`checkVerificationPermission`，防御性）：

| Actor 类型 | 可置状态 |
|---|---|
| human | 全部四种 |
| ai | 仅 `ai_checked` |
| bot / system / 其他 | 无权（`ErrVerificationForbidden`） |

### Supersede 语义

`SupersedeClaim` 单事务内：按 CreateClaim 同款校验创建新 claim（值/类型/有效时间/单值跳过自身），
旧 claim 置 `superseded` 且 `superseded_by` 指向新 claim；旧 claim 保留可审计。

- 旧 claim 必须 published（状态机只允许 published→superseded）；
  已 superseded/deprecated/rejected 的再 supersede 报 `ErrInvalidClaimTransition`。
- `SubjectEntityID`/`PropertyKey` 是乐观断言：与旧 claim 实际值不符报
  `ErrClaimSubjectMismatch`（防止基于过期认知替换值）。
- `OriginType` 空时继承旧 claim；新 claim 初始状态仍按 origin 映射。
- 并发：旧 claim 行锁（FOR UPDATE）序列化，并发双 supersede 恰一成功
  ，另一请求得到状态冲突。
- 写入顺序：先插新 claim 再置旧 claim（`superseded_by` 外键要求被指向行已存在），
  任一步失败整体回滚。

### Actor 准入与审核边界

- `CreateClaim`/`SupersedeClaim` 复用 `page.CheckWriteActor`（human/bot/system 可写，
  ai actor 拒绝）；AI/import 来源由 bot/system 管道 Actor 录入并生成 Proposal。
- HTTP 不直接暴露业务状态流转；发布、拒绝、废弃与 Supersede 由 Governance
  Review/Apply 及 ChangeBatch 审计边界调用。
- `UpdateVerificationStatus` 在同一事务校验 Actor 类型矩阵，写 AuditEvent，
  并发出 `claim.changed` 使渲染、检索与事实一致性投影失效。
