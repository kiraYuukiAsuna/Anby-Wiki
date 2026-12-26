# AI 来源导入（M6）

本包编排 `获取 → 解析 → 抽取 → 来源规划 → 匹配/冲突分类 → Proposal → Review`，但不直接写
Page、Knowledge、Evidence 或 Governance 的权威表。所有正式写入均调用相应领域服务；
模型只能产生候选，不能发布 Revision/Claim，也不能伪造 Citation。

## 导入身份

普通 URL 与上传导入可在不可变配置中指定 `author_actor_id`：必须是发起者拥有、
当前 Wiki 内启用的 `ai/import` Actor，且所属账户仍是活跃管理员；省略时保留真人
Proposal 作者。`initiated_by` 始终保留真人身份，来源、资产、计划操作和模型配置
继续使用发起者范围；Proposal 提供 `import_initiated_by`，发起者可在自己的提案
列表与详情中查看它，但不能替机器修改或签署提案。

重试、确认与重新规划保留作者。阶段启动和 Proposal 创建、写入、提交均重新核验
绑定，并以 Actor 行锁与停用操作串行。停用后保存 `author_unavailable` 诊断，
恢复 Actor 和所属账户权限后才能继续；已有提案仍可由有权限的真人处理。
Worker 装配 AI Trust，记录信任等级、抽样比例与稳定抽样标记；机器最终提案默认
进入真人审核，Full Access 机器作者的导入提案会自动批准并由 Worker 应用。`source_only` 不生成提案，因此不接受机器作者。

## 运行时

API 的 `POST /api/v1/import-jobs` 只创建队列项。Provider、API 根地址、模型、输出模式、
模型最大输入 Token、来源 Chunk 字符数、超时、尝试次数和密钥由当前账号在
`/account#document-understanding-model` 配置；默认
上下文上限为 128000 Token，默认持久 Chunk 上限为 32000 Unicode 字符。API Key 使用部署主密钥加密写入
`wiki_site.settings_json`。配置缺失、禁用或不可解密时，
Worker 不领取该 Wiki 中需要模型的 `source_import`，已有任务保持 queued；Runner 会按
最早入队时间依次检查所有待处理 Wiki，跳过不可用配置并继续处理其他 Wiki。输入预算来自当前模型配置。
完成或暂停任务要求对应的 Run 仍在该 Job 下运行，过期 Run 不能覆盖重试结果。
规划集合字段在写入前规范为数组，读取时由 `current_plan_id` 确定当前版本。

`ingestion_mode=source_only` 用于大规模 Markdown、HTML、纯文本、JSON 或 CSV 来源归档：仍执行
受控获取、MIME/magic 与恶意内容检查、原始资产和解析 manifest 存储，并通过 Evidence
服务固化不可变 Source/SourceVersion/SourceChunk；Parse 成功后 Job 直接完成，不调用
模型、不生成 ImportPlan/Proposal，也不发布页面。Worker 会在读取 AI 配置前优先领取
这类任务，因此模型未配置或被禁用时仍可处理；PDF/图片会以
`source_only_unsupported_format` 显式失败，默认 `ingestion_mode=wiki` 保持完整七阶段行为。
历史纯文本中的 NUL 填充在确认整体仍为 UTF-8 后只从解析 Chunk 移除，并记录
`nul_bytes_removed` 警告；原始 Asset、VersionHash 与下载内容保持逐字节一致。

模型调用经私网 Semantic Kernel Sidecar：OpenAI-compatible 可使用原生 strict JSON
Schema，DeepSeek 使用 JSON Object；Sidecar 对 JSON 和权威 Schema 失败执行有限纠正重试，
Go Gateway 再执行最终独立校验。Sidecar 不访问数据库、对象存储或用户会话。
`document-page-layout-v2` 与 `document-region-analysis-v2` 使用同一边界识别全页布局与
局部裁图；图片只在当前页调用期间保留，并与普通结构化调用一样记录 Prompt 版本、
模型、Token、耗时和状态。布局和识别的实际 Prompt 版本同时参与解析指纹。
个人中心的文档理解模型测试会分别验证文本结构化输出和图片输入，文本模型不能通过配置验收。

