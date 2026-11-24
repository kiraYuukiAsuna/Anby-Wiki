# ProposalOperation v1

`operation.schema.json` 是 Proposal 有序原子操作的跨语言权威契约（JSON Schema draft 2020-12）。Go 运行时在 `backend/internal/governance/schema/` 下内嵌了字节级副本，两者一致性由 `scripts/check-contracts.sh` 校验防漂移。

每条操作均须携带以下字段：

- `base`：基础 Revision 或知识状态版本；
- `target`：稳定的 Page / Block / Node / Entity / Claim / Citation ID；
- `expected_hash`：目标旧值的 SHA-256 哈希（创建类操作可显式填 `null`）；
- `evidence`：Citation、SourceChunk 或人工说明；
- `risk`：风险级别与可解释的原因说明；
- `payload`：新值或操作参数。

`create_entity` 必须在 `target` 中同时携带 `wiki_id` 和预分配的最终 `entity_id`。这样一来，同一 Proposal 中后续的 `create_claim` 即可直接引用稳定的实体 ID，Apply 阶段无需维护临时候选映射。

`add_collection_membership` 必须提供 `sort_key`。以 Collection 为目标的提案仍需显式指定 `source_revision_id`；以 Wiki 为目标的提案对当前 Wiki 内的页面可省略该字段，Apply 会在本批次所有页面发布完成后自动绑定其最新 Revision。Wiki 级提案仅支持向现有手动专题添加页面成员，禁止跨 Wiki 操作，也不允许写入规则或动态集合。若页面已在目标专题中，操作会保留原有成员元数据且不生成新增审计记录，避免回滚时误删既有归属。

本项目尚处预发布阶段，`schema_version=1` 在冻结前允许直接替换；冻结后，任何删除字段、改变既有语义或新增必填字段的变更都必须新建 v2。
