# Typed Block AST v1

Wiki 页面正文的权威格式（设计依据：`Docs/WikiDesignOnePage.md` §4.9、§5、§5.1-5.2）。本目录是 AST 的语言无关公共契约，编辑器、Renderer、Patch Engine 与 Proposal 均以此为准。

- 权威 Schema：`ast.schema.json`（JSON Schema draft 2020-12，`$id: https://anby.wiki/schemas/ast/v1/ast.schema.json`）
- 语言绑定：`backend/internal/ast`（Go，`santhosh-tekuri/jsonschema/v6` 校验）、`apps/web/lib/ast/schema.ts`（Zod v4）

## 结构概要

- **根节点**：`{ type: "document", schema_version: 1, children: Block[] }`。
- **Block 联合类型**（按 `type` 字段判别）：`heading`（level 1-6，可折叠）、`paragraph`、`bullet_list` / `ordered_list` / `list_item`、`todo`、`toggle`、`table` / `table_row` / `table_cell`、`code`、`preformatted`、`equation`、`breadcrumb`、`column_list` / `column`、`button`、`html`、`quote`、`callout`、`component`、`image`、`video`、`audio`、`file`、`pdf`、`bookmark`、`link_preview`、`embed`、`divider`。
- **容器规则**：
  - `bullet_list` / `ordered_list` 的 `children` 只能是 `list_item`；
  - `table` → `table_row` → `table_cell` 逐层嵌套；`caption`、列头与行头均为可选语义属性；
  - `column_list` 必须包含 2-5 个 `column`；`column.width_ratio` 取值范围为 0.1-10，列内可放任意 Block；
  - `list_item` / `table_cell` / `quote` / `callout` / `todo` / `toggle` 的 `children` 可包含任意 Block；
  - `heading` / `paragraph` / `todo` / `toggle` 持有 `content: InlineNode[]`；只有 `is_toggleable=true` 的 `heading` 允许持有 `children`；
  - `code` 与 `preformatted` 持有 `content: string`；前者专指程序代码，后者通过 `kind` 区分 ASCII 图、固定宽度表、协议轨迹、公式文本与普通预格式文本；
  - `equation` 的 `expression` 保存块级 LaTeX；
  - `divider` 不含内容字段。
- **Inline 节点**：`text`（可选 `marks`：`bold` / `italic` / `underline` / `strikethrough` / `code`，以及白名单 `text_color` / `background_color`）、`inline_code`、`page_reference`、`page_anchor_reference`、`external_link`、`entity_reference`、`claim_reference`、`citation_reference`、`math`、`mention`、`date_mention`。
- **`page_reference` 的两种互斥形态（`oneOf`）**：
  - 已解析：`target_page_id`（UUID）+ `display_text`，可选 `target_heading_block_id`（章节锚点，见设计 §9）；
  - 未解析：`resolution_status: "unresolved"` + `target_namespace` + `normalized_title`，可选 `expected_entity_type`。
  - 页面改名不会修改正文中的引用（设计 §5.1）；未解析引用会在目标页面创建后由后台 Resolver 自动回填（设计 §5.2）。
- **`external_link`**：直接保存 `url` 与 `display_text`；`external_resource_id` 规范化属于 M3，不纳入 v1。
- **知识引用（M4-T06）**：仅保存稳定 ID 与展示兜底文本，不将领域对象快照内嵌进正文：
  - `entity_reference`：`entity_id` + `display_text`；
  - `claim_reference`：`claim_id` + `display_text`；
  - `citation_reference`：`citation_id` + 可选 `display_text`（供 Renderer 展示文献提示）。
- **媒体 Block**：统一绑定不可变 `asset_revision_id`，视频封面同样指向 AssetRevision。`audio` 保存标题、艺术家、专辑、时长等展示元数据；`file` 保存下载文件名；`pdf` 保存起始页与阅读器高度。
- **`bookmark` 与 `link_preview`**：保存作者解析时经服务端净化并冻结的标题、描述与站点名；阅读链路绝不实时回源第三方站点。
- **`embed`**：仅允许 `http`/`https` URL，`provider` 仅限 YouTube、Vimeo、Figma。当 `provider` 与 URL 严格匹配时，Renderer 输出受限 sandbox `iframe`，否则降级为安全链接卡片。
- **`breadcrumb`**：保存稳定 Page ID 与展示文本；当前页条目可省略 Page ID，已解析的祖先项会写入页面链接投影。
- **`button`**：支持 `insert_blocks`、`update_dataset_record`、`notification`、`webhook` 四类动作。渲染本身无副作用：插块仅提交 Proposal，数据更新走 Dataset 服务，Webhook 仅在显式确认后通过公网 HTTPS 出口发出。
- **`html`**：最多保存 200 KB 原文与固定展示高度；仅允许在空 `sandbox` 且 `default-src 'none'` 的 `srcdoc` `iframe` 中渲染，禁止执行脚本、加载外部资源或提交表单。
- **其他内联语义**：`math` 保存 LaTeX 源文本；`mention` 保存稳定 Actor ID 与展示文本；`date_mention` 保存 ISO 日期或日期区间。
- 所有对象均强制 `additionalProperties: false`，执行严格校验。

