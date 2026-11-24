# Extraction Candidates v1

`candidates.schema.json` 是 M6 阶段模型结构化抽取的跨语言权威契约。所有 Entity 与 Claim 候选都必须携带 `SourceChunk` ID、原文 `quotation` 及字符范围；只有通过 Schema 校验、Chunk 归属核验与原文子串复核的候选，才能进入实体匹配与 Proposal Composer。

引用同批抽取的实体值时，应使用 `entity_candidate_id`；仅当输入明确给出已有 Wiki Entity 的 UUID 时，才允许使用 `entity_id`。实体与属性值的引用均会在证据校验及跨批合并阶段同步核验并重映射。

模型输出一律视为不可信输入。本项目目前处于预发布阶段，v1 在冻结前允许直接替换；冻结后，任何删除字段、变更既有语义或新增必填字段的改动都必须发布新版本。
