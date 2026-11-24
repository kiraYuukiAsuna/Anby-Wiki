# ADR-0015：AI 合并采用客户端辅助 Yjs CAS

状态：已接受（M8-T06）
日期：2026-07-23

## 背景

Governance 模块已具备基于 Base / Current / Proposed 检测语义冲突并持久化 `MergeConflict` 的能力，但 Go 协作服务仅将 Yjs update 视作不透明二进制存储，无法在服务端安全地将合并后的 AST 编译为 Yjs update。若仅发布 AI Revision 后直接改写 WorkingDocument 的 base，仍含人工未发布编辑的工作副本会在下次发布时覆盖掉 AI 内容。

## 决策

- 不引入 Node/Yjs sidecar；Yjs 状态物化与 delta 计算继续留在既有浏览器 Adapter 中完成。
- 客户端基于已追平至 server sequence `S` 的 `Y.Doc` 物化 Current Working AST，调用 Governance 三方合并接口，获取 Merged AST 或显式 `MergeConflict`。
- 无冲突时，客户端在克隆的 `Y.Doc` 上将 Merged AST reconcile 为 Yjs delta，并携带 `working_document_id`、`expected_sequence=S` 与幂等 update ID 提交至服务端。
- 服务端在单个事务内锁定 WorkingDocument：仅当文档处于 `active` 且 `latest_sequence=S` 时才接纳 delta、推进 sequence，并同步更新 Proposal、ChangeBatch 与 Audit 状态。
- 若 sequence 不匹配则返回冲突，客户端必须先拉取最新 update 并重新执行三方合并，严禁强行追加旧 delta。
- 存在语义冲突时不生成 delta，而是将 Base / Current / Proposed 差异写入既有 `MergeConflict`，由 M8-T07 的冲突解决流程显式处理。
- AI Actor 依然无权直接写入正式内容；最终 Revision 发布继续由真人身份经 Page Service 完成。合并进入 WorkingDocument 不等同于正式发布。

## 影响

- M8-T06 需提供「预览三方合并」与「CAS 接纳 Yjs delta」两个治理接口边界。
- `CollaborationClient` 需对外暴露当前 durable sequence，并支持在克隆文档上计算 delta。
- M8-T08 验收用例必须覆盖「预览后有新的人类编辑到达 → CAS 拒绝 → 客户端拉取恢复并重试 → 最终收敛」的完整竞态链路。
- Yjs update 原始内容不写入日志；服务端仅记录 Proposal、WorkingDocument、sequence 与 ChangeBatch 标识。
