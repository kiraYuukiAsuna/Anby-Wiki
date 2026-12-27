# render — Typed Block AST v1 → 安全 HTML

`RenderHTML(doc *ast.Document) (string, error)` 将 AST v1 文档渲染为安全 HTML 片段（不含 `<html>`/`<head>`），供 `RenderedPage` / `RenderedSection` 投影构建与阅读 API（`GET /api/v1/pages/by-title`、`GET /api/v1/pages/{id}`）在投影未命中时实时回源使用，并以 `RendererVersion` 标记渲染器版本。

查看历史版本时调用的 `RenderHistoryHTML` 复用同一渲染核心，仅在既有块根元素上附加 `data-history-block-id`（表格行与单元格同样保留独立定位），既不包裹额外布局元素，也不写入投影。需注意动态引用会读取当前最新知识数据，调用方应向用户说明其不代表发布时刻的依赖快照。

## 渲染规则

### Block

| AST Block | HTML |
|---|---|
| `heading`（level 1–6） | `<hN id="{block_id}">…</hN>`；可折叠标题使用 `<details>` |
| `paragraph` | `<p>…</p>` |
| `todo` / `toggle` | 禁用 checkbox + 正文 / `<details>` |
| `bullet_list` / `ordered_list` / `list_item` | `<ul>` / `<ol>` / `<li>`（容器节点，递归渲染 `children`） |
| `table` / `table_row` / `table_cell` | 带可选 `caption`、列头与行头语义的 `<table>` |
| `code` / `preformatted` / `equation` | 程序代码 / 固定宽度原文 / 块级公式，均支持可选 `caption` |
| `breadcrumb` | `<nav aria-label="Breadcrumb">`，携带稳定 Page ID 的条目输出站内链接 |
| `column_list` / `column` | 按 `width_ratio` 布局的多列容器，窄屏由 CSS 自动堆叠 |
| `button` | 携带声明式动作数据的 `<button>`；渲染期无任何副作用 |
| `html` | 无脚本、无网络、无表单能力的 sandbox `srcdoc` `iframe` |
| `quote` | `<blockquote>…</blockquote>` |
| `callout` | `<div class="callout" data-callout="{kind}"><div class="callout-title">{kind}</div>…</div>` |
| `component` | 经冻结 `ComponentVersion` 与白名单 Registry 基于 Entity/Claim 渲染；无 resolver 时输出不含动态值的安全占位 |
| `image` / `video` / `audio` | 绑定不可变 AssetRevision 的图片、视频与音频播放器 |
| `file` / `pdf` | 不可变文件下载卡片 / 同源 PDF `iframe` 阅读器 |
| `bookmark` / `link_preview` | 基于冻结元数据的外部链接卡片；阅读期不回源 |
| `embed` | YouTube、Vimeo、Figma 白名单交互式 sandbox `iframe`；其他地址降级为安全链接 |
| `divider` | `<hr>` |

### Inline

| AST Inline | HTML |
|---|---|
| `text` | 转义文本；`marks` 按数组顺序由外向内嵌套包裹：`bold`→`<strong>`、`italic`→`<em>`、`underline`→`<u>`、`strikethrough`→`<del>`、`code`→`<code>`；颜色通过白名单输出 `data-text-color` / `data-background-color` |
| `inline_code` | `<code>…</code>` |
| `page_reference`（已解析） | `<a href="/pages/{target_page_id}" data-page-ref>{display_text}</a>`；带 `target_heading_block_id` 时在 `href` 末尾追加 `#{block_id}` |
| `page_reference`（未解析） | `<a class="unresolved" data-unresolved-ref data-target-namespace data-target-title>{normalized_title}</a>`，**不含 `href`，不可跳转** |
| `page_anchor_reference` | `<a href="/pages/{target_page_id}#{target_heading_block_id}" data-page-anchor-ref>{display_text}</a>` |
| `external_link` | `<a href="{url}" rel="noopener noreferrer nofollow" target="_blank">{display_text}</a>` |
| `entity_reference` | `<a href="/concepts/{entity_id}" data-entity-ref="{entity_id}">{display_text}</a>`；阅读时按主实体绑定解析至对应条目 |
| `claim_reference` | `<a href="/claims/{claim_id}" data-claim-ref="{claim_id}">{display_text}</a>` |
| `citation_reference` | `<sup id="cite-ref-{block_id}-{node_index}" data-citation-ref="{citation_id}" …><a href="#cite-note-{n}">[n]</a></sup>`；按全文 Citation 首次出现顺序编号，同一 ID 复用序号，并与文末 References 双向跳转 |
| `math` | `<span class="math" data-math-expression="{expression}">{expression}</span>` |
| `mention` | `<span class="mention" data-actor-id="{actor_id}">@{display_text}</span>` |
| `date_mention` | `<time datetime="{date}" data-date-mention …>{display_text}</time>` |

遇到未知 Block/Inline 类型、越界 heading level 或无法解码的 `content` 时直接返回 `error`，不做静默降级（正常路径下文档入库前已经过 `ast.ValidateJSON` 校验，不会触发）。

## 安全规则

渲染输出绝不允许引入任何脚本执行面：

1. 所有文本节点与 HTML 属性值一律经 `html.EscapeString` 转义（涵盖 `display_text`、`normalized_title`、`language`、URL 与 Block ID）。
2. `external_link` 仅放行 `http` / `https` scheme（经 `net/url` 解析并大小写不敏感判定）；其余协议（如 `javascript:`、`data:`、`vbscript:`）**一律降级为纯文本渲染，不生成 `<a>`**。
3. 严禁输出任何事件属性（`on*`）或可执行 `<script>` 标签；未解析页面引用不生成 `href`。
4. `html` Block 是唯一的自定义 HTML `iframe` 输出面：强制空 `sandbox`，内嵌 CSP 固定为 `default-src 'none'`，仅放行内联样式及 `data:` 图片/字体，彻底剥夺脚本、网络、表单、同源与弹窗权限。
5. `button` 仅输出经 base64url 编码的已校验动作描述。交互层经二次确认后，通知在前端展示、插块走 Proposal、Webhook 仅经公网 HTTPS 受控出口发出。
6. `bookmark` 与 `link_preview` 只渲染 Revision 中冻结的纯文本元数据，不注入远端 HTML、脚本或图片。交互式 `embed` 须同时命中 provider 与 URL 结构白名单，其 `iframe` 强制启用跨源 sandbox 及 CSP `frame-src` 白名单。

## 版本策略

当前 `RendererVersion` 为 `"v13"`，投影记录中的版本号与当前值不匹配时会自动降级实时渲染并等待重建。升版规则如下：

- 凡影响输出字节流的改动（标签结构、属性、转义逻辑、URL 策略等）均须递增版本号（`v14`、`v15`…）；
- 不改变输出结果的内部重构（性能优化、代码整理）无需升版；
- `RenderedPage` 与 `RenderedSection` 投影依赖 `RendererVersion` 判断缓存有效性，升版意味着触发全量重建，因此升版必须是显式决策；
- 当 AST `schema_version` 升级（如升至 v2）时，渲染器必须同步升版。

当前 `"v13"` 能力摘要：覆盖上表全部 Block 与 Inline 节点；`EntityReference` 保留实体 ID 并指向条目解析路径（唯一绑定直跳，多绑定供读者选择）；`CitationReference` 采用全文稳定编号并支持按章节懒加载传递序号与文末双向回链；`ComponentBlock` 经冻结版本与受信任 Registry 渲染，Entity 标签按「目标语言 → `und` → 其他主标签」回退并聚合多值 Claim。
