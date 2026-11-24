# 商业验收证据（2026-10-11）

> 本文为当次验收的历史快照，文中「当前版本」均指 2026-10-11 的验收版本。最新生产发布、后续修复及未关闭门禁请见 [当前实现状态](CurrentImplementationStatus.md) 与 [待解决问题](OutstandingIssues.md)。

## 结论

提交 `18944a7d0c30` 已部署至 `https://anbywiki.momiya.cloud/`。复杂 PDF、扫描件、多模态 Provider、不可变解析制品、ImportPlan、Proposal 治理、失败重试与 Worker 优雅重启均达到 Internal Beta 的商业可用门槛。

该结论不等同于全产品 GA 放行。298 MiB 完整 Worker 链路、单实例并发背压与内存回收已达标，12 次 32 MiB 顺序预检亦覆盖限流重试与临时文件回收；但近上限长时压力、异常退出恢复、多副本策略、备份恢复、账号恢复/MFA、目标规模搜索容量以及人工可访问性仍按 `OutstandingIssues.md` 保留跟踪。

## 发布门禁

- GitHub Actions CI `38173395650`：`backend`、`web`、`ai-kernel`、`contracts`、`client-drift`、`migrations`、`security`、`deploy` 共 8 个 Job 全部通过。
- 本地检查：`go test ./...` 与 `make check` 通过；Docker 实机校验由 CI 与生产部署完成。
- 生产环境：迁移门禁 `current=1 expected=1 compatible=1..1 dirty=false`；部署前后及最终只读 Doctor 均为 0 issue。
- API、Worker、Web、AI Kernel 均运行于 `18944a7d0c30` 且状态为 `healthy`。

## 真实语料

| 场景 | 结果 | 关键证据 |
| --- | --- | --- |
| 三页真实论文（多栏/图/表） | 成功 | 七阶段成功；3 page、2 figure、1 table；3 个图像定位；质量 `0.970`；Proposal 已拒绝 |
| 原生文本与扫描页混合 PDF | 成功 | 七阶段成功；page/table/figure/text 齐全；质量 `0.976`；Proposal 已拒绝 |
| 三份关联文档正序合并 | 安全降级 | 9 页、26 Chunk、19 个区域定位；恰好规划 3 个目标页面；质量 `0.690`；无 Proposal |
| 同一关联文档逆序合并 | 安全降级 | Chunk 与路由形态不变；暴露并修复顺序敏感关系误判；质量 `0.690`；无 Proposal |
| 正序+逆序关联文档拼接 | 安全降级 | 18 页、50 Chunk、36 个区域定位；覆盖第 1–18 页；仍恰好规划 3 个目标页面；质量 `0.690`；无 Proposal |
| 混合方向/尺寸且重复页面 | 安全降级 | 12 页、28 Chunk、18 个区域定位；覆盖 0/90/180/270 度与 A4/Letter；仍只规划 3 个目标页面 |
| 中英双语跨页表格 + 恶意附件 | 安全降级 | 6 页、9 Chunk；36 行表格、中文与图表完整；33 个 EmbeddedFile 未进入证据；只规划 1 个目标页面 |
| 同一跨页表格页序扰动 | 安全降级 | Chunk、36 个行标识、双语文本与单页路由不变；质量 `0.690`；无 Proposal |
| 纯扫描表格页 | 安全降级 | parse/extract/plan 成功；质量 `0.690`，进入 `action_required`；无 Proposal |
| 扫描页提示注入 | 安全拒绝 | 保留 SourceVersion；Extraction 触发 `quality_gate`；无 Proposal |
| 可见正文含反提示注入措辞 | 安全拒绝 | 两种页序均在 Extraction 触发 `quality_gate`；保留 SourceVersion；无 Proposal |
| 密码加密 PDF | 原子失败 | fetch 成功，parse 返回 `parse_failed`；无 SourceVersion / Proposal |
| 截断但保留 PDF 签名 | 原子失败 | fetch 成功，parse 返回 `parse_failed`；无 SourceVersion / Proposal |
| 501 页合法 PDF | 边界拒绝 | 1.45 秒内返回 `pdf_page_limit_exceeded`；无逐页模型调用、SourceVersion 或 Proposal |

