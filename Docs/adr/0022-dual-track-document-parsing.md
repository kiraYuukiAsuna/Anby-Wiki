# ADR-0022：复杂文档采用文本与视觉双轨解析

- 状态：已接受
- 日期：2026-10-10

## 背景

原导入解析器以 `pdftotext` 为主，缺失文本层时回退至 Tesseract OCR。这套方案虽能保留页码与 OCR 区域，但面对复杂 PDF 中的多栏排版、表格、图表与图片语义时，往往退化为扁平文本甚至直接丢信息，导致 ImportPlan 难以可靠引用图表数据，也无法区分原生文本、表格与视觉转写。

## 决策

1. **Adapter 分轨路由**：将 `Parser` 改造为 Adapter 路由——HTML、纯文本、JSON、CSV 与独立图片继续走确定性轨道，PDF 走「原生文本 + 逐页视觉分析」双轨。
2. **PDF 双轨提取**：每页 PDF 由 Poppler 同步提取原生文本并渲染 JPEG。私网 AI Kernel 调用用户配置的多模态模型，严格按权威 JSON Schema 输出 `text` / `table` / `chart` / `figure` 元素、层级路径、归一化区域、结构化数据、置信度与警告。
3. **文本层优先原则**：带原生文本层的页面直接基于原生文本生成 `page` Chunk，视觉输出仅补充表格、图表与图片；缺乏可靠文本层的扫描页则采用视觉转写。两轨产出统一写入不可变 `SourceChunk`。
4. **可审计解析身份**：`SourceVersion` 固化 `parse_track`、Adapter 名称与版本、MIME、Provider、Prompt 版本、模型标识及解析警告；以 `(source, content_hash, parser_fingerprint)` 作为解析制品身份，确保解析器、Prompt、模型或 Chunk 上限调整后，同一原文件可生成独立的新版本。
5. **结构化分片与完整 Manifest**：`SourceChunk` 固化 `chunk_type`、定位信息、可核验 `text_content` 与类型化 `content_json`；完整解析 manifest 另存对象存储，由 `source_version.extracted_asset_id` 指向。
6. **复用统一 AI 治理边界**：所有视觉调用复用 AI Gateway、Prompt Registry、Schema 双重校验、重试、并发控制与 `ai_request_usage` 审计；Provider 密钥绝不进入 ImportJob、日志或解析制品。
7. **容量上限与原子失败**：文件上传上限提升至 300 MiB，单份 PDF 上限 500 页，逐页视觉分析并发度为 3。只要任一页面解析失败，整个 Parse 阶段立即失败，绝不静默产出残缺的 `SourceVersion`。

## 后果

- 表格、图表与图片正式成为可定位、可审计、可进入 Extraction 与 ImportPlan 的结构化来源证据。
- 文本型 PDF 保留原生逐字引用能力，不受视觉模型改写影响。
- PDF 解析依赖支持图片输入与结构化 JSON 输出的多模态模型，调用成本与耗时显著高于纯文本解析；个人中心的文档理解模型连接测试同步覆盖文本与图片输入。
- 本次变更不兼容旧版 `SourceVersion`/`SourceChunk` Schema。预发布环境必须基于更新后的 `000001_initial_schema` 重建数据库，不可将旧解析记录直接当作新契约数据使用。
