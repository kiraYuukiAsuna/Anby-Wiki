# AI 来源导入（M6）

本包编排完整的来源导入流水线：`获取 → 解析 → 抽取 → 来源规划 → 匹配/冲突分类 → Proposal → Review`，但不直接写入 Page、Knowledge、Evidence 或 Governance 的权威数据表。所有正式写入均经由对应领域服务完成；模型只负责产出候选内容，不能发布 Revision 或 Claim，也无法伪造 Citation。

## 导入身份

普通 URL 导入与文件上传导入均可在不可变任务配置中指定 `author_actor_id`：该 ID 必须指向发起者本人拥有、位于当前 Wiki 内且处于启用状态的 `ai`/`import` Actor，且其所属账号仍为活跃管理员；省略时默认以发起导入的真人作为 Proposal 作者。无论是否指定机器作者，`initiated_by` 始终保留真人身份，来源、资产、计划操作与模型配置也继续归属发起者范围；Proposal 会额外记录 `import_initiated_by`，供发起者在自己的提案列表与详情中查看，但发起者不得代机器修改或签署提案。

任务重试、计划确认与重新规划均沿用原定作者。每次阶段启动及 Proposal 创建、写入、提交前，都会重新核验作者绑定，并通过 Actor 行锁与停用操作串行化。一旦作者被停用，任务会记录 `author_unavailable` 诊断并暂停，须恢复 Actor 及所属账号权限后方可继续；已生成的提案仍可由具备权限的真人照常处理。Worker 装配 AI Trust 后会记录信任等级、抽样比例及稳定抽样标记：机器生成的最终提案默认进入人工审核，仅 `Full Access` 级别机器作者的导入提案会自动批准并由 Worker 执行应用。`source_only` 模式不生成提案，因此不接受指定机器作者。

## 运行时

### 任务调度与模型配置

API 的 `POST /api/v1/import-jobs` 仅负责创建队列任务。Provider、API 根地址、模型名称、输出模式、模型最大输入 Token、来源 Chunk 字符数、超时、最大尝试次数及 API Key 均由当前账号在 `/account#document-understanding-model` 页面配置（默认上下文上限为 128000 Token，默认持久 Chunk 上限为 32000 Unicode 字符）。API Key 经部署主密钥加密后存于 `wiki_site.settings_json`，不再通过 Worker 环境变量注入。当配置缺失、停用或无法解密时，Worker 不会领取该 Wiki 下依赖模型的 `source_import` 任务，已有任务保持 `queued`；Runner 按最早任务时间扫描最多 16 个不同 Wiki，跳过配置不可用的 Wiki 并继续调度其余 Wiki。

部署环境仅需保留 `AI_CONFIG_MASTER_KEY`、`AI_KERNEL_URL`、`AI_KERNEL_INTERNAL_TOKEN` 以及对象存储配置：

- `S3_ENDPOINT` / `S3_REGION` / `S3_BUCKET` / `S3_ACCESS_KEY` / `S3_SECRET_KEY`

Worker 通过 `FOR UPDATE SKIP LOCKED` 原子领取任务，每次运行分配独立幂等键。优雅退出时停止领取新任务，并为在途任务预留有界收尾窗口。待处理 Wiki 采用 `DISTINCT ON (wiki_id)` 配合 `(created_at, id)` 确定性排序选取，避免对 PostgreSQL UUID 使用不受支持的 `min()` 等聚合函数。若 Worker 被强制终止或因部署替换中断，超过完整任务超时仍停留在 `running` 的遗留 Run 会被标记为 `worker_interrupted` 并自动重新入队，防止任务永久卡死。

### `source_only` 归档模式

`ingestion_mode=source_only` 专为大规模归档 Markdown、HTML、纯文本、JSON 或 CSV 来源而设：仍完整执行受控获取、MIME/magic 校验、恶意内容扫描、原始资产与解析 manifest 落盘，并通过 Evidence 服务固化不可变的 Source / SourceVersion / SourceChunk；Parse 成功后任务即宣告完成，不调用模型、不生成 ImportPlan 或 Proposal，也不发布页面。Worker 会在读取 AI 配置之前优先领取此类任务，因此即使模型未配置或已停用也可正常运行。PDF 与图片在该模式下会以 `source_only_unsupported_format` 显式失败；默认 `ingestion_mode=wiki` 保持完整七阶段流程。对于历史纯文本中混入的 NUL 填充字节，在确认整体仍为合法 UTF-8 后仅从解析 Chunk 中剔除并记录 `nul_bytes_removed` 警告，原始 Asset、`VersionHash` 与下载文件保持逐字节原样。

