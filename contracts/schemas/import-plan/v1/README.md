# ImportPlan v1

`plan.schema.json` 是 AI 来源导入阶段的页面规划契约，位于事实抽取之后、ProposalOperation 合成之前，用于描述来源概况、一条或多条页面路由，以及附带逐字证据的 Typed Block 草稿或补丁。

- `create` 路由支持一次创建多个新页面；`update` 路由只能选用服务端提供的候选 Page ID。
- `append` 生成新增 Block；`replace` 只能指向候选页面中明确提供的 Block ID。
- `update` 路由会固化规划时的 `planned_revision_id`，`replace` Block 会固化 `target_block_hash`；Composer 在生成 Proposal 前必须重新核验两者，防止覆盖规划完成后的人工修改。
- 模型不生成权威 Page / Block / Citation ID，所有 ID 均由服务端校验通过后统一预分配。
- 同批 `create` 路由由服务端预分配 Page ID，因此计划内的页面互链可直接编译为稳定的已解析 `page_reference`，无需等待目标页面先落库。
- 所有正文 Block 都必须绑定可在对应 SourceChunk 中逐字核验的 `evidence`。
- `create` / `update` 路由的可选 `collections` 字段用于推荐加入现有手动专题，记录服务端固化的专题名称、推荐理由、置信度与逐字证据。候选列表仅来自当前 Wiki（上限 100 个），模型不得新建专题，也不能推荐规则或动态集合；无证据、未知 ID 或重复项由服务端统一过滤合并。旧版计划缺少该字段时按空集合处理，不修改不可变的历史计划记录。
- 专题归属随导入计划一同展示并确认，随后编译为人工审核 Proposal 中的 `add_collection_membership` 操作，与页面发布共享同一个 ChangeBatch，支持整批补偿回滚。
- `link.related_to` 必须逐项精确匹配同一计划内 `create` / `update` 路由的页面标题，并携带可核验的 `evidence`；写入时会编译为指向目标页的已解析 Typed AST 页面引用，反向关系由 `page_link_projection` 重建。无有效来源路由的 `link` 会被丢弃，`ignore` 不产生任何写入。
