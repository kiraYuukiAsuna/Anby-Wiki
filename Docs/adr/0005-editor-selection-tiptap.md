# ADR-0005：编辑器选型（Tiptap + Block Editor Adapter）

状态：已接受（M0-T02；2026-11-06 实现修订）
日期：2026-07-21
修订：2026-11-06

## 背景

实施方案要求编辑器内部模型与 Typed Block AST v1 之间能够**无损双向转换**：新建 Block 生成稳定 ID，编辑既有 Block 不改变 ID。此外，编辑器必须支持 Anby 自定义块与行内原子节点的原地编辑，避免将业务字段封装为不可直接编辑的静态控件。

## 决策

- **选型**：**Tiptap 3 + ProseMirror Schema + React NodeView**。
- **接入边界**：业务代码只能通过 `apps/web/components/editor/block-editor.tsx` 使用编辑器；`apps/web/lib/editor/` 负责 Tiptap JSON Document 与 AST v1 之间的双向映射。
- **验收标准**：
  1. AST v1 定义的全部 Block 与 Inline 节点在 Tiptap Schema 中均有对应的节点、mark 或可编辑 NodeView；
  2. Block ID 由我方生成 UUIDv7，序列化往返后保持稳定不变；
  3. 无法无损映射的编辑器特性在 Adapter 边界显式拒绝或受控降级，绝不静默丢弃数据。

## 备选方案

- **预置块编辑器组件**：基础集成成本较低，但在自定义块原地编辑和精细 AST 结构控制上受限。
- **Lexical**：块模型需额外约束，且与项目既有 ProseMirror/Tiptap 依赖体系不一致。
- **Editor.js**：块模型较为贴合，但 React 集成体验与社区维护活跃度偏弱。

## 影响

- 升级编辑器或调整 Schema 均视为契约变更，需人工复核 AST 往返语义，并完成类型检查、Lint、构建与 `/dev/editor` 冒烟验证。
- 业务组件禁止直接依赖 Tiptap 节点结构，跨边界仅传递 Typed Block AST v1。
- 阅读态、导出、AI 流水线、Diff、Proposal 与 Renderer 均不感知编辑器私有格式。

## 当前实现验证

日期：2026-11-06。实现位置：`apps/web/lib/editor/`（`schema` / `ids` / `fromAst` / `toAst` / `errors`）、受控组件 `apps/web/components/editor/block-editor.tsx` 以及开发专用验证页 `/dev/editor`（仅 development 可访问）。Tiptap 依赖锁定为 `3.31.3`，UUIDv7 由 `uuid@14` 的 `v7()` 生成。

### 验收标准 1：AST v1 Block/Inline 均有映射 —— 达成

- `paragraph`、`heading`、`bulletList`、`orderedList`、`listItem`、`blockquote`、`codeBlock`、`horizontalRule` 使用 Tiptap 原生或基础节点。
- `callout`、`todo`、`toggle`、`preformatted`、`equation`、`breadcrumb`、`column`、`pageButton`、`HTML`、`component`、媒体、外部内容及 AST `table` 均使用自定义 React NodeView。
- Page / Page Anchor、Entity、Claim、Citation、Math、Mention 与 Date Mention 采用行内原子节点；普通链接、下划线、删除线、行内代码与受限颜色等采用 mark。
- AST `table` 的 row/cell 为容器节点，单元格内部可继续嵌套任意 Block 子树。

### 验收标准 2：Block ID 我方生成且往返稳定 —— 达成

- `fromAst` 直接将 AST Block ID 写入 Tiptap 节点属性。
- `BlockIds` 扩展自动为缺少 ID 的新节点补全 UUIDv7。
- `toAst` 通过 `AdapterState.generatedIds` 将尚未写回的临时节点 ID 稳定映射为 UUIDv7。
- 列表与容器节点均直接持有 AST Block ID，不再需要列表容器或提升段落的 sidecar 映射。

### 验收标准 3：不映射特性显式拒绝或降级，不静默丢失 —— 达成

- Tiptap Schema 不暴露无法落入 AST v1 的节点类型。
- `toAst` 遇到未知行内节点、未知 mark、越界颜色或非法 JSON 属性时立即抛出明确错误。
- `toAst` 产出统一经过 `parseDocument`（Zod）校验，失败抛出携带 issue 路径的 `AstValidationError`。
- 空文档在编辑器内表现为一个空段落；相邻同样式文本节点与空文本节点可能被 ProseMirror 合并或规范化，属于编辑器层已记录的受控降级。

### 结论

三条验收标准全部达成，维持 Tiptap + Block Editor Adapter 选型。业务代码持续仅经由 `components/editor/block-editor.tsx` 接入，避免 Adapter 内部结构泄漏至 UI 层。