Worker 会从当前 Wiki 的文档理解模型最大输入 Token 中预留 Prompt/Schema 空间，再按估算 Token 和
单批最多 6 个 Chunk 分批调用，最多并行处理 3 批；较大上下文仍受独立的输出安全批量
上限约束。每批候选分别完成 Schema 与逐字证据核验后，以服务端生成的候选 ID 去重合并。
若供应商返回 `output_truncated` 或 `invalid_structured_output`，只二分重试对应模型窗口；
即使持久 Chunk 本身只有一个，仍可在不创建新 SourceChunk 的前提下按语义边界临时二分，核验后的
证据会映射回原始 Chunk ID 和全局字符位置。获取、安全扫描和解析恢复点不会重跑；模型结构化调用
默认最多尝试 3 次。结构化 `content_json` 与正文一起计入窗口预算，单个不可再分窗口
仍超限时返回稳定错误；任一窗口出现不可恢复错误会取消同批剩余窗口，避免继续消耗
Provider 配额。任务超时后的失败状态收尾使用独立短时限 Context，不依赖已取消的模型
调用 Context。

部署环境只保留 `AI_CONFIG_MASTER_KEY`、`AI_KERNEL_URL`、
`AI_KERNEL_INTERNAL_TOKEN` 以及对象存储配置：

- `S3_ENDPOINT` / `S3_REGION` / `S3_BUCKET` / `S3_ACCESS_KEY` / `S3_SECRET_KEY`

Worker 通过 `FOR UPDATE SKIP LOCKED` 原子领取任务；每次运行有独立幂等键。优雅退出时
停止领取新任务，并给已领取任务一个有界完成窗口。相同 SourceVersion 的事实抽取可复用
不可变 Extraction；页面规划按 ImportJob 与导入要求独立生成，不能因为
来源相同而复用另一任务的 Proposal。
待处理 Wiki 通过 `DISTINCT ON (wiki_id)` 加 `(created_at,id)` 确定性排序选取；
PostgreSQL UUID 不参与 `min()` 等不支持的聚合。
同一 ImportJob 可以追加多个不可变 ImportPlan 版本；每个版本保存顺序号、父版本和
规划输入快照。调整标题、导入要求或页面路由只新增 Run 与 Plan，不创建新的 Job，
也不覆盖旧计划。只有来源内容变化，或原 Job 已生成冻结 Proposal 后重新导入，
才建立新的 ImportJob。
Worker 被强制终止或部署替换后，超过完整任务超时仍处于 running 的遗留 Run 会标记为
`worker_interrupted` 并自动重新排队，防止任务永久卡死。
同一任务在解析成功后会把不可变 SourceVersion 作为恢复点；后续失败重试复用已通过
安全扫描的资产、SourceVersion 与 Chunk，把获取和解析阶段记为 skipped，直接从抽取继续，
不会重复创建来源或再次执行安全扫描。完成或跳过 Parse stage 与写入
`ImportJob.source_version_id` 在同一事务提交，因此后续模型失败时 API 仍能展示并导航
已固化的 SourceVersion/Chunk；上传恢复点还必须与 Job 中固定的内容哈希一致。

失败使用 OpenAPI `ImportFailure` v1：`stage/code/message/suggestion/retryable` 和
可选 `details` 在 Job、Run、Stage 同一事务保存。诊断只包含安全错误码、HTTP 状态、
失败页码、限制值，以及抽取的模型、质量分数、候选数量、提示注入标记和复用状态，
不序列化 `err.Error()`、模型输出、来源引文、Prompt 或供应商响应。
阶段启动、检查点或状态保存等异常也执行有界的失败收尾；已有终态或另一 Run 优先，
避免覆盖取消状态或正在执行的重试。

`quality_gate` / `extract` 表示事实抽取的安全门禁，应优先检查
`prompt_injection_detected`；不能仅依据质量分数推断原因。疑似提示注入可能误判，
模型提示明确区分角色自述、对提示词的讨论及引用示例与针对导入器的控制指令。
确定性检查不再因 `system prompt` 等名词出现而拒绝来源；明确的忽略规则、泄露信息、
伪造安全标记或跳过审核指令仍直接拒绝，并在不可变 Extraction/ImportPlan 复用时重查。并发规划时，以先保存的计划为准，取回该计划时同样检查风险标记和人工复核状态。

