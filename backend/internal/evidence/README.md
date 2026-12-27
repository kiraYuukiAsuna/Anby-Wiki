# evidence 模块（M4-T04/T05）

Evidence 领域服务负责媒体资产（Asset）上传、外部资源（ExternalResource）查重、来源（Source / SourceVersion / SourceChunk）登记以及证据引用（Citation）管理。数据表结构见 `backend/migrations/000001_initial_schema.up.sql`（设计依据 §7.1-7.5、§18.5）。

## 范围

- **Asset 域（M4-T04）**：`Service.StoreAsset` 是 `asset` 与 `asset_revision` 的唯一权威写入入口。
- **Source / Citation 域（M4-T05）**：`Service.UpsertExternalResource`、`CreateSource`、`AddSourceVersion`、`CreateCitation` 是 `external_resource`、`source`、`source_version`、`source_chunk` 与 `citation` 的唯一权威写入入口（见 `source_service.go`）。

## 存储布局（ADR-0004）

对象键采用内容寻址格式：`{env}/asset/{content_hash前2位}/{content_hash}`，由 `platform/storage.ContentKey` 构造，其中 `content_hash` 为文件内容的小写 hex SHA-256。`StoreAsset` 通过 `io.TeeReader` 在流式读取的同时计算摘要（内容只读一遍），随后以该键 `Put` 至生产 S3 兼容 `storage.Store`。

## 去重语义

`StoreAsset` 按 `(wiki_id, name)` 定位 active 资产（数据库部分唯一索引 `asset_wiki_name_key ... WHERE status='active'` 保障并发安全）：

- **同资产同 `content_hash` 重复上传**：触发**去重命中**，直接复用既有 `asset_revision` 行，不再重复 `Put`（`StoreAssetResult.Reused=true`）；
- **同资产上传新内容**：新增 `asset_revision`，并将 `asset.current_revision_id` 指向新版本；
- **重传历史版本内容**：去重命中既有 revision，同时将 `current_revision_id` 指回该版本（使本次上传的内容成为当前版本）。

写入顺序固定为「先 `Put` 对象，再开数据库事务」：内容寻址的 `Put` 天然幂等，即使事务失败也只会留下无害的孤立对象；若反向操作，则可能出现「数据库指向缺失对象」的严重不一致。事务内会对 `asset` 行加 `FOR UPDATE` 锁并复查去重，确保同名并发上传严格串行。

## 不可变边界

- `asset_revision`、`source_version`、`source_chunk`、`citation` 均由初始化 Schema 中的 `reject_immutable_mutation()` 触发器禁止 `UPDATE` 与 `DELETE`（注：`TRUNCATE` 不触发行级触发器）。
- `asset` 表允许 `UPDATE`（用于 `status`、`name`、`current_revision_id` 流转）；软删除通过设置 `status='deleted'` 完成，删除后原名称可供新资产复用（与 Page 标题复用模式一致）。
- 页面中的 `image` / `video` / `audio` / `file` / `pdf` Block 均直接绑定不可变的 `asset_revision.id`，而非 `asset.current_revision_id`，因此上传同名新文件不会篡改历史 Revision。Audio/PDF 插入 UI 会读取版本 MIME 执行类型校验；PDF 内容响应仅放宽为同源 `frame`，其他资产保持禁止嵌入。

## Source / Citation（M4-T05）

### URL 规范化（`normalize.go`，纯函数）

`NormalizeURL` 是 `external_resource` 查重键的唯一生成规则：

- 仅接受 `http`/`https` 绝对 URL，其余一律返回 `ErrInvalidURL`；
- 将 `scheme` 与 `host` 转为小写，移除默认端口（`http:80`、`https:443`），保留非默认端口；
- 移除 fragment（`#...`）；
- 对路径执行 `path.Clean` 消除 `.`/`..` 段，移除非根路径的尾部斜杠，空路径规范为 `/`；
- 剔除常见追踪参数（`utm_*`、`gclid`、`fbclid`，参数名大小写不敏感），剩余查询参数按 key 排序、同 key 的多个值按字典序排序，确保输出完全确定。

`UpsertExternalResource` 按 `normalized_url` 查重：若已存在则返回既有记录（`original_url` 保留首次输入的原文）；若不存在则创建新记录（从规范化结果提取 `domain`/`path`，初始 `status='unknown'`，健康检查流转归属 M3-T06）。并发命中唯一索引时会回查既有行实现幂等返回。

自 M3-T06 起，投影事务通过系统级 `ExternalResourceService.UpsertInTx` 复用完全一致的规范化与 upsert 逻辑，Projection 不再直接拼接 SQL 修改 `external_resource`。`UpdateExternalResourceStatus` 是健康检查专用的系统写入口，只更新资源状态与检查时间，不触碰 Page、Revision 或 Outbox（INV-12）。