### 模型边界、分批并发与恢复点

模型调用统一经由私网 Semantic Kernel Sidecar：OpenAI-compatible 供应商可使用原生 strict JSON Schema，DeepSeek 使用 JSON Object 模式；Sidecar 针对 JSON 语法及权威 Schema 失败执行有限次纠正重试，Go Gateway 再做最终独立校验。Sidecar 不接触数据库、对象存储或用户会话。`document-page-layout-v2` 与 `document-region-analysis-v2` 共用同一边界识别全页布局与局部裁图；图片仅在当前页调用期间暂存，并与普通结构化调用一样记录 Prompt 版本、模型、Token、耗时与状态。布局与区域识别的实际 Prompt 版本均计入解析指纹。个人中心的文档理解模型测试会分别验证文本结构化输出与图片输入，纯文本模型无法通过验收。

Worker 会先从当前 Wiki 配置的模型最大输入 Token 中预留 Prompt 与 Schema 空间，再按估算 Token 和单批最多 6 个 Chunk 分批调度，最多并行处理 3 批（即使上下文较大，仍受独立的输出安全批量上限约束）。每批候选各自通过 Schema 与逐字证据校验后，以服务端生成的候选 ID 去重合并。若供应商返回 `output_truncated` 或 `invalid_structured_output`，仅对对应模型窗口执行二分重试——即便持久 Chunk 只有一个，也能在不新建 SourceChunk 的前提下沿语义边界临时二分，核验后的证据自动映射回原始 Chunk ID 与全局字符位置。获取、安全扫描与解析恢复点均不会重跑；单次结构化模型调用默认最多尝试 3 次。结构化 `content_json` 与正文一并计入窗口预算，单个不可再分窗口仍超限时返回稳定错误；任一窗口遭遇不可恢复错误会立即取消同批其余窗口，避免浪费 Provider 配额。任务超时后的失败收尾使用独立短超时 Context，不依赖已取消的模型调用 Context。

关于版本复用与恢复点：

- 相同 `SourceVersion` 的事实抽取可复用不可变 Extraction；页面规划则按 `ImportJob` 与导入要求独立生成，绝不因来源相同而复用另一任务的 Proposal。
- 同一 `ImportJob` 允许追加多个不可变 ImportPlan 版本，每版记录顺序号、父版本与规划输入快照。调整标题、导入要求或页面路由只会新增 Run 与 Plan，既不新建 Job，也不覆盖历史计划。仅当来源内容发生变化，或原 Job 已生成冻结 Proposal 后需要重新导入时，才新建 `ImportJob`。
- 解析成功后，不可变 `SourceVersion` 即成为该任务的恢复点；后续失败重试会直接复用已通过安全扫描的资产、SourceVersion 与 Chunk，将获取与解析阶段标记为 `skipped` 并直接从抽取继续，不会重复建源或重扫安全检查。完成/跳过 Parse 阶段与回填 `ImportJob.source_version_id` 在同一事务提交，确保后续模型失败时 API 仍可展示并跳转到已固化的 SourceVersion/Chunk；上传类任务的恢复点还必须匹配 Job 锁定的内容哈希。

### 失败诊断与提示注入人工复核

任务失败统一采用 OpenAPI `ImportFailure` v1，将 `stage` / `code` / `message` / `suggestion` / `retryable` 及可选 `details` 在同一事务中同步写入 Job、Run 与 Stage。诊断信息仅包含安全错误码、HTTP 状态码、失败页码、限额数值，以及抽取所用模型、质量分、候选数、提示注入标记与复用状态，绝不泄露 `err.Error()`、模型输出、来源引文、Prompt 或供应商响应原文。阶段启动、检查点更新或状态落盘出现异常时也会执行有界失败收尾；若任务已进入终态或存在更新的 Run，则优先保留后者，避免覆盖取消操作或进行中的重试。