## 校验实现约束

- Go 校验器先校验 `document` 外壳，再按每个 Block 的 `type` 判别值直接调用对应的 `$defs` 子 Schema，禁止对嵌套 Block 反复尝试根 `oneOf` 的全部分支。此举可避免 `table → row → cell` 等深层嵌套结构触发指数级错误树。
- 空段落或空表格单元格必须使用合法的 `content: []`，切勿构造空字符串 Text 节点并依赖 `omitempty` 序列化，否则会产出缺失必填 `text` 字段的非法节点。

## ID 规则（ADR-0008）

- 每个 Block 必须包含 `id`（`format: uuid`），采用 **UUIDv7**，格式为标准 36 字符小写连字符形式。
- ID 由编辑器 Adapter 或 AI Patch Engine 在客户端/服务端应用层生成，不依赖数据库默认值。
- Block ID 保持稳定：块移动、改名、跨版本复用均不改变 ID；块级 Diff、评论、冲突检测与来源绑定均以此为锚点。
- Go 侧统一经由 `backend/internal/ast.NewID()` 生成（封装 `platform/id`）；前端使用 `uuid` npm 包 v9+ 的 v7 生成器。

## 版本规则

- `schema_version` 固定为常量 `1`。
- **v1 仅允许增量演进（additive）**，以下变更可在 v1 内完成（需同步更新 Go 与 Zod 绑定）：
  - 新增 Block 类型（在 `block` 的 `oneOf` 追加分支，分配新的 `type` 判别值）；
  - 新增 Inline 节点类型（在 `inlineNode` 的 `oneOf` 追加分支；M4-T06 的 `EntityReference` / `ClaimReference` / `CitationReference` 即按此方式扩展）；
  - 为既有节点添加**可选**字段；
  - 扩充 `marks` / `kind` 枚举值（消费方须兼容未知枚举或同步升级）。
- 以下变更属于**破坏性变更（breaking change）**，必须将 `schema_version` 升级至 2 并新建 `contracts/schemas/ast/v2/`：
  - 删除或重命名字段、节点类型或枚举值；
  - 将可选字段改为必填，或收窄既有字段的取值范围；
  - 修改容器嵌套规则或判别字段语义。
- 迁移与回放工具必须能够同时读取存量 v1 文档与新版文档。

## 扩展指南（以新增 Inline 节点为例）

1. 在 `ast.schema.json` 的 `$defs` 中新增节点定义（`type` const 判别 + `additionalProperties: false`），并将其加入 `inlineNode` 的 `oneOf`。
2. `backend/internal/ast`：补充对应的 Go 常量与结构体字段，并将最新 Schema 同步至 `backend/internal/ast/schema/ast.schema.json`（见下文）。
3. `apps/web/lib/ast/schema.ts`：新增等价的 Zod Schema 并加入 `inlineNodeSchema` union。
4. 运行 `make contracts-check`、`make typecheck` 与 `make build` 验证。

## Schema 同源与漂移防护

由于 `go:embed` 无法跨 Go module 边界引用 `../../contracts`，仓库采用「本地副本 + 自动化比对」方案：

- `backend/internal/ast/schema/ast.schema.json` 为 `ast.schema.json` 的字节级副本（供 Go 侧 `go:embed` 使用）。
- `scripts/check-contracts.sh` 负责校验所有权威 Schema 与 Go 内嵌副本逐字节一致。

修改 Schema 时，务必先修改 `contracts/schemas/ast/v1/ast.schema.json`，再同步副本。

## 已知实现差异

- `external_link.url`：JSON Schema 使用 `format: uri`（RFC 3986，允许相对引用）；Zod 侧使用 `z.url()`（要求绝对 URL）。生成方应始终写入绝对 URL。