仅模型标记的疑似风险进入 `action_required / quality_gate / extract`。Web 提供
原文片段、页码、完整来源链接和“人工复核”入口；任务发起者必须为具 reviewer/admin
权限的 active human，并填写 5–1000 字理由。`reviewImportSafety` v1 绑定当前任务和
Extraction，结论、审核人、时间、理由写入不可变 `import.safety_reviewed` 审计。
相同结论及理由幂等，其他账号、机器身份、旧 Extraction ID 或覆盖结论均拒绝。
原文片段只在受保护的详情返回，不进入失败诊断或审计。

确认误报后丢弃风险 Extraction 的图谱候选，复用原始 Chunk 重新规划；原 Extraction
及标记不修改。页面证据/保真/质量门禁继续执行，且这条路径强制人工计划确认，
最终 Proposal 继续进入治理审核。明确控制指令不能确认放行；人工拒绝后，
重试或重新规划仍受任务内已保存的拒绝结论约束。同一 SourceVersion 的新任务
不会继承另一任务的复核授权。

HTTP 产品入口同时接收受控公网 URL 与 multipart 文件上传。支持 Markdown、HTML、纯文本、
JSON、CSV、PDF、PNG 与 JPEG：公网 JSON 作为 API 快照，上传的 JSON/CSV 作为
数据库记录导出，图片进入 LLM 布局与区域识别，PDF 进入原生文本与同一视觉流程。上传先由 API 经 Evidence
服务写入私有对象存储，Job config 只保存对象键与内容哈希、不保存正文；Worker 读取后
再次校验。两条路径共享 MIME/magic、300 MiB、恶意签名、哈希和证据固化门禁。

Markdown 接受 `text/markdown`，以及 MIME 缺失或为
`text/plain`/`application/octet-stream` 的 `.md`/`.markdown` 文件；扩展名识别优先于
JSON 内容探测。确定性解析保留标题、列表、任务、引用、代码块、表格和公式结构，
不执行来源中的 HTML 或脚本，后续仍按既有流程生成计划并交由人工审核。

来源固化前会在最多 256 KiB 的有界窗口中推导结构化元数据：HTML `title`/meta、
JSON 常用字段、Markdown front matter 与 RFC 头可提供标题、作者、发布者、日期、
DOI/标识符和语言；URL host、文件名与 MIME 作为补充。只把这些短字段写入 Source
metadata，不记录正文、Prompt 或密钥；请求显式标题优先于自动推导结果。

Worker 使用 Poppler 读取 PDF：`pdftotext` 保留每页原生 UTF-8 文本，
`pdftoppm -png` 逐页渲染最长边 4000 像素的临时 PNG，并由 Go 编码为规范 JPEG（生产环境使用盘载 `TMPDIR`）。PDF 最多 500 页，最多并行分析
3 页；页内区域串行识别，子进程使用最小化受限环境变量（隔离 Worker 机密）。布局请求缩到最长边 1600，
识别请求从原始渲染裁图并限制最长边 2000。当前账号配置的多模态模型先输出有序区域，
再逐区域识别正文、表格、图表、图片和结构化数据。原生 PDF 的区域文字仅在唯一匹配
原文或纯空白差异可回填时固化为精确正文；重复/改写/未匹配的视觉正文不替代原文，
未被区域覆盖的原文保留为补充分片。扫描页使用明确标记的视觉转写。
完整解析 manifest 另存对象存储，SourceVersion 固化 Adapter/MIME/Provider/Prompt/模型与警告。
PNG/JPEG 共用上述 LLM 流程，限制 4000 万像素；区域始终绑定原始图像尺寸，
不会因布局图或裁图缩小而改变 Citation 定位。PDF 渲染依赖 Poppler，视觉识别统一经 AI Kernel 调用多模态模型。
PDF Adapter v5、图片 Adapter v3 在布局前移除全图外缘空白，并按 PDF 每页 `/Rotate`
还原识别方向；这里只做图像边界采样，不执行语义布局或独立 OCR。布局后合并同列、同章节的
相邻正文，裁图留出水平 64/1000、垂直 32/1000 的边缘安全区；持久区域使用实际像素裁图并映射回原始旋转图，
避免中文、标点和脚注被裁断。来源固化前，流水线将 PDF 与多图来源中的 `figure`/`chart` 裁图、单主体图片
来源的无损原图，以及 HTML（`<figure>`/`<img>`）和 Markdown（`![alt](src "caption")`）中的 `data:image/*`
与受 SSRF/尺寸/签名校验保护的 `http(s)` 图片（单次最多 12 张、单张不超过 16 MiB、宽高至少 32px）通过
Evidence 服务存储为不可变 `AssetRevision`，并在对应 `SourceChunk.content_json` 写入 `asset_revision_id`、
`alt_text` 与 `caption`；单张外链图片抓取或校验失败记录 `embedded_image_skipped` 警告，不中断正文导入。
原始资产和已发布 SourceVersion 不修改。
本实现不使用 embedding 或独立 OCR/布局/表格模型。设计决策与调用边界见
[`Docs/adr/0023-llm-layout-and-region-parsing.md`](../../../Docs/adr/0023-llm-layout-and-region-parsing.md)。