`quality_gate` / `extract` 对应事实抽取阶段的安全门禁，排查时应优先查看 `prompt_injection_detected`，不要仅凭质量分推断原因。鉴于疑似提示注入可能存在误判，Prompt 已明确区分角色自述、对提示词的讨论及引用示例与针对导入器的控制指令；确定性规则也不再仅因出现 `system prompt` 等词汇便拒绝来源，但明确的忽略规则、泄露信息、伪造安全标记或跳过审核指令仍会直接拦截，并在复用不可变 Extraction/ImportPlan 时重新核查。

仅由模型标记出的疑似风险会进入 `action_required / quality_gate / extract`。Web 端会展示原文片段、页码、完整来源链接及「人工复核」入口；复核人必须是任务发起者本人、具备 `reviewer`/`admin` 权限的活跃真人用户，并填写 5–1000 字的复核理由。`reviewImportSafety` v1 严格绑定当前任务与对应 Extraction，将结论、复核人、时间与理由写入不可变的 `import.safety_reviewed` 审计记录。相同结论与理由具备幂等性，其他账号、机器身份、过期 Extraction ID 或试图覆写既有结论均会被拒绝。原文片段仅在受保护的详情接口返回，不进入失败诊断或审计日志。

确认误报后，系统会丢弃存在风险的 Extraction 图谱候选，复用原始 Chunk 重新规划，同时保持原 Extraction 及其标记不变。页面证据、保真度与质量门禁照常执行，且该路径强制要求人工确认计划，最终 Proposal 仍须经过治理审核。明确的控制指令不可被人工放行；若人工判定拒绝，后续重试或重新规划均受该任务内已记录的拒绝结论约束。基于同一 `SourceVersion` 新建的其他任务不会继承本任务的复核授权。读取旧版 `stage/code` 详情时，系统会按失败 Stage 的输入 `SourceVersion` 回查对应 Extraction 补全诊断，并按创建时间判断是否复用（未记录的历史质量阈值保持缺省），不改写任何历史数据库行或不可变制品。人工实体匹配的 `match_review` 流程完整保留。

### 来源获取、解析与多模态识别

HTTP 产品入口同时支持受控公网 URL 与 multipart 文件上传，覆盖 Markdown、HTML、纯文本、JSON、CSV、PDF、PNG 与 JPEG：公网 JSON 作为 API 快照处理，上传的 JSON/CSV 作为数据库记录导出处理，图片进入 LLM 布局与区域识别，PDF 则结合原生文本与同一视觉流程处理。文件上传先由 API 经 Evidence 服务写入私有对象存储，Job 配置仅保存对象键与内容哈希而不存正文，Worker 读取后会再次校验哈希。两条入口共享 MIME/magic 校验、300 MiB 上限、恶意签名检测、哈希校验与证据固化门禁。

