# knowledge — Entity（M4-T02）与 Claim（M4-T03）领域服务

本包是 Entity 身份、标签、别名、页面绑定，以及 Property / Claim / ClaimSource 生命周期的**唯一权威写入入口**。代码风格与边界同 `internal/page` 保持一致：手写 SQL（ADR-0002）、Querier 模式、哨兵错误加 `%w` 包装、跨表写入统一走 `db.TxManager` 单事务。M4-T08 的 HTTP 层仅调用本 Service 的只读方法（`GET /api/v1/entities/{id}` 与 `GET /api/v1/claims/{id}`），不绕过领域边界；前端详情页另行读取 M4-T07 的使用投影，保持权威详情与可重建关系查询解耦。

## 模型

| 类型 | 表 | 说明 |
|---|---|---|
| `Entity` | `entity` | 稳定身份。`canonical_key` 在单个 Wiki 内唯一（按 `page.NormalizeTitle` 执行 NFC + 折叠空白 + 小写规范化）；`status` 取值 `active` / `merged` / `deleted` |
| `EntityLabel` | `entity_label` | 多语言标签（主键 `entity + language + label`）。落库形态做 NFC + trim + 折叠空白（保留大小写）；同一 `entity + language` 至多有一个 `is_primary`，由数据库部分唯一索引 `entity_label_primary_key` 兜底 |
| `EntityAlias` | `entity_alias` | 别名。`alias` 保留原貌，`normalized_alias` 按标题相同规则规范化；同实体下的规范化重复项由服务层在实体行锁内前置拒绝 |
| `EntityType` | `entity_type` | 初始化 Schema 中的固定 UUID 种子（`person` / `organization` / … / `software`），按 `type_key` 解析 |
| `PageEntityBinding` | `page_entity_binding` | 页面与实体的绑定关系，`role` 取值 `primary` / `mentioned`（主键 `page + entity + role`） |

**核心不变量**：实体始终至少保有 1 个主标签（`CreateEntity` 前置校验，`RemoveLabel` 拒绝删除仅剩的主标签）。

## 搜索语义（`SearchEntities`）

Entity 选择器保留对权威数据的直连查询（不引入 `pg_trgm`），以确保稳定身份的精确匹配；页面全文检索则由可重建的 `search_document` 投影及 PostgreSQL / Meilisearch 后端承担：

1. 将查询串按标题相同规则规范化；
2. **exact 阶段**：依次匹配 `canonical_key` 相等 → 规范化标签相等（`lower(label)`，因落库已做 NFC 与折叠空白，可直接比较）→ `normalized_alias` 相等；
3. **fuzzy 阶段**：对上述三项执行转义后的 `ILIKE` 前缀/包含匹配（已转义 `%` / `_` / `\`）。

每个实体仅返回一次，结果附带 `MatchedOn`（`canonical` / `label` / `alias`）与 `Exact` 标记；排序严格遵循阶段优先级（exact 优先，同阶段内按 `canonical → label → alias`）。支持可选的 `TypeKey` 过滤，`Limit` 默认 20、上限 100；默认仅返回 `active` 实体，指定 `IncludeMerged` 时包含 `merged`（`deleted` 始终排除）。

## 合并边界

- **同名不自动合并**（MT-M4-NO-AUTOMERGE）：创建实体仅按 `canonical_key` 判重；已有相同标签或别名的实体不影响新建，搜索会返回全部候选。
- **`merged` 实体**：所有写操作（标签、别名、绑定）均拒绝并返回 `ErrEntityMerged`，搜索默认过滤。实体合并功能本身（状态流转、引用修复、`EntityMerge` 映射）归属 M9-T06。

## Actor、审计与页面绑定

`CreateEntity` 以及标签、别名和页面绑定写入均复用 `page` 包的 Actor 校验：`human` / `bot` / `system` 允许写入，`ai` 拒绝（`page.ErrActorNotAllowed`），不存在或已停用的 Actor 返回 `page.ErrInvalidActor`。所有元数据变更均在同一事务内写入不可变 `AuditEvent` 与 `Outbox`。

`BindPage` / `UnbindPage` 同步维护 `page.primary_entity_id` 与 `page_entity_binding(role=primary)`，由延迟约束触发器在提交点验证两者一致；服务层同时禁止跨 Wiki 的 Page/Entity 绑定。

治理操作 `set_page_entity_binding` 通过 `BindPageInTx` 进入同一权威边界，确保主绑定、Page 指针、Audit、Outbox 与 ChangeBatch 原子提交。审计账本会完整记录被替换的旧绑定；整批回滚前会确认当前绑定仍等于预期值，再恢复旧 Entity 与语言，避免覆盖批次之后的人工改动。绑定变动会触发搜索与 Related pages 等下游投影失效重建；信息框绑定属于权威页面 AST，导入流水线会在同一 Proposal 中同步插入或替换，手工编辑则由编辑器显式操作。

已知实现差异：

- PostgreSQL `lower()` 与 Go `strings.ToLower` 在极少数 Unicode 大小写映射上存在细微差异，`exact` 标签匹配以 PostgreSQL 为准。

---

# Claim 领域服务（M4-T03）

`claim.go`、`claim_types.go`、`claim_repository.go` 负责 Property、Claim 与 ClaimSource 的权威写入，与 Entity 服务共用 `Service` 装配、事务管理与行锁约定。

## 模型

| 类型 | 表 | 说明 |
|---|---|---|
| `Property` | `property` | 谓词定义（共 14 个固定 UUID 种子，涵盖作品/RFC 的发布组织、文档编号/类别/状态、更新与废止关系）。`value_type` 取值 `string` / `number` / `date` / `entity` / `coordinate` / `composite`；`subject_type_id` / `target_type_id` 列约束与 `schema_json.subject_type` / `target_type`（`type_key` 形态）由服务层双重校验 |
| `Claim` | `claim` | 结构化事实。业务状态与验证状态正交（设计 §6.5）；`superseded_by` 指向替代链中的下一个 Claim；有效时间为双开区间（数据库 `claim_valid_time_check` 兜底，服务层前置返回 `ErrInvalidValidTime`）；当前内置 Entity 谓词均非自反，`subject = target` 由服务层与 `claim_no_self_reference_check` 双重拒绝 |
| `ClaimSource` | `claim_source` | Claim 与 Citation 的关联表（主键 `claim + citation`），校验 `citation_id`、`support_type` 及 Citation 存在性，数据库外键提供并发兜底 |

## 值类型形态（value_json）

| `value_type` | `value_json` 形态 | 服务层校验 |
|---|---|---|
| `string` | JSON string | 非空字符串 |
| `number` | JSON number | 拒绝 `NaN` / `Inf` |
| `date` | JSON string（RFC3339 date，`YYYY-MM-DD`） | `time.Parse("2006-01-02")` |
| `entity` | `{"entity_id": "<uuid>"}`，冗余 `target_entity_id` 列 | 目标实体存在且 `active`；类型匹配 `target_type_id` / `schema_json.target_type` |
| `coordinate` | `{"lat": <number>, "lon": <number>}` | `lat ∈ [-90, 90]`，`lon ∈ [-180, 180]`，拒绝 `NaN` / `Inf` |
| `composite` | 自由 JSON object | 必须为 object；`schema_json.value` 非空时按完整 JSON Schema 2020-12 校验 |

入参通过 `Value` 封装（提供 `StringValue` / `NumberValue` / `DateValue` / `EntityValue` / `CoordinateValue` / `CompositeValue` 构造器），按 Property 的 `value_type` 提取对应字段。`schema_json.value` 与 `schema_json.qualifiers` 均交由 JSON Schema 2020-12 引擎编译校验并开启格式断言。

## 业务状态机（claim.status）

```text
           PublishClaim            RejectClaim
