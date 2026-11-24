# ADR-0006：搜索 Adapter 策略

状态：已接受（M7-T11 已落实内部 Beta Meilisearch）
日期：2026-07-21

## 背景

实施方案要求搜索功能通过 Adapter 隔离，并在 P0 后段接入独立搜索引擎，业务代码严禁直接耦合特定搜索产品。

## 决策

- **窄接口抽象**：在 `internal/projection/search`（后迁至 `internal/search`）定义 `SearchAdapter` 接口：`Index(doc SearchDocument)`、`Delete(pageID)`、`Search(query) ([]Hit, total)`、`Rebuild()`。
- **P0 实现：PostgreSQL FTS Adapter**：基于 `tsvector`/`tsquery` 与 `websearch_to_tsquery` 实现，由 Outbox 驱动的投影维护并支持全量重建，满足 M7-T01 的标题、别名、正文、Entity 检索与字段过滤需求。
- **独立引擎选型**：P0 后段结合容量基线决定，以运维轻量的 Meilisearch 为首选，Typesense 与 Elasticsearch 作为备选；本地环境不预置搜索引擎，接入时再按需配置。
- **契约化文档**：`SearchDocument` 属于 `contracts/schemas` 下的跨模块契约对象，字段与版本固定，底层 Adapter 可平滑替换。
- **内部 Beta 实现：Meilisearch**：API 通过 `SEARCH_BACKEND=meilisearch` 启用查询，生产环境强制锁定该值。实现仅直接调用官方 HTTP API，不引入额外 SDK。
- **防乱序与防覆盖写入**：`search_document` 表保留为可重建的 staging 与开发回退层。Builder 先在 PostgreSQL 提交投影及 `projection_state`，再在 Page 行锁内二次确认 Current Revision，向 Meilisearch 提交文档并等待异步 task 进入终态；失败交由 Outbox 按至少一次语义重试。该顺序避免远端非事务写入早于数据库提交，同时杜绝旧 Revision 或失败重试覆盖新索引。
- **索引配置**：Meilisearch 主键为 `page_id`，重复写入天然幂等；固定声明 searchable、displayed、filterable 字段，查询继续沿用 Adapter 既有的字段过滤、纯文本高亮与 `offset`/`limit` 契约。

## 备选方案

- **初期直接引入 Elasticsearch**：违背「P0 优先验证核心架构」与非目标原则，运维负担过重。
- **长期仅依赖 PostgreSQL**：P2 语义搜索必然需要独立检索引擎，因此提前确立 Adapter 边界。

## 影响

- API 查询处理器只依赖 `SearchAdapter` 接口。
- M7-T05 / ADR-0012 的 100k 页面压测表明 PostgreSQL FTS 不足以为内部 Beta 托底：延迟虽勉强达标，但吞吐仅 `1.146 req/s`，真实慢查询触发对 100,000 行的顺序扫描。M7-T11 已在保留 `SearchAdapter` 契约的前提下接入 Meilisearch，并提供同口径复测命令 `make perf-meili-full`。
- 非生产环境可回滚至 `SEARCH_BACKEND=postgres`；生产环境严禁静默回退，避免容量不达标的实现被误用。Meilisearch 索引支持随时整库清空并从 PostgreSQL staging 全量重建。