- **Markdown**：接受 `text/markdown`、`text/x-markdown`，以及 MIME 缺失或为 `text/plain` / `application/octet-stream` 的 `.md`/`.markdown` 文件；扩展名识别优先于 JSON 内容探测。确定性解析保留标题、列表、任务列表、引用、代码块、表格与公式结构，不执行来源中的 HTML 或脚本，后续按既定流程规划并提交人工审核。
- **自动元数据推导**：来源固化前在最多 256 KiB 的有界窗口内推导结构化元数据——从 HTML `title`/meta、JSON 常用字段、Markdown front matter 与 RFC 头部提取标题、作者、发布者、日期、DOI/标识符与语言，并以 URL host、文件名和 MIME 补足。仅将这些短字段写入 Source metadata，不记录正文、Prompt 或密钥；请求显式传入的标题优先级高于自动推导结果。
- **PDF 与图片多模态解析**：Worker 通过 Poppler 从标准输入读取 PDF——`pdftotext` 提取每页原生 UTF-8 文本，`pdftoppm` 逐页渲染最长边 4000 像素的临时 JPEG。单份 PDF 上限 500 页，最多并行分析 3 页，页内区域串行识别，子进程不继承 Worker 环境变量。布局识别将图片缩放至最长边 1600 像素，区域识别从原始渲染图裁剪并限制最长边 2000 像素。当前账号配置的多模态模型先输出有序区域列表，再逐区域识别正文、表格、图表、图片与结构化数据。对于原生 PDF，区域文字仅在唯一匹配原文或仅存在纯空白差异可回填时固化为精确正文；重复、改写或未匹配的视觉文本不替代原文，未被区域覆盖的原文则作为补充分片保留。扫描页使用明确标注的视觉转写文本。完整解析 manifest 另存对象存储，`SourceVersion` 固化 Adapter、MIME、Provider、Prompt、模型与警告信息。PNG/JPEG 共用该 LLM 流程（像素上限 4000 万），区域坐标始终绑定原始图像尺寸，不会因布局图或裁图缩放而改变 Citation 定位。Worker 已不再依赖 Tesseract。
- **去白边与旋转校正**：PDF Adapter v3 与图片 Adapter v2 在布局分析前先裁除整图外缘空白，并按 PDF 每页 `/Rotate` 还原阅读方向（仅做图像边界采样，不执行语义布局或独立 OCR）。布局完成后合并同列、同章节的相邻正文，裁图四周留出水平 `64/1000`、垂直 `32/1000` 的安全边距；持久区域坐标按实际像素裁图并反向映射回原始旋转图，防止中文字符、标点与脚注被裁断。原始资产与已发布的 `SourceVersion` 不受影响。本方案不依赖 embedding 或独立 OCR/布局/表格模型，设计依据与调用成本约束见 [`Docs/MinerUReferencePlan.md`](../../../Docs/MinerUReferencePlan.md)。

### 事实抽取与实体匹配

DeepSeek 的 JSON Object 模式仅保证语法合法，因此 Semantic Kernel 会使用与 Gateway 相同的权威 JSON Schema 预校验并纠正非法输出；OpenAI-compatible 供应商则可使用原生 strict JSON Schema。抽取过程固定 `temperature=0`，DeepSeek 同时关闭 thinking，防止推理文本污染 JSON。

`source-extraction-v10` Prompt 注入当前固定的 Entity type / Claim property 词表，明确要求模型分配临时 `candidate_id`、使用 `entity_candidate_id` 引用同批实体值、禁止猜测持久化 Entity ID，并对实体关系施加严格的 subject/value 类型与方向约束：作品与 RFC 可使用 `issued_by`、`document_identifier`、`document_category`、`document_status`、`updates` 与 `obsoletes`，不再把发布组织错压成 `part_of`。抽取策略通用于规格、手册、设计文档、数据集和运维记录：除主主题外，正文中被至少一句或一行表格实质描述的命名概念、标准、软件、产品、组织、事件、地点或作品也可作为可复用 Entity 候选；参考文献、致谢、样板及联系信息中的孤立名称不会仅因出现就被抽作候选。

跨批合并会归并缩写/全名及 label/alias 命中的同一 Entity，并确定性剔除方向错误、类型不符或主体指向自身值的自引用 Claim；相同规则在逐字证据核验、稳定 ID 分类与 Knowledge 写入边界多层兜底，复用旧 Extraction 时同样重跑。`instance_of` 仅保留引文中明确表达分类关系、且分类短语直接连接候选主体与值标签的条目，避免将「基于 JavaScript 语法」误抽为 `JSON instance_of JavaScript`。同一主体的单值属性若在单批中出现多个取值，分类器按「支持现有事实 > 置信度 > 证据覆盖 > 稳定 ID」保留唯一胜出项；Composer、Apply 前置校验与 Knowledge 写入约束继续兜底拦截不可应用的 Proposal。

证据核验与容错规则如下：

