# MinerU 借鉴评估与实施方案

评估日期：2026-10-27。上游源码基线固定为 [`b7f3dd0c5f6e6d66a298239ffd02b328b873918e`](https://github.com/opendatalab/MinerU/tree/b7f3dd0c5f6e6d66a298239ffd02b328b873918e)，本仓库对比基线为 `a94043f`。

## 结论

吸收 MinerU“先判布局、再做局部内容识别”的分离式设计来改造解析层，同时保留 Anby 既有的领域服务、不可变证据、导入计划与人工审核架构。PDF、PNG、JPEG 的模型推理仍完全依赖账号配置的多模态 LLM；原生文本读取、图像裁剪、JSON 校验与证据匹配则采用确定性逻辑实现，不引入 embedding、向量数据库、独立 OCR / 布局 / 表格小模型，也不引入 MinerU 运行时依赖。

MinerU 聚焦于把文档转换成结构化文本，而 Anby 还需承担事实归属、来源证据、跨页面规划、并发修改与治理事务。上游方案并不具备替代这些领域边界的基础。

## 证据与对比

以下上游事实均依据固定版本的官方源码与文档核对，属于单一项目一手证据 `[SINGLE-SOURCE]`。论文验证了两阶段拆分的设计动机，但其专用微调模型的指标不能直接外推到通用 LLM，因此本文不对新方案的真实准确率或成本做提前结论。

| 比较维度 | MinerU 固定版本 | Anby 改造前 | 决策 |
|---|---|---|---|
| 布局与识别 | PDF 窗口区分版面布局、原生文本与局部视觉识别；高精度路径调用 `batch_two_step_extract` [1] | 每页缩成最长边 2000 px 图片，单次输出全部正文与视觉元素 | 由 LLM 先识别版面区域和阅读顺序，再逐区域识别内容 |
| 细小文字与密集表格 | 两阶段模型先在缩小页图定位，再在原始分辨率裁图上识别 [2] | 整页缩小后直接识别，局部细节丢失且无法恢复 | PDF 保留最长边 4000 px 渲染，布局图缩至 1600 px，局部识别使用高分辨率裁图 |
| 统一中间结果 | ModelJson → MiddleJson → 多种渲染输出，保留源页号与几何坐标 [3][4] | `ParseArtifact` / `SourceChunk` 已统一 `text` / `table` / `chart` / `figure` / `page` | 沿用现有产物结构，补充阅读顺序、两阶段 Prompt 标识与原图坐标 |
| 原生文字与视觉文字 | 原生 PDF 文字与视觉结构分开处理 [1] | 原生全文保持精确，但视觉文本直接丢弃 | 视觉区域文字仅在能逐字（或仅空白差异）匹配原生全文时回填；未覆盖的原文保留为补充片段 |
| 独立图片 | Flash / Basic / Standard 等档位可组合 OCR、小模型与 VLM [5] | 使用 Tesseract OCR，仅保留行级文字 | 独立图片与扫描 PDF 共用 LLM 布局定位与区域识别流程 |
| 大文档与故障 | 支持分窗、异步取消与资源回收 [1] | 页并发上限 3、单文档 500 页上限，Parse 原子失败并支持重试恢复点 | 维持页并发上限，页内区域串行处理，任一必需区域失败即判定整次解析失败 |
| 稳定定位 | 页、块与字符 cursor [6] | SourceVersion / Chunk UUID、页码、字符范围与图片区域 | 沿用稳定 UUID；阅读顺序以服务端数组下标为准，不信任模型生成的 ID |
| 文档后处理 | 确定性处理后可选 LLM 标题与跨页表格增强 [4] | 确定性计划合并与基于证据的 fidelity 审计 | 沿用现有合并与审计逻辑，不把跨页表格猜测写回不可变来源 |
| 依赖与许可 | 包含 DocVortex、ONNX、OCR、VLM 引擎，许可证附带额外条款 [5][7] | Go Worker + 私有 Semantic Kernel + Poppler | 仅借鉴设计思路，不复制源码、不引入依赖包 |

## 改造后流程

```mermaid
flowchart LR
    A[原始 PDF / PNG / JPEG] --> B[受控获取与文件归档]
    B --> C[原生 PDF 文本 / 原图]
    C --> D[LLM 全页布局]
    D --> E[按阅读顺序裁出区域]
    E --> F[LLM 局部文字与表格图表识别]
    C --> G[原生文字精确回填与遗漏保留]
    F --> G
    G --> H[不可变 ParseArtifact / SourceChunk]
    H --> I[Extraction]
    I --> J[ImportPlan 与保真审计]
    J --> K[Proposal]
    K --> L[人工审核与原子应用]
```

1. **布局契约**：新增 `document-page-layout-v1` Prompt，只输出 `kind` / `title` / `section_path` / `region`，数组顺序即阅读顺序。区域采用 0–1000 归一化坐标，必须落在页内，单页上限 200 个区域。布局阶段不承担长文本转写，也不让模型生成数据库 UUID 或字符范围。
2. **局部识别契约**：新增 `document-region-analysis-v1` Prompt，输入单张区域裁图与元素类型，仅输出文字、摘要、结构化数据、置信度与警告。不附带整页原生全文，避免相邻栏文字干扰转写并减少重复输入；原生字符校正交由服务端精确回填完成。页码、类型、坐标区域与阅读顺序均由 Worker 绑定，第二阶段无权改写。
3. **图像处理**：PDF 页面渲染最长边为 4000 px，布局请求缩至最长边 1600 px，局部识别最长边 2000 px；PNG / JPEG 保留原始像素坐标，布局与裁图分别缩放。输入先校验 4000 万像素上限，所有发往模型的图片均不超过 16 MiB，且不放大低分辨率原图。图像缓冲只在当前页处理期间驻留。
4. **原生文本保真**：用区域转写文字去匹配原生页文本，仅接受完全一致或仅有空白差异的匹配，并回填原始子串。重复出现的文本不猜测位置，保留原生补充片段。未被任何可信区域覆盖的原文继续落盘，避免因布局遗漏或转写误差丢失信息。含文本层的 PDF 中无法匹配的视觉正文不冒充原生文字；扫描页与独立图片的识别结果明确标记为视觉转写。
5. **产物标识与审计**：解析元数据同时记录布局与识别两个 Prompt 的实际版本，两者共同计入 parser fingerprint。单次解析不得混用不同 Provider、模型或 Prompt 版本。所有调用沿用 Gateway / Kernel 的 Schema 校验、重试与用量审计。
6. **兼容与交付**：新解析器版本只生成新的 SourceVersion，不改写历史产物；不修改数据库 Schema、OpenAPI、Typed Block AST 或发布事务。旧版整页分析契约保留用于现有模型连通性测试与历史定义；新契约纳入副本漂移门禁。Worker 镜像同步移除 Tesseract 依赖。

## 验收范围与限制

核心测试基于真实 Poppler 渲染 PDF，模型边界则以确定性测试响应校验布局解析、原图裁剪、阅读顺序、Unicode 原文回填、遗漏保留、越界拦截、Prompt 一致性与整次失败语义；独立图片走真实的解码、裁剪与编码链路。随后运行 Go、AI Kernel 测试与 `make check`。测试桩响应仅验证协议与编排逻辑，不代表真实识别准确率。

| 验证命令 | 最终结果 |
|---|---|
| `go test -count=1 ./internal/importer ./internal/ai ./cmd/api ./cmd/worker`（backend） | 通过，覆盖真实 Poppler 与图像编解码/裁剪 |
| `make test-ai` | 9 项通过（含历史遗留的 Starlette 弃用警告） |
| `make check` | Go 格式/vet、TS、ESLint、Go/Web 构建、契约、Web API 覆盖、迁移及部署静态检查全部通过 |
| Docker Compose / 镜像校验 | 本地 Docker 不可用，未执行 |
| `go test -count=1 ./...`（backend） | 解析与其他核心包通过；CLI 两个包因下文所述的既有测试漂移失败 |
| `git diff --check` | 通过 |

本次未涉及新模型训练或真实供应商识别基准测试。两阶段流程的调用次数为“每页 1 次布局 + 每个区域 1 次识别”，密集文档的请求数会有所上升，沿用账号超时、Gateway 限流与 `ImportJob` 总超时控制。复杂公式仍以可核验的文字或表格表达，跨页合并继续由 `ImportPlan` 负责。生产上线后，应使用同一账号模型对比双栏正文、密集表格、扫描件与图表的遗漏率、引用准确度、调用量及耗时；本地实施与验证不代表已完成线上部署或生产识别验收。

## 代码改动对应

| 文件 | 改动说明 |
|---|---|
| `backend/internal/importer/vision_regions.go` | 两阶段 LLM 编排、Schema 独立校验、原图裁剪、原文回填与图片 Adapter |
| `backend/internal/importer/pdf_vision.go` | 高分辨率页渲染、区域流程接入、原生余文保留与跨页模型/Prompt 一致性校验 |
| `backend/internal/importer/document_parser.go` | 图片路由，将两阶段标识写入解析元数据与 fingerprint |
| `backend/internal/importer/pdf_runtime.go` | 保留 PDF 子进程边界，移除原 `ocr.go` 中的 Tesseract 路径 |
| `backend/cmd/worker/import_runtime.go` | 注册布局与区域识别两个版本化 Prompt |
| `contracts/schemas/document-parsing/v1/` 与 importer 内嵌副本 | 新增布局与局部识别 JSON Schema 契约 |
| `scripts/check-contracts.sh`、`Dockerfile` | 新增 Schema 漂移门禁，移除镜像中的 OCR 依赖 |
| `backend/internal/importer/vision_regions_test.go`、`parser_test.go` | 真实渲染/裁剪、区域排序、原文保真与失败边界测试 |
| ADR-0023、当前实现状态、Importer / AI README、OutstandingIssues | 同步架构选型、现状与生产验收范围 |

全量 Go 回归检查发现已有的 CLI 测试漂移：`clicontract/contract_test.go`、`wikicli/all_operations_test.go` 与 `wikicli/app_test.go` 仍断言 167 个 operation（当前契约为 178 个），且授权状态测试的 Session 响应缺少当前 Schema 必填的 `wikis` 字段。本次变更未改动这些测试、CLI 实现或 OpenAPI，该历史漂移不影响新解析器的独立验证结论。

后续交接项：本次根 `Dockerfile` 改动已完成；后续由维护者跟进 `DOC-PARSE-ACCEPT`（真实供应商的解析质量与成本对比）和 `CLI-CONTRACT-TESTS`（同步 CLI 测试与最新契约）。

## 参考来源

1. [PDF 分窗与视觉编排源码](https://github.com/opendatalab/MinerU/blob/b7f3dd0c5f6e6d66a298239ffd02b328b873918e/mineru/backend/analysis/pdf/window.py)
2. [MinerU2.5 原论文：Two-Stage Parsing Strategy](https://arxiv.org/html/2509.22186v1#S3.SS2)
3. [输出格式与结果协议](https://github.com/opendatalab/MinerU/blob/b7f3dd0c5f6e6d66a298239ffd02b328b873918e/docs/zh/reference/output_files.md)
4. [确定性文档后处理](https://github.com/opendatalab/MinerU/blob/b7f3dd0c5f6e6d66a298239ffd02b328b873918e/mineru/backend/postprocess/document.py)、[LLM 标题与表格增强](https://github.com/opendatalab/MinerU/blob/b7f3dd0c5f6e6d66a298239ffd02b328b873918e/mineru/backend/postprocess/llm_aided.py)
5. [解析档位](https://github.com/opendatalab/MinerU/blob/b7f3dd0c5f6e6d66a298239ffd02b328b873918e/docs/zh/usage/tiers.md)、[运行依赖](https://github.com/opendatalab/MinerU/blob/b7f3dd0c5f6e6d66a298239ffd02b328b873918e/pyproject.toml)
6. [稳定内容定位](https://github.com/opendatalab/MinerU/blob/b7f3dd0c5f6e6d66a298239ffd02b328b873918e/mineru/doclib/locators.py)
7. [MinerU 许可协议](https://github.com/opendatalab/MinerU/blob/b7f3dd0c5f6e6d66a298239ffd02b328b873918e/LICENSE.md)
