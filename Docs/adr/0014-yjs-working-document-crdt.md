# ADR-0014：WorkingDocument CRDT 采用 Yjs

状态：已接受（M8-T01）
日期：2026-07-23

## 背景

M8 需要支持字符级协作编辑、Block 增删与移动、属性修改、离线合并以及多客户端最终收敛，同时坚持 Typed Block AST v1 作为正式内容契约。CRDT 状态仅属于 WorkingDocument，既不能替代不可变的 Revision 与 ContentSnapshot，也不能把自动操作收敛误当作语义冲突裁决。

现有编辑器基于 Tiptap/ProseMirror，AST Adapter 已确保稳定 UUIDv7 Block ID 及 AST v1 无损往返；因此 Yjs 状态同样应经由 AST Adapter 物化，而非直接取代权威 AST。

## 决策

- WorkingDocument CRDT 采用 **Yjs 13.6.27**，依赖锁定精确版本。
- 数据映射：AST 对象映射为 `Y.Map`，有序集合映射为 `Y.Array`，可协作正文映射为 `Y.Text`。
- 结构字段保持标量：`id`、`type`、引用目标、URL、枚举等字段直接存为标量值；CRDT 内部 item ID 不得取代 AST 的 UUIDv7 Block ID。
- 块移动经 Adapter 物化后执行删除再插入，必须保留原 AST Block ID；最终物化阶段统一校验文档结构与 ID 完整性。
- 网络传输与持久化使用 Yjs 二进制 update / state vector；服务端额外分配单调 `sequence`，仅用于持久化游标与断线补发，不干预 CRDT 因果顺序。
- 每次发布前必须先将 Yjs 状态物化为 JSON，并先后通过前端 `parseDocument` 与后端 `ast.ValidateJSON` 校验；校验不通过禁止创建 Revision。
- 正式发布仍调用 Page Service，并校验 WorkingDocument 的 `base_revision_id` 对应当前 Revision。CRDT update、snapshot 与 sequence 均不进入正式版本历史。
- CRDT 仅解决操作层收敛；Base / Current / Proposed 之间的语义冲突继续交由三方合并与 `MergeConflict` 处理，绝不自动覆盖裁决。

## 备选方案

- **Automerge**：数据模型清晰且内置同步协议，但在当前编辑器生态下需新增独立的 ProseMirror 事务桥接，包体积与集成复杂度更高。
- **直接使用 ProseMirror Transaction 日志**：在线协同成熟，但离线因果合并、状态向量与跨服务恢复均需自研补齐。
- **自研 OT/CRDT**：在 M8 周期内无法充分验证正确性，且长期维护成本过高，予以排除。

## 影响

- M8-T02 负责持久化 Yjs update/snapshot 原始字节、哈希、sequence 与 codec version。
- M8-T03 的 WebSocket 协议以 state vector、binary update 与 server sequence 为核心；Presence 属于易失状态，不落权威表。
- M8-T04 只能经既有 `BlockEditor` 与 AST Adapter 边界接入，业务组件不得直接依赖 Yjs 或 Tiptap 内部结构。
- 未来若对 Yjs 做大版本升级或调整 CRDT 根结构，必须递增 `codec_version` 并提供旧快照恢复路径。