- 允许事实候选为空：来源仍可进入 `source-import-plan-v13`，由不受固定 Entity/Claim 词表约束的页面规划环节评估百科价值。
- 模型给出的引文必须在原文中逐字存在；服务端重新推导 rune 范围以修正模型常见的 Unicode/字节计数偏差。若引文在文本中多次出现，选取距离模型提示位置最近的精确匹配，仅在最近距离并列时拒绝；模糊匹配、翻译或改写均不能作为证据。
- 当模型复制了正确的逐字引文但写错 Chunk UUID 时，仅当该引文能唯一定位到同一 `SourceVersion` 的某个 Chunk 时，领域层才自动纠正引用；其余无法核验的证据与候选直接丢弃，并按保留比例下调质量分，不再让单条坏证据拖垮整批有效候选（若完全没有可核验证据则严格失败）。
- 模型回显错误的 `SourceVersion` 时按请求权威 ID 纠正；重复的临时候选 ID、悬空或歧义 Claim 引用以及非法有效期仅淘汰受影响的 Claim，不影响同批其余可核验候选。
- 若淘汰比例导致整体质量分跌破阈值，仅在同时满足「整体分不低于半门槛、保留候选平均置信度达到完整门槛、且每个候选均具已核验证据」时允许继续；疑似提示注入仍须先经过前述拒绝或人工复核流程。
- 来源标题与上传文件名仅作主体发现上下文，不可单独充当证据；需求、规格与技术报告中的候选仍须由 Chunk 内逐字引文支撑。

页面规划完成后，与 `create`/`update` 路由标题直接匹配的 Entity 会进入实体匹配；路由正文或证据中明确提及且自身具备证据的候选 Entity 也会被保留，用于正文 `entity_reference` 与后续 Claim 依赖。有效 Claim 可沿已选主体顺带引入其依赖的 Entity 值，参考文献中的其余候选留在不可变抽取记录里，不会无差别转为 Proposal 写入。匹配完成后，服务端固化在 Extraction 中的 Entity `candidate_id` 直接作为新实体的最终预分配 UUID。一次 `ImportJob` 仅合成一个复合 Proposal：所有 `create_entity` Operation 排在 Claim Operation 之前，Claim 的主体与实体值在 Compose 时解析为既有或预分配的稳定 UUID。整组 Operation 在单个治理事务中冻结，审核通过后经由同一 ChangeBatch 原子应用；任一 Entity、Claim、Citation 绑定、Audit 或 Outbox 失败均整体回滚，杜绝部分落盘的中间态。使用未登记属性或值类型不匹配的单个 Claim 会被局部淘汰，不影响同批其余有效数据。新实体 canonical key 采用 `type_key:label`，防止不同类型的同名实体在整批应用时冲突。

身份归一化仅折叠大小写与空白，保留 `C++`、`C#` 等有语义符号。人员缩写仅在全量候选集中能唯一对应全名时合并，否则保持独立候选交由人工决断。Match 阶段持久化候选列表、备选项、匹配分数、跳过 Claim 原因与已做决定，任务详情支持明确选择已有 Entity、新建 Entity 或忽略，绝不在无法唯一匹配时静默制造重复实体。Claim 去重遍历同一主体与属性下的完整现有集合，仅当值与有效期完全一致时判定重复，避免多值属性因首条值不同而被误判冲突。

### 页面规划、保真审计与 Proposal 合成

`source-import-plan-v13` 在事实抽取之后负责来源理解与页面路由。它首先按标题、来源名与 Entity/alias 召回已有页面及可替换 Block，允许单份来源同时规划多个 `create`、`update`、`link` 与 `ignore` 路由。模型需要在来源明确提及候选页主题或同批多页面存在明确关系时生成 `link`；服务端还会从已采纳正文证据中确定性补齐命中的候选页链接。`link.related_to` 显式指向同批 `create`/`update` 页面并附带原文证据，后续编译为稳定的 `page_reference` 并由投影生成反链。每个新增或改写 Block 均须绑定可逐字核验的 SourceChunk `evidence`；`update`/`replace` 仅能引用服务端提供的 Page/Block ID。模型只需输出页面语义、正文与 `chunk_id + quotation`，其余机械字段（SourceVersion、字符范围、页码、空集合、Block 模式与质量分）均由服务端补齐。遇到输出超长、结构非法或局部证据失败时，系统按临时模型窗口自适应二分；若窗口仍存语义错误，则携带校验反馈最多重试 3 次。候选页面按相关性裁剪而非字母序截断，显式目标与精确标题命中优先，同名碰撞时补回已有正文参与去重。