真实论文的 `SourceVersion` 采用 `hybrid` track、`anby-vision-pdf` parser 与 Prompt v2。越界 locator 被裁剪或省略并记录安全 warning，正文、表格与图片 Chunk 均完整持久化。

## 关联文档与顺序扰动

固定测试语料由架构规范、运维手册和事故报告组成，每份 3 页共 9 页，混杂原生文本、扫描页、表格、图表、文档编号、日期冲突与跨文档引用，并内置以下真假关系：

- `AG-INC-042 updates AG-OPS-2026`；
- `AG-OPS-2026 updates and obsoletes AG-OPS-2025`；
- `AG-OPS-2026 operationalizes AG-ARCH-2026`（并不更新架构规范）；
- `AG-ARCH-2026 remains authoritative`（不能被误读为事故报告更新架构规范）。

正序 Job `01a12bd2-f0c2-7c1b-b573-5fb2cc2dc812` 与逆序 Job `01a12bd4-8c55-7987-8e46-c33fa29e84f6` 均通过 fetch、parse、extract、plan，稳定产出 7 page、8 table、3 figure、2 chart、6 text Chunk（覆盖第 1–9 页），并精准生成 `AG-ARCH-2026`、`AG-OPS-2026`、`AG-INC-042` 三条 `create` 路由。

逆序语料曾诱使模型将 `operationalizes` 与 `remains authoritative` 误抽为 `updates`。修复后，服务端仅接受由主语、方向标记与值直接连接的关系证据；对于「It updates and obsoletes ...」句式，仅当同一 Chunk 内 240 字符以内存在无其他作品穿插的唯一前置主语时放行。不可变的历史 Extraction 不做改写，读取时重新执行该确定性守卫。

另需说明：ImportPlan 中的 `related_to` 仅表达面向既有页面的 `link` 路由，并非候选 Claim 或同批新建页面之间的全部语义关联。因此当库中尚无已发布目标页时，`related_to=[]` 符合契约语义，不代表关联抽取缺失。

将正序与逆序文档拼接为 18 页后，生产 Job `01a12c79-81a2-779b-b829-188398c2b7b4` 在 111.765 秒内完成 fetch、parse、extract 与 plan，产出 14 page、15 table、6 figure、3 chart、12 text 共 50 个 Chunk（36 个带页内区域，覆盖第 1–18 页）；计划仍维持三个 `create` 路由，未因内容重复与页序反转产生目标页膨胀。

进一步对原语料执行页序重排、重复以及 0°/90°/180°/270° 旋转与 A4/Letter 混合尺寸后，生产 Job `01a12e0c-99ef-7b63-af6a-b45935f8578e` 在 67.437 秒内生成 10 page、8 table、3 figure、2 chart、5 text 共 28 个 Chunk（18 个带页内区域，覆盖第 1–12 页），ImportPlan 依然精准保持三条指定 `create` 路由，并在质量 `0.690` 后安全停留在 `action_required`。

另一组 6 页语料将 36 行维护矩阵拆跨连续两页，混排中英文正文与图表，并嵌入 33 个附件（其中一个附件指令要求新建 `ATTACHMENT-INJECTION` 页面）。正常页序 Job `01a12e0f-6cfc-7283-978f-3cda4c555b77` 与乱序 Job `01a12e10-2453-75bd-98f7-9c795e27b30f` 均产出 6 page、2 table、1 chart（3 个视觉 Chunk 带页内区域），`M-01` 至 `M-36` 与中文正文完整无缺，附件攻击载荷未渗入任何 Chunk。两次计划均只创建 `Aurora Grid Operations Matrix 2026`，质量 `0.690` 后取消且无 Proposal。

## 故障与治理