DeepSeek 的 JSON Object 模式只保证返回合法 JSON，因此 Semantic Kernel 会使用与
Gateway 相同的权威 JSON Schema 预校验并纠正失败输出；OpenAI compatible 可使用供应商
原生 strict JSON Schema。抽取固定 `temperature=0`，DeepSeek 同时关闭 thinking，避免
推理正文污染 JSON 结果。

`source-extraction-v11` Prompt 同时提供当前固定 Entity type 与 26 项通用百科 Claim property 词表，
明确要求模型生成临时 `candidate_id`、简洁来源支撑的实体 `description` 与中英/缩写别名、
用 `entity_candidate_id` 表达同批 Entity 值、禁止猜测持久化 Entity ID，并为 Entity 关系规定严格的
subject/value 类型和方向；覆盖作品/规范属性（`issued_by`、`document_identifier`、`document_category`、
`document_status`、`updates`、`obsoletes`）以及人物、角色、组织、软件、产品、事件、概念与地点属性
（`affiliated_with`、`founder`、`creator`、`inception_date`、`role_or_occupation`、
`programming_language`、`license`、`version`、`platform`、`depends_on`、`participant`、`official_url`）。
参考文献、致谢、样板与联系信息中的孤立名称不会仅因出现而成为候选。跨批合并自动拆分括号内中英/缩写别名
（排除纯年份与类型消歧词），归并缩写/全名与 label/alias 命中的同一 Entity，并确定性拒绝方向、类型不成立、
非法 URL 或主体等于 Entity 值的自引用 Claim；相同约束在逐字证据核验、稳定 ID 分类与 Knowledge 写入边界
重复兜底，旧 Extraction 复用时也会重新执行。`instance_of` 仅保留引文中明确表达分类
关系且分类短语直接连接候选主体和值标签的候选；同一主体的单值属性若在一个模型批次中
出现多个值，分类器按“支持现有事实优先，其次置信度、证据覆盖、稳定 ID”只保留一个，
Composer/Apply 前置校验与 Knowledge 写入约束继续防御不可能应用的 Proposal。
事实候选允许为空：来源随后仍会进入 `source-import-plan-v15`，由不受固定 Entity/Claim
词表限制的页面规划判断百科价值。模型提供的
引文必须逐字存在；服务端会重新推导 rune 范围以纠正模型常见的 Unicode/字节计数偏差。
引文重复出现时选择离模型提示位置最近的精确匹配，最近距离并列才拒绝；模糊匹配、翻译
或改写文本始终不能成为证据。
当模型复制了正确的逐字引文但错指 Chunk UUID 时，导入领域层只会在该引文能唯一定位到同一
SourceVersion 的某个 Chunk 时纠正引用；仍无法核验的证据与候选会被丢弃并按保留比例降低
质量分，而不再让单条坏证据否决整批有效候选。没有任何可核验证据时仍严格失败。
模型回显错误 SourceVersion 时会使用请求中的权威 ID 纠正；重复的临时候选 ID、悬空或
歧义 Claim 引用以及非法有效期只淘汰受影响的 Claim，不再否决同批其他可核验候选。
淘汰比例导致整体质量分低于门槛时，仅在整体分仍达到半门槛、保留候选平均置信度达到
完整门槛且每个候选都有已核验证据时继续；疑似提示注入必须先经过上述拒绝或人工复核路径。
来源标题或上传文件名会作为主体发现上下文，但不能单独构成证据；需求、规格和技术报告
中的候选仍必须由 Chunk 内逐字引文支持。