针对 RFC 等硬换行文本，仅允许将字母、标点与大小写完全一致的纯空白差异回填为不可变 Chunk 中的原始逐字引文。多个独立窗口并行规划后，直接经过确定性的路由/段落合并、空路由与薄 `create` 路由剔除、无内容标题清理以及仓库导航/非正文区段过滤，不再借助一次大输出 LLM 调用重写全盘计划，避免把可选的「收敛」步骤变成新的单点故障。页面计划支持标题、段落、无序/有序列表、引用、Todo、Toggle、Callout、表格、程序代码、块级公式与预格式内容，所有嵌套块由服务端分配稳定 Block ID。固定宽度流程图、ASCII 图、协议布局与多行公式文本使用 `preformatted` 块逐字保留，`code` 块专用于程序代码。单一 `create`/`update` 路由下，服务端还会从 SourceChunk 确定性提取布局片段并补齐模型遗漏；程序代码与预格式文本均须精确匹配一条 `evidence` 引文，最终固定宽度覆盖率直接影响 fidelity，防止遗漏布局内容的计划凭模型自报分蒙混过关。仅在文档头、署名、联系方式或元数据中出现的作者、编辑、贡献者、出版者或发布机构不会生成独立页面，只有来源包含独立的人物或机构正文时才保留对应路由。Composer 通过 Citation 领域服务按稳定 ID 去重，同一段不可变证据在重试、多窗口或多路由间只会生成一条 Citation 记录。

HTML 来源优先从 DOM 的 `main` 正文区域提取语义块，剔除导航、侧栏、页眉与页脚。跨窗口合并会自动归并近义段落；单页指令中的标题与内容块上限在最终合并计划上生效，代表块综合正向要求覆盖度、排除项与引文直接支撑度筛选，最终正向要求覆盖率同样约束 fidelity。未设上限的已有页更新受相对原页规模的扩张门禁保护，异常膨胀的更新会停在 Plan 阶段，既不静默截断也不放行至 Proposal。用户要求中明确点名的函数或方法标识符必须全部出现在最终计划中。Grounding 仅评估正文块，标题不拉高均分，任一正文块低于直接支撑底线即整份计划不通过质量门禁。

确定性合并结束后，`source-import-plan-fidelity-v6` 按原始 Chunk 分窗比对完整页面计划，逐项核查定义、约束、禁止事项、条件、例外、先后顺序、数量、互操作与安全要求。模型仅返回附带精确 `chunk_id + quotation` 的遗漏段落，由服务端重新定位并插入既有路由与章节，禁止借审计新建页面、猜测章节或将 `evidence` 引文译成目标语言。若单个保真分窗经三次纠正仍包含无法核验的修复项，系统只丢弃坏修复并撤销其覆盖率增益，不连带作废已独立核验的计划与同窗有效修复；仅 `complete`/`coverage` 元数据自相矛盾时亦按同一原则保守归一化，回退后的覆盖率仍须达标。最终 `quality_score` 摒弃模型自评分，由服务端按权重计算：原文保真度 35%、证据支撑 25%、文章结构 20%、去重精炼 10%、路由置信度 10%。凡保真度低于 `0.70`、证据或结构存在硬伤，或综合分低于账号阈值（默认 `0.70`）者，一律停留在 Plan 阶段不生成 Proposal；达标后方可进入匹配与审核。通过质量门禁且未触发安全复核的中间计划自动确认；经安全复核后重新规划的版本则须由发起者确认精确的 Plan 版本号。需注意，计划确认本身不等于批准或应用最终 Proposal，最终写入仍由治理策略把关。该机制借鉴了 VeronicaWIKI 的生成后保真审计，但所有修复严格遵循 Anby 的不可变证据模型，绝不把无法定位的「遗漏原句」兜底堆入正文。

