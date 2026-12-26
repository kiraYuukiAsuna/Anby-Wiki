# ADR-0021：Semantic Kernel Sidecar 与账号级文档理解模型配置

- 状态：已接受（配置入口收敛至个人中心，旧 `/admin/ai` 路由已按 ADR-0028 下线）
- 日期：2026-08-11

## 背景

此前来源抽取由 Go Worker 直接调用 OpenAI-compatible 或 DeepSeek HTTP API，供应商、接口地址、模型名称与 API Key 均通过 Worker 环境变量注入。线上运行中暴露出较多超时与结构化输出异常（bad case），且每次调整模型配置都必须修改部署环境并重启甚至重建 Worker。

Microsoft Semantic Kernel 官方仅支持 Python、.NET 与 Java，不提供 Go SDK；若将整条导入流水线直接迁往 Python，则会破坏既有的 Go 领域服务、Prompt Registry、用量审计与数据库事务边界。

## 决策

1. **引入无状态 Python Semantic Kernel Sidecar**：仅负责模型调用、有限重试、JSON 解析与输出 Schema 预校验，不接触数据库、对象存储或用户会话。Sidecar 基于 Semantic Kernel 的 `ChatCompletionClientBase`、`ChatHistory` 及执行设置实现精简的 OpenAI-compatible Connector，不安装未使用的 Azure、Realtime/WebRTC 等可选连接器依赖。
2. **守住 Go 领域边界**：Go Worker 继续全权掌握 ImportJob 编排、Prompt Registry、最终 Schema 与逐字证据校验、用量账本、Proposal 合成以及所有权威写入；Sidecar 无权发布 Revision 或写入 Knowledge。
3. **版本化内网协议**：Go 与 Sidecar 之间采用版本化内网 JSON 协议及共享令牌通信。每次调用由 Go 短暂下发解密后的 Provider 配置；Sidecar 不持久化任何配置，也绝不记录 Prompt、来源正文、模型响应或密钥。
4. **账号级可视化配置**：Provider、Base URL、模型、响应格式、模型最大输入 Token、来源 Chunk 字符数、超时、尝试次数及 API Key 统一在个人中心 `/account#document-understanding-model` 管理（API 路径 `/api/v1/account/ai-config*`）。配置归属当前账号的私人 Wiki，以版本化结构存入 `wiki_site.settings_json.ai_runtime`；API Key 经 AES-256-GCM 加密保存，读取接口仅返回是否已配置。
5. **精简环境变量**：部署环境仅保留基础设施级配置——`AI_CONFIG_MASTER_KEY`、`AI_KERNEL_INTERNAL_TOKEN` 以及内网 `AI_KERNEL_URL`，前两项继续由仓库外 `0600` 权限的环境文件提供。
6. **配置不可用时的调度行为**：当配置缺失、被禁用或密文无法解密时，Worker 不领取该 Wiki 的新任务，已排队任务保持 `queued`；待配置恢复并启用后自动继续消费。
7. **Token 预算与自适应二分**：Worker 将最大输入 Token 视为模型能力先验，在预留 Prompt 与 Schema 空间后按 Token 预算分批抽取，并施加独立的输出安全批量上限；来源解析沿用配置的 Chunk 字符上限（默认 32000）。若输出仍发生截断，仅对对应临时模型窗口执行二分重试，最终由 Go 领域服务完成跨批候选去重、ID 重建、逐字证据核验以及向不可变 SourceChunk 的回映射。

## 影响

- 各私人 Wiki 的管理员无需重新部署服务即可随时切换文档理解模型与运行参数，密钥既不通过读取接口泄露，也不跨 Wiki 复用。
- Semantic Kernel 侧的结构化纠错重试能明显降低常见 bad case，但无法替代 Go 侧的最终契约与证据门禁；供应商输出质量仍须依靠固定样本持续评估。
- 生产拓扑新增一个运行于私有网络、只读根文件系统且非 root 的 Python 容器，以及独立的依赖锁定清单。
- `AI_CONFIG_MASTER_KEY` 必须妥善备份并保持稳定；一旦丢失或误轮换，已保存的 Provider 密钥将无法解密，需由用户重新配置。
- Semantic Kernel 1.x 的后续演进通过内部 v1 协议隔离，未来升级或更换其他 Agent Runtime 均不得破坏 Go 领域边界。

## 取代范围

- 取代 ADR-0017 中「将 `AI_API_KEY` 写入部署环境并注入 Worker」的部分。
- 不改变 ADR-0017 对数据库、对象存储、搜索引擎及基础设施主密钥的环境文件保护要求。