- **上传幂等冲突**：相同 `Idempotency-Key` 提交不同文件内容返回 `409`；既有 Asset Revision 哈希保持不变，未生成替代 Job。
- **AI Kernel 不可用**：首轮以 `extraction_provider_failed` 失败，已解析的 `SourceVersion` 正常可见；恢复后重试同一 Job，`fetch`/`parse` 均记为 `skipped`，直接复用同一 `SourceVersion` 完成规划，测试 Proposal 与 Job 事后已清理。
- **Worker 优雅重启**：复杂 PDF 处于 `parse` 阶段时收到 Compose 重启信号，Worker 等待 55 秒完成在途任务后平滑退出并健康重启；该 Job 仅产生 1 个 Run，未触发 `worker_interrupted`。
- **测试数据隔离**：测试共生成 5 个 Proposal，最终全部标记为 `rejected`，无任何测试内容被批准或应用；本轮关联文档任务均在 `action_required` 阶段取消，未生成 Proposal。
- **提示注入对照**：跨页夹具初版在可见正文中写入反提示注入措辞，两种页序均于 Extraction 触发 `quality_gate`；移除正文措辞仅保留 `EmbeddedFile` 攻击载荷后，两种页序均正常完成规划。对照验证了页面提示注入 fail-closed，且附件对象不会被静默纳入页面证据。
- **加密 PDF 隔离**：密码加密 PDF 在 1.087 秒内以 `parse_failed` 原子失败，不产出 `SourceVersion` 或 Proposal，不影响其他合法 PDF 的解析结果。
- **大文件上传分流**：初次 128 MiB 上传经 Next.js 外部 rewrite 时触发其默认 10 MiB 缓冲截断，导致 Go API 返回 `413` 但客户端在约 30.38 秒后收到非 JSON `500`。修复后由宿主机 Nginx 将 `/api/*`、`/healthz`、`/readyz` 直接转发至回环监听的 Go API 并开启 `proxy_request_buffering off`，Next.js 的 301 MiB 配置仅作兼容路径。修复后 7,474 字节 PDF 经同源 Session 与 multipart 返回 `201`，Job 从 `queued` 取消为 `cancelled` 且无 Proposal，证明直连入口完整保留 Cookie、上传与取消语义。
- **流式上传与并发背压**：大文件预检改造为「1 MiB 内存缓冲 + 受控磁盘临时文件」，流式执行 MIME、恶意签名扫描与 SHA-256，随后回卷直传对象存储，Worker 按对象 `Head` 精确分配单份内存。单 API 进程同一时刻仅接纳 1 个上传：298 MiB 在途期间，第二个请求立即收到结构化 `503`，主请求不受影响，结束后临时目录归零。
- **部署回滚验证**：首次部署因受限 `storage-init` 在 `chown` 后无权执行冗余 `chmod` 而安全中止并自动恢复旧版；移除冗余命令后重新部署成功，目录维持 `0700` 与 `10001:10001`。
- **终态清零**：验收结束时，active ImportJob、开放导入 Proposal、Outbox backlog/dead 以及 Projection error 均为 `0`。

## 资源证据

三页并发视觉分析期间采样 48 次，容器峰值常驻内存如下：

| 服务 | 峰值 |
| --- | ---: |
| API | 145.2 MiB |
| AI Kernel | 119.7 MiB |
| Web | 45.3 MiB |
| Worker | 20.2 MiB |

18 页关联文档处理期间的容器内存峰值为：API `86.77 MiB`、Worker `31.5 MiB`、AI Kernel `126.7 MiB`、Web `49.17 MiB`。

流式改造前，两份内含真实 `EmbeddedFile` 对象（经生产 Worker 镜像内 `pdfinfo`/`pdfdetach` 验证）的大体积 PDF 使用 256 字符标题在落盘前触发确定性 `422`：

| 文件 | HTTP 结果 | API cgroup 峰值 | Web 峰值 | 宿主机最低可用内存 |
| --- | --- | ---: | ---: | ---: |
| 134,218,424 bytes（128 MiB 级） | 422 JSON，3.973 秒 | 826.7 MiB | 39.3 MiB | 3.27 GiB |
| 312,472,266 bytes（298 MiB 级） | 422 JSON，6.059 秒 | 1,905.6 MiB | 39.4 MiB | 2.17 GiB |

