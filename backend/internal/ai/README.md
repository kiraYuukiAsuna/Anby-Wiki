# AI Gateway（M6-T01）

`Gateway` 是业务层唯一的模型调用边界：业务请求仅传入 provider/model、Prompt key、模板变量以及可选的 ImportJob/Run ID，不依赖任何供应商 DTO。Gateway 从 PostgreSQL 的 Prompt Registry 读取当前激活版本、渲染模板，并统一承担并发限制、单次超时、临时错误指数退避与 JSON Schema 校验；无论成功、超时、供应商失败还是结构非法，都会审计记录模型/Prompt 版本、Token 用量与耗时。

内置 `OpenAICompatibleProvider` 使用 `/chat/completions` 的严格 `json_schema` 输出模式；`DeepSeekProvider` 使用 DeepSeek 的 `json_object` 输出模式并关闭 thinking，返回内容仍由 Gateway 按同一份权威 JSON Schema 严格校验。JSON Object 抽取固定设置 `temperature=0`，避免同一来源在重试间随机返回空候选。两种 Provider 均不会将 `Authorization`、请求 Prompt 或供应商错误响应体写入错误消息，只记录 `http_400` 等稳定安全错误码。`429`、`408` 和 `5xx` 标记为可重试，其余 `4xx` 不重试。新增供应商时只需实现窄 `Provider` 接口，所有供应商 DTO 必须隔离在本包内。

Worker 首次启用来源导入时，会幂等登记当前 Prompt 与版本规则：

- **事实抽取（`source-extraction-v10`）**：明确区分临时候选 UUID 与持久化 Entity ID，提供运行时支持的 Entity type / Claim property 词表与关系方向约束；作品/RFC 属性具备独立语义，禁止用 `part_of` 替代发布组织，也禁止任何 Entity 关系指向自身；`instance_of` 仅允许存在明确分类措辞的单值候选，禁止退化为通用关联，同时支持 `text` / `table` / `chart` / `figure` / `page` 类型 Chunk。抽取会保留正文中被实质描述的命名概念、标准、软件、产品、组织、事件、地点或作品，供后续正文实体引用使用；Extraction 输出 Schema 直接复用 `importer` 内嵌的权威副本。
- **页面规划与保真审计（`source-import-plan-v13` / `source-import-plan-fidelity-v6`）**：多窗口规划结果由服务端确定性合并，再由保真审计对照原始 Chunk 执行证据化遗漏检查与章节级修复。规划契约允许使用 `code` 逐字保留固定宽度图与协议布局；单路由计划还会由服务端确定性补齐模型遗漏，并将布局逐字覆盖率纳入最终 fidelity。规划阶段采用仅含语义内容与 `chunk_id + quotation` 的轻量 Schema，完整 ImportPlan v1 由服务端补全；保真审计采用仅允许既有 `route_index` 与精确 evidence 的独立内部 Schema，最终质量分由服务端计算而非采信模型自评。规划与服务端补齐都会从有证据的正文提及中生成内部页面链接，保真 v6 明确禁止翻译 evidence 引文，并在三次语义纠正耗尽后隔离无法核验的可选修复、同步撤销对应覆盖率增益。
- **多模态文档解析（`document-page-layout-v2` / `document-region-analysis-v2`）**：PDF 与 PNG/JPEG 通过同一 Gateway 发送布局图与区域裁图，共用 Prompt Registry、结构化 Schema 双重校验、重试与用量审计。两阶段的实际 Prompt 版本均参与解析身份计算，模型不生成页码、区域坐标、阅读序号或持久 ID。旧版 `document-page-analysis-v1` Schema 仅保留用于模型连接探针，Worker 不再调用整页转写 Prompt。
- **全局约束与版本演进**：抽取与规划均将用户指定范围与块数上限视为跨窗口全局约束，要求每条正文陈述由引文直接支撑，导航标签、标题、孤立代码或示例值不能支撑宽泛说明。Prompt 升级一律使用新 key，避免覆盖或静默改写运维已激活的旧 Prompt。

Semantic Kernel 边界在 `json_object` 模式下会将权威 JSON Schema 写入系统消息，并在纠错重试时附带待修正 JSON 与具体校验路径；DeepSeek 请求显式配置输出 Token 上限并校验 `finish_reason=length`，防止截断输出被误判为普通供应商失败。个人中心的文档理解模型连接测试使用完整的 Extraction v1 Schema，而不仅验证最小 JSON 对象。

Semantic Kernel 协议 2 采用 NDJSON 流式传输，事件契约见 [`generate-stream-v2.schema.json`](../../../services/ai-kernel/generate-stream-v2.schema.json)。每次实际供应商调用前发送 `attempt_started`，结束后发送同 ID 的 `attempt_finished`，最终发送 `result`。该 ID 同时通过 `X-Client-Request-Id` 透传给供应商（但不能假定供应商支持按该请求头去重或提供对账查询接口）。Go 侧严格校验非负计数、ID、完成顺序与模型一致性，每次物理尝试落库一条 Usage（`attempt_count=1`），输出截断与 Schema 纠正重试所产生的已报告 Token 同样计入。Kernel 耗尽重试后，Gateway 不再叠加外层重试。

请求取消时会保留已收到的回执，Kernel 断流后随即取消在途调用并关闭 HTTP Client。若供应商未返回 Token 用量，Usage 错误码会追加 `:usage_unreported`，此时数值仅代表已知下界，不能解读为免费。审计落库使用保留请求值的独立 Context（总超时 5 秒）；落库失败会记录到 Trace，原始模型错误继续作为业务失败原因。首次回执前的传输故障只能保守记录一次未知尝试；进程被强制终止、审计写入失败以及供应商在取消后继续计费的情况仍需结合外部账单核对。账号模型连接探针目前直接调用 Provider，不进入 Gateway 持久账本，预算核算需单独计入。

Kernel 继续兼容协议 1 调用方，升级顺序应为先发布 Kernel，再发布新的 API 与 Worker。需注意协议 1 无法在断流时提供完整物理回执；此外，请求/Token 指标与回执对账不等同于包含缓存折扣、峰谷计费及最终结算的供应商账单。