### 定位粒度（设计 §7.4/§7.5）

定位链逐层细化：`source_version`（必填）→ `source_chunk`（可选，`ordinal` 从 0 连续编号，`chunk_type` 取值为 `text` / `table` / `chart` / `figure` / `page`，`text_hash` 为服务端计算的 `text_content` 小写 hex SHA-256，不信任调用方输入，`content_json` 保存类型化结构）→ `locator_json`（可选）。`Locator` 的全部字段均为可选：`page` / `page_end`（页码范围）、`section_path`（非空层级路径数组）、`char_start` / `char_end`（从 0 起算，且 `char_end >= char_start`）。`citation.locator` 与 `chunk.locator` 可叠加表达更细粒度的定位（例如 Chunk 定位到页，Citation 进一步定位到页内字符区间）。

`SourceVersion` 同时固化 `parse_track`、解析 Adapter 名称与版本、解析器指纹以及 `parse_metadata_json`。完整解析 manifest 作为不可变 AssetRevision 由 `extracted_asset_id` 引用，原始文件继续由 `raw_asset_id` 引用。

### Quotation 规则（INV-07 定位侧）

- 当 `quotation` 非空时，由服务端统一计算 `quotation_hash = SHA-256(quotation)`；
- 若同时提供 Chunk，则 `quotation` 必须是该 Chunk 原文的子串，否则**严格拒绝**并返回 `ErrQuotationMismatch`——Citation 属于权威证据数据，无法在定位文本中复核的引文绝不允许落库；
- 未提供 Chunk 时，无子串校验目标，仅记录哈希值。

### 幂等语义

- **`AddSourceVersion`**：以 `unique(source_id, version_hash, parser_fingerprint)` 作为防止重复解析写入的数据库约束。相同内容与解析器身份重复提交（包括并发撞唯一索引）时直接返回既有版本及其 Chunks，标记 `AddSourceVersionResult.Reused=true`，不重复插入。
- **`CreateCitation`**：以 `(source_version_id, source_chunk_id, locator_json, quotation_hash)` 作为不可变证据身份。无论是任务重试、多窗口收敛，还是跨页面复用同一证据，均返回相同的稳定 Citation ID；`NULLS NOT DISTINCT` 唯一索引确保 Chunk、Locator 或 Quotation 为空时具备同等幂等语义。
- `source_version`、`source_chunk`、`citation` 均由初始化 Schema 触发器强制不可变；所谓「修改」只能通过登记新版本实现。

### Actor 与存在性校验

- `StoreAsset` 调用 `page.CheckWriteActor`，`CreateSource` 与 `CreateCitation` 调用 `page.CheckWriteActorInWiki` 校验所属 Wiki 成员写权限（均允许 `human`/`bot`/`system`，拒绝 `ai` Actor）；`source_version` 表无 `actor` 列，`AddSourceVersion` 属于导入流水线动作，不做 Actor 准入检查。
- `CreateSource` 的关联优先级：传入 URL 时自动调用 `UpsertExternalResource`（最高优先级）；否则校验显式传入的 `ExternalResourceID`（必须已存在）或 `AssetID`（必须为 active）；三者皆空时仅登记来源元数据。
- `CreateCitation` 要求 `source_version` 必须存在；若指定 Chunk，则该 Chunk 必须归属同一 `source_version`（跨版本返回 `ErrChunkVersionMismatch`）。

### 与 knowledge 的边界（INV-07 完整化）

`knowledge` 包定义了只读接口 `CitationChecker`（`CitationExists`），由 `evidence.Repository.CitationExists` 实现，并在装配层通过 `knowledge.Service.WithCitationChecker` 注入（两包之间互不 import）。`AddClaimSource` 借助该接口校验 Citation 是否存在，不存在时返回 `knowledge.ErrCitationNotFound`（未注入时跳过应用层检查，由数据库外键 `claim_source_citation_fk` 兜底）。

### 只读详情与端到端证据链（M4-T08/T09）

`Service.GetCitationDetail` 按稳定 ID 沿不可变链路 `Citation → SourceVersion → Source` 读取详情，并在存在时补全 `SourceChunk` 与 `ExternalResource`。HTTP 接口 `GET /api/v1/citations/{id}` 在当前登录 Wiki 范围内只读暴露该证据链；前端 `/citations/{id}` 展示引文、Locator、Chunk 原文、版本哈希及规范化后的外部 URL。

阅读页面中的 `ClaimReference` 时，可依次经由使用投影、`ClaimSource`、`Citation` 一路回溯至 `SourceChunk`；对 Claim 执行 Supersede 时，绝不改写旧事实、旧证据绑定或已发布 AST 中的引用。