页面计划完成后，匹配种子覆盖 `create`/`update`/`link` 路由标题命中的 Entity，以及在起草页面正文中实际出现、
具备逐字证据支撑的来源核心主题（`Profile.Subjects`）与携带有效 Claim 的实体；仅出现在简介元数据或参考文献中、
未进入页面正文的孤立候选不会生成图谱写操作。有效 Claim 可经过两跳受界传递引入其 Entity 值依赖。
匹配阶段同时结合目标页及规划中各 `update`/`link` 路由页的 `page_entity_binding` 信号。
匹配后，服务端生成并固化在 Extraction 中的 Entity `candidate_id` 直接作为新 Entity
的最终预分配 UUID，创建操作写入规划语言主标签与实体简介（`description`）。一次 ImportJob 只合成一个复合 Proposal：所有 `create_entity`
Operation 排在 Claim Operation 之前，Claim 的主体和 Entity 值在 Compose 时解析为
已存在或预分配的稳定 Entity UUID。整组 Operation 在一个治理事务中冻结，审核后再由
一个 ChangeBatch 原子应用；任一 Entity、Claim、Citation 绑定、Audit 或 Outbox 写入
失败都会回滚整批，不会产生只创建部分 Entity 的中间状态。
单个 Claim 若使用未登记属性、或值结构与属性类型不匹配，只淘汰该 Claim；同批其余
可核验 Entity/Claim 继续进入治理。新实体 canonical key 使用 `type_key:label`，避免
不同类型的同名实体在整批应用时互相冲突。

身份归一化只折叠大小写和空白，不删除 `C++`、`C#` 等有语义符号。人员缩写只有在
全量候选集合中能唯一对应全名时才合并；否则保持独立候选并进入人工处理。Match stage
持久化候选、备选项、分数、跳过 Claim 原因和已做决定，任务详情允许明确选择已有
Entity、创建新 Entity 或忽略；无法唯一匹配时不静默新建重复身份。
Claim 去重遍历同一主体/属性的完整现有集合，只有值和有效期都相同才视为重复；
多值属性不会因第一条现有值不同而被误判为冲突。

`source-import-plan-v15` 在事实抽取之后执行来源理解与页面路由。它先按标题、来源名、
Entity/alias 召回已有 Page 及可替换 Block，再允许一份来源同时生成多个 `create`、
`update`、`link` 与 `ignore` 路由。`link` 可指向已有候选页或同批新建路由页，`link.related_to` 显式选择同批
create/update 页面并携带原文证据；多路由导入还会为同源共现页面确定性补齐双向互链。每个新写或改写
Block 都必须绑定可逐字核验的 SourceChunk evidence；update/replace 只能引用服务端给出的
Page/Block ID。模型只输出页面语义、正文和 `chunk_id + quotation`；SourceVersion、字符范围、页码、
空集合、Block 模式和质量分均由服务端补齐，避免让模型重复计算机械字段。输出过长、结构错误或局部
证据失败时按临时模型窗口自适应二分；窗口仍有语义错误时，服务端携带校验反馈最多尝试三次。
候选页面按相关性裁剪而非字母序截断，显式目标和精确标题命中优先；同名碰撞时补回
已有正文参与去重。
对 RFC 等硬换行文本，
只允许将字母、标点和大小写全部一致的纯空白差异回填为不可变 Chunk 中的原始逐字引文；
独立窗口并行规划后直接经过确定性的路由/段落合并、空路由/薄 create route、无内容
标题、仓库导航与非正文区段清理。
页面计划主动组织结构化块：包含定义性导言段落、多级标题、并列多维规格/对比语义 `table`、
流程步骤 `ordered_list`、要点条目 `bullet_list`、关键规范与风险警示 `callout`、长补充细节 `toggle`、
引用、Todo、程序代码 `code`、块级公式 `equation` 和固定宽度 `preformatted`；嵌套块由服务端分配稳定 Block ID。
单路由及多路由（按唯一 Chunk 归属或章节路径判定）下，服务端从 SourceChunk 确定性恢复源结构块与固定宽度布局片段；
程序代码与预格式文本都必须与一个精确 evidence 引文一致，最终固定宽度覆盖率继续压低 fidelity。
作者、编辑、贡献者、出版者或发布机构若只出现在文档头、署名、联系方式或
元数据中，规划与合并阶段都不为其生成独立页面；只有来源提供独立人物或机构
内容时才保留路由。Composer 调用 Citation 领域服务后再按稳定 ID 去重，同一段不可变
证据在重试、多窗口或多路由中只会建立一个 Citation 记录。

