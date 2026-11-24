# ADR-0016：早期阶段部署简化

- 状态：部分被取代（第 2 节被 ADR-0006 的内部 Beta 决策重新取代；第 3 节被 ADR-0019 取代；第 4 节的单端口结论已于 2026-10-12 修订；第 5 节部分被 ADR-0020 取代；第 6 节被 ADR-0017 取代；第 7 节的 MinIO/命名卷方案已演进为 RustFS 与宿主机 `data/` 绑定目录）
- 日期：2026-07-25

## 背景

项目当时处于早期阶段，尚未公开发布，也无真实外部用户。既有部署形态按「内部 Beta 上线」设计，包含 Nginx 网关、Meilisearch、外部 OIDC 身份提供方、Swarm external secrets 以及一整套本地 Docker 基础设施。

该方案在早期阶段成本过高：每次本地开发都需拉起 5 个容器，部署前还须先备齐身份提供方与搜索引擎，运维负担与当时的验证目标明显不匹配。

## 决策

### 1. 开发环境不使用 Docker

`scripts/dev.sh` 仅启动本仓库的三个应用进程（`api` / `worker` / `web`）。PostgreSQL、Redis 与对象存储均作为外部依赖，连接信息通过根目录 `.env` 注入；脚本启动前会主动探测三者连通性，不可达即报错并打印目标地址。

同时移除 `infra/local/`（含 Compose、Prometheus、OTel Collector 及初始化 SQL）。

### 2. 移除 Meilisearch

> 历史决策：自 2026-07-31 起已被 ADR-0006 的内部 Beta Meilisearch 实现取代。

搜索暂仅保留 PostgreSQL FTS Adapter。`SearchAdapter` 抽象接口保持不变，后续可随时在其后重新接入独立搜索引擎。

**已知代价**：ADR-0012 的 10 万页面压测已证实 PostgreSQL FTS 吞吐仅 `1.146 req/s`，不达内部 Beta 容量门槛。本决策接受此回退是基于早期数据量远低于十万级的前提；一旦容量重新成为瓶颈，必须重启独立引擎任务。该遗留项同步登记在 `Docs/OutstandingIssues.md`。

### 3. 移除 OIDC

移除 OIDC 客户端、PKCE 登录事务及 `oidc_login_attempt` 相关写入路径。本节曾短期使用共享凭据，现已由 ADR-0019 的正式本地账号体系彻底取代；服务端 Session 模型继续沿用。

### 4. 移除 Nginx，安全职责下沉到 Go API

本节原决策为：生产 Compose 不再包含反向代理，`web` 作为唯一对外暴露端口的服务，经由 Next.js rewrites 将 `/api/*` 转发至内网 API（后续回环端口修订见本节末尾）。

原由 Nginx 承担的四项边界职责统一下沉至 API 中间件：

| 原 Nginx 职责 | 现实现 |
| --- | --- |
| 限流（`general` / `auth` / `upload` 三桶） | `RateLimit` 中间件 + Redis 固定窗口 |
| 清空可伪造身份头 | `StripSpoofableAuthHeaders` 中间件 |
| API 响应安全头 | `SecurityHeaders` 中间件 |
| 请求体上限 | 全局 `RequestBodyLimit` 中间件；上传 Handler 可进一步收紧 |

当 Redis 不可达时，限流器选择**放行**并记录日志（可用性优先于严格限流），因此限流不能作为唯一的防滥用防线。

客户端 IP 默认取直连对端地址；仅当直连对端命中 `TRUSTED_PROXY_IPS` 时才采信 `X-Forwarded-For`，防止客户端伪造请求头绕过限流。

> 2026-10-12 修订：生产实测发现 Next.js 外部 rewrite 默认仅缓冲 10 MiB，超限后会转发被截断的请求体，导致大文件上传向客户端返回非结构化 `500`。为此，Compose 额外将 Go API 发布至固定的宿主机回环地址，由宿主机 Nginx 直接分流 `/api/*` 与健康检查端点，Web rewrite 仅留作兼容路径。Compose 本身仍不内置反向代理，限流、身份头清洗、安全响应头与最终请求体上限继续由 Go API 把守。

### 5. 不再默认终结 TLS

Compose 本身不提供 HTTPS，配置校验相应放宽，不再强制 `SESSION_COOKIE_SECURE=true`。`TRUSTED_ORIGINS` 与 Origin 校验随后由 ADR-0020 整体移除；启用 HTTPS 时由外层代理终结并同步开启 Secure Cookie。

### 6. Secrets 改为文件挂载

`external: true` 仅适用于 Docker Swarm，普通 `docker compose` 无法直接挂载。当时改为以 `file:` 引用 `SECRETS_DIR` 下的机密文件，由 `deploy.sh` 在部署前检查非空，同时保留 `*_FILE` 间接注入以避免机密暴露于 `docker inspect` 与日志中。

### 7. 生产 Compose 自带数据层

> 历史决策：当前生产仍由 Compose 统一拉起数据层，但对象存储已替换为固定版本 RustFS，且 PostgreSQL / RustFS / Meilisearch 改为绑定仓库根目录 `data/`。现行规范以 `Deploy.md` 与 `Docs/runbooks/deployment.md` 为准。

由 Compose 将 `postgres`、`redis`、`minio` 与应用一同编排，使用命名卷持久化。一次性 `storage-init` 任务先行修正数据卷属主，使数据服务始终以非 root 用户运行；应用容器通过 `depends_on: service_healthy` 等待依赖就绪。

## 影响

- 取代 ADR-0010（OIDC）以及 ADR-0011 第 3、5、6、7 条中涉及 Nginx 与 OIDC 的内容。
- 阶段性推翻 ADR-0006 / ADR-0012 关于接入 Meilisearch 的结论（后已恢复）。
- 保留 ADR-0009 的进程内 `slog` / Prometheus / OTel 能力，仅移除本地 Collector 边车，OTLP 改为显式配置启用。
- 第 1–5 节引入的安全与容量代价全部登记于 `Docs/OutstandingIssues.md`，作为公开发布的阻断项跟踪。
