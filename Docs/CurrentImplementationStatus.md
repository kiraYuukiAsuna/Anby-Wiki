# 当前实现状态

> 设计依据：[整体设计方案](WikiDesignOnePage.md)、[架构决策记录](adr/README.md)
> 遗留与待决事项：[待解决问题](OutstandingIssues.md)

更新于 2026-12-26。数据库目标版本为 **12**。升级前请阅读 [ADR-0028](adr/0028-current-contracts-and-outbox-leases.md) 和[部署步骤](../Deploy.md#升级到数据库版本-12)。

## 1. 系统组成与运行边界

Anby Wiki 是人工与 AI 协同维护的现代百科平台，采用模块化单体与异步投影分离架构：

| 组件 | 路径 | 当前职责 |
|---|---|---|
| Go HTTP API | `backend/cmd/api` | OAuth 2.0 授权服务器与 Bearer 鉴权、RBAC 与页面保护、领域服务装配、REST API、Yjs 协作 WebSocket、Prometheus `/metrics` |
| Go Worker | `backend/cmd/worker` | Outbox 消费、可重建投影构建、来源导入七阶段编排、中英异步翻译、外链巡检、Revision 冷归档、`:9091` 指标 |
| AI Kernel Sidecar | `services/ai-kernel` | Python 3.12 + FastAPI + Semantic Kernel 内网边界，执行多模态/结构化调用、Schema 纠正重试与 NDJSON 协议 v2 回执 |
| Next.js 16.4.6 Web | `apps/web` | 百科阅读与目录、Tiptap 块编辑器、知识图谱与证据浏览、导入与治理工作台、个人中心 `/account`、系统管理台 `/admin` |
| Agent & Human CLI | `backend/cmd/anby-wiki` | 单二进制双模式 CLI（Agent JSON envelope 模式与人类子命令/flag 模式），覆盖全部 OpenAPI HTTP 操作与协作 WebSocket |
| 运维与质量工具 | `backend/cmd/{migrate,doctor,perf,system-admin}` | 显式数据库迁移、默认只读的数据一致性巡检与可选过期凭据清理、隔离容量压测、系统管理员授权 |

核心架构不变量：

1. **权威写入唯一入口**：Page、Revision、Entity、Claim、Source、Citation、Asset、
   Collection、Component、Dataset、Proposal、Account 等权威状态只经
   `backend/internal/<domain>` 领域服务在事务内写入；API Handler、Worker、CLI 与
   投影 Builder 不直接拼写权威状态 SQL。
2. **版本与证据不可变**：`Revision`、`ContentSnapshot`、`AssetRevision`、
   `SourceVersion`、`SourceChunk` 与 `Citation` 一旦落库不可修改（数据库触发器
   强制拒绝 `UPDATE`/`DELETE`）；回滚与修订始终追加新版本或补偿记录。
3. **投影可丢弃可重建**：页面链接、目录锚点、预渲染 HTML、知识与证据反向引用、
   组件依赖、相关推荐与搜索文档均由 Outbox 事件驱动构建，记录 `source_revision_id`
   并受版本守卫保护，支持单页或全量重建。
4. **租户边界隔离**：所有 UUID 读取与写入接口均校验当前请求 Wiki 或页面级分享范围，
   防止跨 Wiki ID 枚举泄漏。

## 2. 契约、客户端与数据库演进

- **统一契约嵌入（`github.com/anby/wiki/contracts`）**：`contracts/embed.go` 在编译期
  直接嵌入权威 OpenAPI 3.1（`contracts/openapi/openapi.yaml`，采用原生 OpenAPI 3.1
  联合类型与 `anyOf` 表达可空字段）及 Typed Block AST、
  ProposalOperation、抽取候选、导入规划/保真审计、文档布局/区域解析等版本化 JSON Schema
  （`contracts/schemas/**`），作为 Go API、Worker 与 CLI 的单一事实源。成员管理统一使用
  `/api/v1/wiki/members*`，文档理解模型配置统一使用 `/api/v1/account/ai-config*`。
- **生成客户端**：`make gen-client` 从 `contracts/openapi/openapi.yaml` 生成
  `contracts/generated/typescript`；Web 统一经 `apps/web/lib/api.ts` 访问服务端，
  以 SWR 作为唯一服务端数据缓存，Zustand 仅保存本地交互状态。
- **连续编号数据库迁移**：`backend/migrations/` 由 `cmd/migrate`（golang-migrate v4）
  显式执行，进程启动不自动改库。`000001_initial_schema` 为冻结基线 Schema，
  增量迁移连续至 `000012`。其中 `000008` 和 `000009` 完成 OAuth 切换，`000010` 支持治理提案直连译文，
  `000011` 将十种数据集视图转换为原生类型，`000012` 给 Outbox 增加租约 ID。
  生产闸门要求 `MIGRATION_EXPECTED_VERSION=12`，且数据库无脏迁移。

## 3. 多租户 Wiki、页面核心与中英双语翻译

- **私人 Wiki 与协作共享**：每个本地账号注册时原子创建独立私人 Wiki 并成为其管理员。
  管理员可添加跨 Wiki 协作者（`editor`/`reviewer`/`applier`/`admin`），用户通过请求级
  上下文（前端 `localStorage` 与 `X-Wiki-ID` 请求头）切换当前 Wiki；协作 Wiki 自动收口
  非本人账户的管理与资产入口。单文档分享（`page_share` 及 `/share#token=...` 一次性或
  永久分享链接）支持在不授予整站成员身份的前提下按页授予 `viewer` 或 `editor` 权限。
- **页面生命周期与富块模型**：支持多命名空间、标题 NFC 规范化、页面别名、
  `PageRedirect`、带全局环检测的 `BlockRedirect`、`PageProtection`、游标历史、
  结构化 AST Diff、同哈希快照去重回滚，以及历史 `ContentSnapshot` 向 S3 兼容存储的
  定时冷归档与透明读取回源。
- **Typed Block AST v1 与直接编辑**：支持多级与可折叠标题、段落、有序/无序列表、
  Todo、Toggle、引用、Callout、语义表格、代码块、块级公式、预格式文本、面包屑、
  多列布局、页面按钮（通知、提案插入块、Webhook）、零权限沙盒 HTML iframe、动态组件、媒体块
  （`image`/`video`/`audio`/`file`/`pdf`）、冻结元数据的 `bookmark`/`link_preview`
  及白名单交互式 `embed`（YouTube/Vimeo/Figma）；行内支持富文本标记、颜色、代码、
  公式、`page_reference`、`entity_reference`、`claim_reference`、`citation_reference`
  与 Mention。客户端 Tiptap 编辑器支持全部自定义块与行内原子节点原地编辑并双向映射
  AST v1；服务端 `render`（`RendererVersion` v13）输出严格转义 HTML，支持按章节懒加载
  与全文稳定 Citation 编号。
- **中英页面版本与自动翻译（`zh-Hans` / `en`）**：个人中心保存账户默认阅读语言，
  未指定语言时优先打开可读的目标语言版本。中英版本各自持有独立 `Page`/`Revision`，
  经 `page_translation` 双向关联并在译文首版记录源 Revision。导入提案发布页面时
  同事务写入 `page.translation_requested` Outbox 事件触发后台翻译，阅读页亦提供中英
  切换、手动发起翻译与失败重试入口。翻译仅替换 AST 文本槽位（含公式说明、按钮文案及
  HTML 块文本 token），保留 Block ID、结构层级、代码、公式表达式、媒体资源与各类引用；
  源批次补偿回滚同事务取消未发布的在途翻译任务。同时支持经 `ProposalOperation` v1 的
  `link_page_translation`（ADR-0027）在治理提案内原子关联同 Wiki 已发布的中英页面并可整批回滚。

## 4. 实时与离线协作编辑

- **Yjs WorkingDocument**：`/api/v1/pages/{id}/collaboration` WebSocket 会话维护页面级
  Yjs CRDT 工作文档，浏览器端先经 `POST /api/v1/pages/{id}/collaboration/tickets` 申请
  30 秒一次性 Ticket 建连，CLI 直接使用 `Authorization: Bearer` 握手；增量 update 经幂等
  `update_id` 落库 PostgreSQL 并分配递增 sequence，达到阈值自动生成压缩 snapshot。
- **离线恢复与多实例广播**：浏览器端通过 IndexedDB 按账号与页面持久化未确认更新，
  Presence 心跳在无选区时携带空对象，有选区时携带 v1 的 `anchor` 和 `head`。
  断网或重启后幂等重放；权限失效或页面受保护时立即终止连接与重连队列。Redis Pub/Sub
  按数据库编号隔离跨 API 副本实时广播 update、快照事件及带用户名与字符光标的 Presence。
- **受控发布与客户端辅助合并**：普通发布与客户端辅助 AI Proposal 合并均校验
  WorkingDocument sequence CAS，防止覆盖并发协作输入。

## 5. 知识图谱、证据链与结构化内容

- **实体与跨页链接（Entity）**：内置 10 类固定 `EntityType`（人物、角色、组织、软件、
  产品、事件、概念、作品、地点等），支持多语言主/副标签、规范化别名、实体简介、
  `PageEntityBinding`（`primary`/`mentioned`）、显式合并与回滚及跨 Wiki 联邦身份映射。
  正文 `entity_reference` 在阅读时按主实体绑定解析至对应百科条目（多条目供读者选择）。
- **结构化事实（Claim）与 26 项内置属性**：内置 26 项百科属性种子，覆盖分类与层级
  （`instance_of`、`part_of` 等）、作品与规范（`issued_by`、`document_identifier`、
  `document_category`、`document_status`、`updates`、`obsoletes`）以及人物、组织、
  软件、事件与概念属性（`affiliated_with`、`founder`、`creator`、`inception_date`、
  `role_or_occupation`、`programming_language`、`license`、`version`、`platform`、
  `depends_on`、`participant`、`official_url` 等）。Claim 值支持 `string`、`number`、
  `date`、`entity`、`coordinate`、`composite` 并按 JSON Schema 2020-12 校验，禁止自指
  关系（`subject != target`），正交维护业务状态与验证状态，经 `SupersedeClaim` 保留演进链。
- **证据、媒体与外链健康（Evidence & LinkHealth）**：`Asset` 按 SHA-256 内容寻址存入
  私有 S3 存储并按 `AssetRevision` 引用；`Source`/`SourceVersion`/`SourceChunk` 固化
  原始资产、解析指纹与类型化分片；`Citation` 强制核验 `quotation` 为目标 Chunk 精确
  子串并按证据身份幂等复用。`ExternalResource` 规范化 URL，由 Worker `linkhealth` 在
  严格 DNS/Dial SSRF 防护下轮询可达性，并在检测到稳定重定向或 canonical 变更时提交
  低风险改向 Proposal。
- **组件、专题集合与数据集（Component / Collection / Dataset）**：
  - **Component**：版本化受信任组件注册表，内置 `article-infobox` 按实体类型优先级排列
    属性、聚合多值 Claim、支持语言回退与实体条目跳转，并在 `claim.changed` 事件下自动
    重建依赖页渲染投影；工作台 `/components` 支持组件浏览与表单定制。
  - **Collection**：支持手动排序集合（`manual`）、基于实体类型/属性规则物化的集合（`rule`）以及基于受限查询语言 `DynamicQuery` v1 实时求值的动态集合（`dynamic`），提供 `/collections` 工作台与页面反向归属查询。
  - **Dataset**：后端领域服务与契约完整维护 `Dataset`、`DatasetRecord` 及 10 类
    `DatasetView`（`table`、`cards`、`chart`、`board`、`timeline`、`calendar`、
    `list`、`gallery`、`form`、`dashboard`）。API 和 CLI 直接使用 `view_type`，配置中的
    排序和分组分别使用 `sorts`、`groups` 数组。Web 已移除数据集和表单工作台及其跳转入口。

## 6. AI 来源导入流水线

导入器按 `获取 → 解析 → 抽取 → 规划 → 匹配与冲突分类 → 复合 Proposal → 治理审核`
七阶段异步执行，同时提供无需模型配置的 `source_only` 纯来源归档模式（支持 Markdown、
HTML、纯文本、JSON、CSV）：

- **受控输入与恢复点**：支持 SSRF 防护公网 HTTP(S) URL 抓取与最高 300 MiB 流式
  multipart 上传，覆盖 Markdown、HTML、纯文本、JSON、CSV、PDF、PNG 与 JPEG。解析完成
  后同事务固化 `SourceVersion` 恢复点，失败重试自动跳过获取与安全扫描；超期中断的
  Worker 运行自动标记 `worker_interrupted` 并重新排队。任务完成时校验 Job、Run 和运行状态。
  AI 任务按 Wiki 加载模型和输入预算，跳过不可用的 Wiki，纯来源任务可独立领取。
- **Poppler + AI Kernel 多模态视觉解析与来源图片资产化**：文本类来源执行确定性结构化解析（DOM 主正文与
  `<figure>`/`<img>` 图片提取、Markdown 结构与独立图片语法保留、256 KiB 元数据推导）。PDF（上限 500 页）由最小化环境受限
  子进程调用 Poppler（`pdfinfo`/`pdftotext`/`pdftoppm -png`）提取原生文本并由 Go 编码页图 JPEG（生产 Worker 使用盘载 `TMPDIR`），还原
  每页 `/Rotate` 方向与外缘空白；PDF 与 PNG/JPEG（上限 4000 万像素）共用账号配置的多模态
  模型执行两阶段视觉解析——先由 `document-page-layout-v2` 识别有序版面区域，再按带安全
  边距的原图裁图由 `document-region-analysis-v2` 识别正文、表格、图表与图片，原生 PDF
  文本仅在精确或纯空白等价匹配时回填。解析阶段将 PDF/多图来源中的 `figure`/`chart` 裁图、单图来源的无损原图
  以及 HTML/Markdown 中的 `data:image/*` 与受 SSRF/尺寸/签名校验保护的 `http(s)` 图片（单次上限 12 张、单张上限 16 MiB、最小边长 32px）
  经 `evidence` 服务固化为不可变 `AssetRevision`，并在对应 `SourceChunk` 记录资产引用与题注。
- **窗口化事实抽取与注入复核**：`source-extraction-v11` 按模型上下文预算并行分批抽取
  26 项属性词表内的 Entity/Claim 候选、来源支撑简介与括号内中英/缩写别名，支持单长分片
  语义二分重试与精确引文定位纠偏。明确控制指令注入直接拒绝；模型标记的疑似注入进入
  `action_required`，由具备权限的真人发起者经 `reviewImportSafety` 审计复核。
- **多路由规划、保真审计与图文内链编织**：`source-import-plan-v15` 结合既有页面与实体召回
  生成 `create`/`update`/`link`/`ignore` 多路由计划、结构化块及手动专题推荐；再由
  `source-import-plan-fidelity-v7` 对照原始 Chunk 分窗做遗漏审计与证据化章节修复，
  服务端按原文保真度、证据支撑、文章结构、去重精炼与路由置信度五维计算质量门禁
  （默认阈值 `0.70`）。Compose 阶段编译行内格式，按证据引用块、章节标题或导言位置将来源图片编织为原生
  `image` AST 块（更新页对已存在 `AssetRevision` 自动去重），联合同批路由页、匹配实体主条目与同
  Wiki 标题/别名编织首次提及 `page_reference` 蓝链与 `entity_reference`，为具备有效
  Claim 的主实体插入 `article-infobox`，补齐文末标准 `参见` / `See also`，合成为单一
  Wiki 级复合 `Proposal`。
- **模型配置与逐次物理审计**：个人中心 `/account` 按账户加密保存文档理解模型配置，
  提供文本与视觉连通性探针（`ai-config-extraction-probe-v1`、`ai-config-vision-probe-v1`）；
  AI Kernel 协议 v2 按每次实际供应商请求记录 `ai_request_usage`，在导入详情展示诊断与 Token 用量。

## 7. 治理、投影检索与平台安全运维

- **Proposal 治理与 AI Trust**：`ProposalOperation` v1 覆盖 25 类页面补丁、新页创建、
  实体/事实变更、页面主实体绑定、双语译文页面关联与专题成员写入。`ConflictService` 检测跨页 Revision/Block
  哈希、Claim 状态与标题/实体身份冲突；`ApplyService` 在单事务内通过 `ChangeBatch` 原子
  写入并记录审计与 Outbox；`RollbackService` 按账本整批补偿回滚。`/governance/ai-trust`
  管理 `ai`/`import` 机器 Actor、抽样复核比例，以及仅对导入提案自动批准应用的
  `full_access` 信任策略。
- **Outbox 领取与重试**：领取事务提交后再执行处理器。每批领取分配新的 `lease_id`，
  续租、成功和失败回写必须匹配事件 ID 与当前租约。重领与死信重放保留原事件 ID，处理器仍须幂等。
- **可重建投影与 Meilisearch 混合检索**：Worker 维护 `page_links`、`document_outline`、
  `rendered_page`、`rendered_sections`、`external_links`、`entity_mentions`、`claim_usage`、`citation_usage`、
  `related_pages`、`component_dependency` 与 `search`（表 `search_document`）十一类投影。搜索查询严格校验
  Wiki 隔离并在分页前按当前身份可读页面集合（含页面分享范围）过滤（Meilisearch 启用 `page_id` 过滤属性）。生产启用
  Meilisearch，支持关键词、构面过滤、纯文本标记高亮及基于本地 HuggingFace 或 OpenAI
  embedder 的语义/混合检索；PostgreSQL FTS 作为 staging 与本地开发后端。
- **Web 信息架构**：纯客户端 Bearer 桌面优先百科 Shell（无认证 Cookie）提供
  `/wiki/[...title]` 与 `/pages/[id]` 阅读、编辑、历史、Diff 与分享；`/explore` 搜索与
  `/explore/graph` 图谱工作台；`/entities`、`/concepts/[id]`、`/claims/[id]`、
  `/citations/[id]`、`/sources`、`/assets`、`/components`、`/collections`；`/imports`
  队列与详情；`/governance` 提案、审核、待应用批次、审计、保护、AI Trust、事实一致性与
  归档；`/oauth/authorize` OAuth 2.0 授权确认页、`/account` 个人中心、`/settings/cli`
  CLI 授权与下载，以及 `/admin` 系统管理台。
- **OAuth 2.0 授权服务器、账号安全与部署灾备**：
  - 全站统一基于标准 OAuth 2.0（ADR-0026）：暴露 `/.well-known/oauth-authorization-server`
    与 `/.well-known/jwks.json` 发现端点、`/oauth/authorize`（Authorization Code + PKCE
    S256 + 授权确认 UI）、`/oauth/token`、`/oauth/revoke`、`/oauth/introspect`；Access
    Token 为 ES256（ECDSA P-256）签名的 `at+jwt` 并经服务端数据库实时核验撤销、MFA 与
    角色权限，Refresh Token 为高熵不透明令牌并执行严格轮换与重放全族吊销；内置第一方客户端
    `anby-web` 与 `anby-cli`，并支持第三方 `public`/`confidential` 客户端注册。
  - Web 端对同一刷新令牌合并并发请求。退出或切换账号后，旧刷新结果不能覆盖当前登录。
  - 本地账号采用 Argon2id 密码哈希，支持 RFC 6238 TOTP MFA（防时间步重放、5 分钟登录
    challenge）、10 个一次性恢复码、URL fragment 令牌邮箱验证/变更与保留 MFA 要求的密码
    恢复、活跃 OAuth 授权设备管理，以及连续 5 次重认证失败后的 10 分钟安全冷却；敏感变更
    同步吊销旧浏览器与第三方/CLI 的 OAuth 授权及待兑换授权码。
  - 独立 `local_account.system_admin` 管理台（`/admin`）在线管理公开注册开关、OAuth 2.0
    令牌有效期（Access Token 默认 8 小时、Refresh Token 默认 7 天，持久化于
    `system_runtime_config`）、第三方 OAuth 客户端 CRUD 与密钥轮换、TLS/STARTTLS SMTP
    配置与测试投递、全站安全概况及分页审计（初始 `admin` 权限受不可撤销保护）。
  - Go API 使用标准库 `http.CrossOriginProtection` 校验浏览器写请求来源；Redis 固定窗口
    分认证、上传、常规三桶限流，客户端 IP 默认取直连对端，仅在直连对端精确匹配
    `TRUSTED_PROXY_IPS` 时从右往左选取 `X-Forwarded-For` 中首个非可信地址。
  - 全链路输出无敏感高基数标签的 Prometheus 指标与可选 OTLP Trace；生产在部署机本地构建
    六个非 root 只读根文件系统 OCI 镜像，串联宿主机 Nginx/Certbot HTTPS、迁移闸门与
    `cmd/doctor` 巡检，并配套独立静默窗口 PostgreSQL 与对象存储备份恢复演练脚本。