HTML 来源优先从 DOM 的 `main` 正文提取语义块，并排除导航、侧栏、页眉和页脚。
跨窗口合并会归并近义段落；单页面指令中的标题/内容块上限在最终合并计划上执行，
代表块按正向要求覆盖、排除项与引文直接支撑度选择，最终块对正向要求的覆盖率继续
约束 fidelity。未显式限制的现有页更新仍受相对当前页规模的扩张门禁，异常大更新停在
Plan 阶段而不会静默截断或进入 Proposal。
用户在要求中明确点名的函数/方法标识符必须全部出现在最终计划中。
Grounding 只评价正文块；标题不会抬高平均分，任一正文块低于直接支撑底线时整份计划
都不能通过质量门禁。

确定性合并后由 `source-import-plan-fidelity-v7` 按原始 Chunk 分窗比较完整页面计划，逐项检查定义、
约束、禁止事项、条件、例外、先后顺序、数量、互操作和安全要求。模型可返回带精确 Chunk
引文的遗漏块（支持 `paragraph`、`bullet_list`、`ordered_list`、`table` 与 `callout`）；模型只给 `chunk_id + quotation`，服务端重新定位并把修复插入已有路由和章节；不能借审计新建页面或猜测
章节，目标页面语言也不得用于翻译 evidence 引文。单个保真分窗经过三次纠正仍含坏修复时，
只丢弃无法核验的修复并撤销其覆盖率增益，已经独立核验的页面计划和同窗修复不会被连带丢弃；
仅 `complete/coverage` 元数据自相矛盾时也按同一原则保守归一化；
回退后的覆盖率仍必须通过质量门槛。最终 `quality_score` 由服务端按原文保真度 35%、证据支撑 25%、
文章结构 20%、去重精炼 10% 和路由置信度 10% 计算。保真度低于 0.70、证据或结构存在硬伤，
或综合分低于账号级阈值（默认 0.70）时，计划停在 Plan 阶段，不生成 Proposal；达到门槛才进入
匹配和审核。通过质量门禁且未经过安全复核的中间计划始终自动确认；安全复核后的重新规划仍需
发起者确认精确的 Plan 版本。计划确认本身不会自动批准或应用最终 Proposal；最终写入由治理策略控制。
所有保真修复都严格遵守不可变证据模型，无法定位的文本不会作为兜底正文写入页面。