proposed ────────────► published  ◄──────────  （仅 proposed 有出边）
   │                      │
   │                      ├─ DeprecateClaim ──► deprecated（终态）
   │                      └─ SupersedeClaim ──► superseded（终态，仅经 Supersede 链产生）
   └── RejectClaim ──► rejected（终态）
```

- **初始状态**：`origin_type=human` 初始即为 `published`；`ai` / `import` 初始为 `proposed`。HTTP 写入统一经由 Proposal 审核与 Apply 事务；AI/import 产生的 Claim 由治理 Apply 在批准后正式发布。
- **终态不可逆**：`rejected`、`deprecated`、`superseded` 均为终态；公开的状态流转方法从不直接以 `superseded` 为目标。
- **单值不变量**：当 `is_multivalued=false` 时，同一 `subject + property` 至多允许一条 `published` 记录——`CreateClaim` 在创建侧前置拒绝（提示改用 Supersede），`PublishClaim` 在发布侧防御性兜底；所有计数均在 subject 实体行锁内完成，确保并发安全。
- **非自反不变量**：Entity 类型的值不得指向同一个 subject。Create、Supersede 与 Entity Merge 均在领域事务内校验，数据库 CHECK 约束作为最终兜底，触发时返回 `ErrSelfReferentialClaim` 或 `ErrInvalidEntityMerge`。

## 验证状态（claim.verification_status，与业务状态正交）

取值范围：`unverified`（初始）、`ai_checked`、`human_verified`、`disputed`。权限矩阵（`checkVerificationPermission`，防御性校验）：

| Actor 类型 | 可置状态 |
|---|---|
| `human` | 全部四种 |
| `ai` | 仅 `ai_checked` |
| `bot` / `system` / 其他 | 无权（`ErrVerificationForbidden`） |

## Supersede 语义

`SupersedeClaim` 在单个事务内执行：按与 `CreateClaim` 相同的校验规则插入新 Claim（校验值、类型、有效时间，单值检查跳过被替代的旧行），再将旧 Claim 置为 `superseded` 并将 `superseded_by` 指向新 Claim；旧 Claim 完整留存备查。

- 旧 Claim 必须处于 `published` 状态（仅允许 `published → superseded`）；对已 `superseded`、`deprecated` 或 `rejected` 的记录再次执行会返回 `ErrInvalidClaimTransition`。
- `SubjectEntityID` 与 `PropertyKey` 作为乐观断言：与旧 Claim 实际字段不符时返回 `ErrClaimSubjectMismatch`，防止基于陈旧认知误替换。
- 若未传 `OriginType` 则继承旧 Claim；新 Claim 的初始状态仍按 `origin_type` 规则映射。
- **并发控制**：对旧 Claim 行加 `FOR UPDATE` 锁串行化，两个并发 Supersede 请求中恰有一个成功，另一个收到状态冲突错误。
- **写入顺序**：先插入新 Claim，再更新旧 Claim（满足 `superseded_by` 外键约束）；任一步骤失败整体回滚。

## Actor 准入与审核边界

- `CreateClaim` 与 `SupersedeClaim` 复用 `page.CheckWriteActor`（允许 `human`/`bot`/`system`，拒绝 `ai` Actor）；AI/import 来源由 `bot`/`system` 流水线 Actor 录入并生成 Proposal。
- HTTP 层不直接暴露业务状态流转接口；发布、拒绝、废弃与 Supersede 统一经由 Governance Review/Apply 及 ChangeBatch 审计边界调用。
- `UpdateVerificationStatus` 在同一事务中校验 Actor 权限矩阵、写入 `AuditEvent`，并发送 `claim.changed` 事件触发渲染、检索与事实一致性投影失效。