文章结构由服务端确定性规范，不交由模型随意编排：正文标题统一归整为从 H2 起步且不跳级，清除模型擅自生成的 References / See also / Further reading / External links 等尾部样板；存在页面关联时自动生成标准 H2 `参见`/`See also` 及 `PageReference` 列表。当路由能唯一匹配主 Entity 时，Composer 同批写入 `set_page_entity_binding` 并在文首插入内置 `article-infobox` Component；更新已有页时复用既有标准章节与 Block ID，避免重复尾部或信息框。References 区块由当前 Revision 中已核验的 Citation 投影自动生成，绝不复制模型编造的书目文本，也不会把页面互链伪装成 Citation。

规划阶段同时向模型提供当前 Wiki 内最多 100 个现有手动专题（附专题名称及已发布说明页的有界摘要）。`create`/`update` 路由可在 `collections` 中推荐归属：只能从候选列表中选取稳定 ID，并附理由、置信度与精确原文引文；服务端补齐名称、过滤未知目标与无效证据，并跨窗口按专题 ID 合并。规则与动态集合不接受推荐写入，`link`/`ignore` 路由不产生专题归属。专题推荐与正文一并固化为不可变计划，在导入详情页展示并随计划确认，最终 Proposal 仍需人工审核。

Composer 将页面路由、专题归属与 Entity/Claim 决策合成为单一的 Wiki 级复合 Proposal：正文中实际采纳的实体编译为稳定 `entity_reference`，标题证据保留在 Operation 上而不渲染冗余行内 Citation；新建页预先分配 Page ID，使同批新页可直接写入相互指向的稳定 `page_reference`；更新页携带规划时的 Revision 基线与每个 `replace` Block 的哈希基线，审核时可按页面维度查看所有 Operation。Compose 前再次核对 Current Revision 与 Block 哈希，确保规划期间产生的人工修改会让陈旧计划失败而不被覆盖。Apply 阶段执行跨页面 Revision/Block 与 Claim 冲突检测，在单一事务内完成多页面、知识对象及专题成员的创建或更新（重复加入专题会保留原有成员且不记入本批新增，回滚时不会误删历史归属）；任一步骤失败均整批回滚。成功响应返回全部 `revision_ids`，ChangeBatch 回滚则按审计账本对整批追加补偿。此外，Composer 校验 Typed Block 时先读取 `type` 直接分派至对应子 Schema，避免对大型嵌套表格递归遍历根 `oneOf`；空表格单元格固定输出 `content: []`，避免因 `omitempty` 丢失 `text` 字段而生成非法 Text 节点。

## 安全边界

- **SSRF 防护**：URL 仅允许 HTTP(S) 的 80 与 443 端口，逐跳校验 DNS 解析与重定向；真正 Dial 建立连接时再次拦截内网、回环、link-local、CGNAT、benchmark 等网段，防御 DNS rebinding。
- **证据优先落盘**：原始资产与 Source 在解析前即完成持久化，即使后续解析失败也不会丢失原始证据。
- **零执行解析**：Markdown、纯文本、HTML、PDF、图片、JSON 与 CSV 解析仅输出稳定 Chunk、页码/章节/字符范围或图像区域，不执行来源内任何脚本或指令；Poppler 运行在只读根文件系统、非 root、全量剥离 Linux capabilities 的 Worker 容器内。
- **双重门禁**：抽取结果先经权威 JSON Schema 校验，再逐条复核 `source_version_id`、Chunk ID、逐字引文与字符范围；一旦检出 Prompt Injection 或质量低于门槛立即中止，不生成 Citation 或 Proposal。
- **人工仲裁与风险抬升**：实体歧义一律转入人工 Review，绝不静默合并或制造重复实体；Claim 明确区分新增、支持、矛盾与替代，涉及人工验证 Claim 时自动抬升风险等级。
- **治理闭环**：Compose 产出的 Operation 须再次通过 Operation v1 Schema 校验；Apply 阶段仍须通过 M5 的权限、审核、冲突检测与原子事务门禁。
- **诊断脱敏**：`error_json` 仅记录失败阶段与稳定错误码，不落库来源全文、Prompt、密钥或供应商响应体；PDF/OCR 与抽取失败会明确区分组件缺失、页数或像素超限、未识别文本、供应商错误、超时、Schema 不合规及证据不合规。
