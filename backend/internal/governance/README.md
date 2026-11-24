# governance — Proposal 安全写入边界（M5）

本包是 AI 与批量变更进入权威 Page 和 Knowledge 数据的唯一治理入口。模型及导入流程只能提交版本化的 `ProposalOperation`，无法直接发布 Revision、修改 Claim 或写入投影表。

## 生命周期

```text
draft → submitted → approved → applying → applied → rolled_back
                   ↘ in_review → approved/rejected
                   ↘ conflicted
```

- `Service` 负责幂等创建 Proposal，且仅允许在 `draft` 状态下按严格顺序追加 Operation。
- `Operation v1` 首先按 JSON Schema draft 2020-12 校验，完整覆盖 `Base`、`Target`、`Expected Hash`、`Evidence`、`Risk` 与 `Payload`。
- `RiskEvaluator` 仅自动批准无歧义的低风险引用改向；删除操作、普通正文修改、跨域外链、批量改名以及覆盖人工验证 Claim 均强制进入人工审核。
- `ConflictService` 核验 Revision、Block 哈希与 Claim 状态：无关块变动支持三方合并应用，目标内容变动则生成 `MergeConflict` 并禁止覆盖。
- `ApplyService` 在单个事务内创建 ChangeBatch，调用 Page 与 Knowledge 领域服务落盘，并同步写入 Audit/Outbox、推进 Proposal 状态；重复 Apply 幂等返回原 ChangeBatch。
- `RollbackService` 通过追加补偿 Revision 或更新 Claim 状态/替代关系实现回滚，历史版本始终保持不可变。
- `AuthorizationService` 叠加校验 Actor 类型、Role 与 PageProtection：`ai`/`import`/`anonymous` 即使被误授角色，也不得直接编辑、审核、Apply 或回滚；`system` 保留系统级恢复通道。

## Patch 与预览

`PagePatchEngine` 与 `KnowledgePatchEngine` 均不直接拼接 SQL 修改权威状态。页面 Patch 为纯函数，按顺序支持 Block 及引用的插入、删除、移动、替换与改向；Knowledge Patch 仅调用 `knowledge.Service` 暴露的事务方法。`PreviewService` 只读加载 Base 与 Current，在内存中合成 Proposed 结果、双视图 Diff、证据摘要与影响统计，不产生任何 Revision、Claim、Audit 或 Outbox 写入。

## 契约与检查

- 权威 Schema：`contracts/schemas/proposal-operation/v1/operation.schema.json`
- Go 内嵌副本：`schema/operation.schema.json`
- 防漂移校验：`make contracts-check`