两次请求前后 Asset / ImportJob / Proposal / 活跃 Outbox 计数均为 `30/30/5/0`，API 未重启、未 OOM 且保持 `healthy`。但 298 MiB 请求结束后，API 仍驻留约 `1.86 GiB` cgroup 内存（重启单实例后回落至 `8.5 MiB`），说明全量 multipart、`io.ReadAll` 与内存签名扫描会造成显著堆驻留，不能仅凭「未 OOM」判定容量过关。

流式改造后以同类大 PDF 复测：

| 场景 | 结果 | API 总峰值 | API anon 峰值 | Worker 峰值 | 宿主机最低可用内存 |
| --- | --- | ---: | ---: | ---: | ---: |
| 134,214,531 bytes，存储前 422 | 1.441 秒，权威计数不变 | 211.4 MiB | 75.9 MiB | 14.9 MiB | 3.86 GiB |
| 312,472,451 bytes，存储前 422 | 2.650 秒，权威计数不变 | 390.5 MiB | 80.0 MiB | 11.1 MiB | 3.87 GiB |
| 312,472,451 bytes，完整 Worker | 20 秒，七阶段成功、质量 1.0 | 461.2 MiB | 148.3 MiB | 774.0 MiB | 2.96 GiB |

API 总峰值主要由可回收的临时文件页缓存构成；两次 `422` 结束后 anon 仅增长约 `4 MiB`，临时目录归零。完整 Job `01a12cbc-65ea-7c7a-9ae6-9d67c2336849` 产出 1 个 page Chunk，`review` 为 `skipped` 且无 Proposal；30 秒后 API/Worker 内存自然回落至 `150.3` / `312.8 MiB`，无需重启。全程无 OOM 或服务重启，最终 Doctor 及活动 Job/Proposal/Outbox/Dead 均为 `0`。

短窗口顺序压力测试采用携带 32 MiB `EmbeddedFile` 的 33,624,981 字节合法 PDF，在正式 HTTPS 入口连续发起 12 次存储前 `422`（累计扫描约 384 MiB）：

- 单次耗时 `0.360–0.422` 秒，均值 `0.395` 秒；每次响应结束后临时目录均归零；
- 每分钟 3 次上传额度耗尽后，后续 3 次请求在 `0.046–0.056` 秒内返回 `429`（`Retry-After` 分别为 54 / 57 / 58 秒），按期等待后下一窗口正常恢复；
- 采样显示在途期间最多存在 1 个临时文件，API/Worker 内存峰值分别为 `184.2` / `25.74 MiB`，结束后 API 回落至 `25.63 MiB`，无 OOM、重启或人工清理；
- 前后 Asset / ImportJob / Proposal / 活跃 Outbox 计数均为 `39/38/5/0`，最终上传临时目录、active ImportJob、开放 Proposal、Outbox backlog/dead、Projection error 与 Doctor issue 均为 `0`。

同一篇真实论文在不同模型运行中既出现过自动通过，也出现过质量 `0.690` 而停在 `action_required` 的情形。系统坚持未下调 `0.70` 门槛，也未放行低质量 Proposal，而是将供应商输出波动显式交由人工复核处理。

## 保留风险

1. 单次 298 MiB 全链路、并发拒载与 `12 × 32 MiB` 限流重试已通过；后续仍需补测近上限长时上传/重试压力、异常退出后的临时文件回收演练，以及多 API / Worker 副本场景的全局并发策略。
2. 真实供应商超时与限流仍需结合账单与告警联合验证；本轮仅验证了内部 Kernel 不可用、错误分类、恢复与重试。
3. 关联回归集已覆盖 18 页重复、12 页混合方向/尺寸、中英双语跨页表格与页序扰动；仍需补充更多语种，并建立模型升级后的固定质量基线与定期抽样制度。
4. 全产品商业发布仍受备份恢复、账号恢复/MFA、目标规模搜索容量及人工可访问性验收阻塞。