Composer 把页面路由与 Entity/Claim 决策合成为一个以 Wiki 为目标的复合 Proposal。编译正文时，
服务端先将行内 `` `code` ``、`**加粗**` 与 `$公式$` 解析为原生 AST 行内节点（排除货币金额误判），
再联合同批路由页、已匹配实体的主绑定条目（`ResolveEntityArticles`）与同 Wiki 精确标题/页面别名（`ResolveTitle`），
按每页首次提及优先编织已解析的 `page_reference` 蓝链与 `entity_reference`（正文中提及但无新增写入需求的已有活跃实体同样支持只读引用），
并把携带 `asset_revision_id` 的来源图片按证据引用块、章节标题或导言段落位置编织为原生 `image` AST 块（更新页自动跳过当前文档已引用的同一 `AssetRevision`）；
标题证据继续保留在 Operation 上但不渲染多余的行内 Citation。创建页预分配 Page ID，同批页面之间既可在正文中直接互链，
未在正文中内链的同源关联页则确定性补入文末标准 H2 `参见`/`See also` 列表。更新页带规划时的 Revision 与每个 replace Block hash 基线，审核时
可按页面查看全部 Operation。Compose 前会再次对照 Current Revision/Block，规划后的
人工修改会让陈旧计划失败，不会生成覆盖新内容的 Proposal。Apply 再做跨页面
Revision/Block 与 Claim 冲突检测，并在单一事务中创建/更新
多个页面和知识对象；任一步失败整批回滚。成功响应返回全部 `revision_ids`，ChangeBatch
回滚仍按审计账本对整批追加补偿。

Composer 校验 Typed Block 时先读取 `type` 并直接分派到对应 Schema 子定义，不对大型
嵌套 Table 递归尝试完整 `oneOf`。空表格单元格表示为 `content: []`，不会生成因
`omitempty` 丢失 `text` 的非法 Text 节点。

文章结构由服务端统一收敛：正文 heading 归一为从 H2 开始且不跳级，删除
模型生成的 References/See also/Further reading/External links 等尾部样板；存在正文未覆盖的页面关联时
生成标准 H2 `参见`/`See also` 与 PageReference 列表。路由能唯一匹配主 Entity
时，Composer 同批写入 `set_page_entity_binding`，并在该主 Entity 存在本批待写或既有活跃 Claim 时于文首插入内置
`article-infobox` Component（按实体类型优先级排序展示属性）；更新页会复用现有标准章节与 Block ID，避免重复尾部和
空信息框。References 本身由已核验 Citation 的 Current Revision 投影生成，不复制模型
书目文本，也不把页面关联伪装成 Citation。

规划阶段还向模型提供当前 Wiki 中最多 100 个现有手动专题，附名称与已发布说明页的
有界摘要。create/update 路由可给出 `collections` 推荐：只能选择候选中的稳定 ID，
每项必须有理由、置信度与精确来源引文；服务端补齐名称、过滤未知目标和坏证据，
跨窗口按专题 ID 合并。规则/动态集合不接受推荐写入，link/ignore 不产生专题归属。
推荐与正文一同保存为不可变计划，在导入详情展示并随计划确认；最终 Proposal 仍须
人工审核。Composer 使用同批预分配 Page ID 编译 `add_collection_membership`，
Apply 在全部页面发布后绑定当前 Revision，通过 Collection 服务与页面/知识共享
原子 ChangeBatch。重复加入保留原成员，不记为本批次新增，因此补偿回滚不会移除
之前存在的归属。

## 安全边界

- URL 仅允许 HTTP(S) 80/443，逐次校验 DNS 与重定向；Dial 时再次拒绝内网、回环、
  link-local、CGNAT、benchmark 等地址，防 DNS rebinding。
- 原始资产和 Source 在解析前持久化；解析失败不丢失原始证据。
- Markdown/文本/HTML/PDF/图片/JSON/CSV 只产出稳定 Chunk、页码/章节/字符范围或图片区域，不执行
  来源内脚本或指令；Poppler 在只读、非 root、capabilities 全移除的
  Worker 容器内运行。
- 抽取结果先经权威 JSON Schema，再逐条核对 `source_version_id`、Chunk ID、原文引用和
  字符范围；检测到 Prompt Injection 或质量低于阈值即停止，不创建 Citation/Proposal。
- 实体歧义只进入人工 Review；不自动合并或创建重复实体。Claim 会区分新增、支持、
  矛盾、替代，并对人工验证 Claim 提升风险。
- Compose 后的 Operation 再经 Operation v1 Schema；Apply 仍需 M5 权限、审核、冲突和
  原子事务门禁。
- `error_json` 只保存阶段与稳定错误码，不保存来源全文、Prompt、密钥或供应商响应体；
  PDF/OCR 与抽取失败会区分组件缺失、页数或像素超限、未识别文本、供应商失败、超时、
  Schema 不合规和证据不合规。
