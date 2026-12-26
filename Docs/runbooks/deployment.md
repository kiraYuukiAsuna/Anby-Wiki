# Production Deployment and Migration Runbook

本手册是 [Deploy.md](../../Deploy.md) 的生产运维补充。权威编排清单为 `infra/deploy/compose.production.yml`，宿主机一键发布入口为 `scripts/deploy-production.sh`，底层发布入口为 `scripts/deploy.sh`。新实例操作步骤与默认端口说明见 [一键部署](../../Deploy.md#一键部署与更新推荐)。

## 当前拓扑

Production Compose 统一拉起 PostgreSQL、Redis、RustFS、Meilisearch、Semantic Kernel Sidecar、API、Worker 与 Web。Web 与 API 均仅监听宿主机回环地址：宿主机 Nginx 将 `/api/*`、`/oauth/token`、`/oauth/revoke`、`/oauth/introspect`、`/.well-known/oauth-authorization-server`、`/.well-known/jwks.json` 和两个探针 `/healthz`、`/readyz` 直接交给 Go API。授权确认页 `/oauth/authorize` 与其他页面交给 Web。Next.js 仅在开发时代理 API。Compose 清单本身不含 Nginx、TLS 终结或外部身份提供方。

默认映射端口为 Web `127.0.0.1:60019`、API `127.0.0.1:60018`（API 绑定地址锁定为回环，不可通过环境变量改为公网），适合经由宿主机反向代理、云负载均衡或安全隧道接入。完整限制详见 `Deploy.md` 与 `Docs/OutstandingIssues.md`。

## 本地构建策略

商业业务镜像不推送至外部镜像仓库，而是在部署机本地基于受保护源码与 Dockerfile 直接构建 `ai-kernel`、`api`、`worker`、`web`、`cli`、`migrate` 六个 target，并按 `RELEASE_ID` 标记为 `anby-wiki-<target>:<release>`。Compose 对上述服务统一声明 `pull_policy: never`。发布脚本按上述顺序串行构建，避免 Python、Go 与 Node 并行编译撑爆小规格主机内存。

```sh
export DEPLOY_ENV_FILE=/etc/anby-wiki/.env
sh scripts/deploy.sh build
```

基础数据服务镜像仍按需从各自上游拉取；「不发布到镜像仓库」仅针对 Anby Wiki 自有业务镜像。

## 环境与机密

将 `infra/deploy/.env.example` 复制到仓库外的受保护路径并设置 `chmod 0600`。该文件同时承载普通配置以及 `POSTGRES_PASSWORD`、`S3_ACCESS_KEY`、`S3_SECRET_KEY`、`MEILI_MASTER_KEY` 等敏感凭据。

Compose 会依据 `POSTGRES_DB`、`POSTGRES_USER`、`POSTGRES_PASSWORD` 自动拼接内部 `DATABASE_URL`，无需重复填写。这三个值仅允许字母、数字、点、下划线与连字符，密码建议使用 `openssl rand -hex 32` 生成。`S3_BUCKET`、`S3_ACCESS_KEY` 与 `S3_SECRET_KEY` 同时供 RustFS 与应用使用；`MEILI_MASTER_KEY` 同时用于启动 Meilisearch 并派生应用内部 `MEILI_API_KEY`，发布脚本在启动前逐项校验上述必填环境变量。生产环境默认 `SEARCH_BACKEND=meilisearch`，严禁保留模板占位值。一键部署通过本机回环 API（`127.0.0.1:API_HOST_PORT`）创建引导账号并经 `/api/v1/wiki/members` 核验管理员权限，授予系统管理权限后关闭注册。后续通过 `/admin` 调整注册开关，`AUTH_REGISTRATION_ENABLED` 仅提供数据库未写入运行配置时的默认值。

AI Provider、服务地址、模型与密钥统一在 `/account` 个人中心维护。部署环境文件只保存 32 字节 Base64 编码的 `AI_CONFIG_MASTER_KEY`（用于加密库内 Provider 密钥）与 `AI_KERNEL_INTERNAL_TOKEN`（用于私网 Sidecar 鉴权）。

由于 Compose 会将变量注入容器环境，具备 Docker 管理权限的用户可通过 `docker inspect` 读取。请严禁提交环境文件，也不要将 Compose 展开结果、容器环境变量、CI 日志、指标或 Trace 内容贴入工单。

## 运行时安全

应用与数据容器均启用只读根文件系统、非 root 用户、Linux capability 剥离与 `no-new-privileges`，持久化数据仅写入根目录 `data/` 的宿主机绑定路径。Go API 内部直接承接以下边界控制：

- 普通请求体上限 2 MiB，文件上传 envelope 上限 301 MiB，业务文件大小上限 300 MiB；
- `auth`、`upload`、`general` 三类独立的 Redis 固定窗口限流；
- multipart 上传仅在内存中保留 1 MiB，其余暂存至权限为 `0700` 的 `data/upload-tmp/`（`TMPDIR=/var/lib/anby-wiki/upload-tmp`）；`IMPORT_UPLOAD_MAX_CONCURRENCY=1` 默认串行处理大文件；
- Worker 的 Poppler/PDF 渲染临时目录挂载盘载 `data/worker-tmp/`（`TMPDIR=/var/lib/anby-wiki/worker-tmp`），避免大文档光栅化耗尽容器 `tmpfs`；
- `production` 环境下自动剥离可伪造的身份请求头；
- API 统一附加 CSP、`nosniff`、`frame` 与 `referrer` 安全响应头。

依据 [ADR-0024](../adr/0024-native-cross-origin-protection.md)，Go 标准库在业务与认证前统一校验浏览器写请求，覆盖注册、登录、退出、上传与 CLI 授权码兑换；无来源头的 CLI 请求继续走常规认证与授权。外层代理必须透传 Fetch Metadata；当 Fetch Metadata 缺失时，`Origin` 的 Host 必须与 API 收到的 `Host` 一致。部署完成后须分别验收同源写入、跨源拒绝、CLI 调用与协作路径。Web 通过 OAuth 2.0 Bearer 调用业务接口，通过一次性 Ticket 建立协作连接，详见 [ADR-0026](../adr/0026-oauth2-authorization-server-and-bearer-auth.md)。

按来源 IP 计数，登录、注册、公开账号安全请求与 `POST /oauth/token` 共用认证额度（10 次/分钟），普通 API 使用 1200 次/分钟额度，文件上传使用独立额度（3 次/分钟）。收到 `429` 后遵循 `Retry-After`。

生产 Nginx 模板会在 API 与 Web 请求上以 `$remote_addr` 覆盖 `X-Forwarded-For`，Web 的 Server Component 调用则透传这份已清洗的地址。一键部署在容器创建后会自动从当前 Compose `app` 网桥发现网关及 Web 容器的精确 IP，写入 `TRUSTED_PROXY_IPS` 并刷新 API/Worker（失败回滚后亦同步刷新），从不信任整个容器网段。独立 Compose 或其他代理拓扑默认按直连对端 IP 计数，仅在代理清洗来源头且显式配置可信直连 IP 时采用最终客户端 IP；遇到畸形代理链则回退直连对端。

若绕过一键脚本，在宿主机 Nginx 拓扑下手工重建 Web、执行底层 `deploy`/`rollback` 或恢复环境文件，必须重新发现并应用可信代理 IP：

```sh
python3 scripts/production_environment.py proxy-ips "$DEPLOY_ENV_FILE" infra/deploy/compose.production.yml
python3 scripts/production_environment.py exec "$DEPLOY_ENV_FILE" \
  docker compose --env-file "$DEPLOY_ENV_FILE" -f infra/deploy/compose.production.yml \
  up -d --no-deps --wait --wait-timeout 720 api worker
```

上线验收时应确认：不同客户端的限流额度互不干扰、高频页面导航不会消耗认证尝试额度、伪造 `X-Forwarded-For` 无法绕过限流；尚未部署的新代码不可视为正式域名已验收通过。

生产 Nginx 的 API location 务必保持 `proxy_request_buffering off`，避免接近 300 MiB 的上传先在宿主机落盘缓冲；`client_max_body_size`、Go 全局请求体限制与上传 Handler 的文件上限分别把守网关、envelope 与文件内容三道防线。API 生成的临时文件在 multipart 表单释放时即时删除；若进程异常崩溃遗留临时文件，请在确认无在途上传后手工清理。

## 发布前检查

1. `make deploy-check` 全部通过。
2. 部署机持有完整且受访问控制的源码与充足的本地构建磁盘空间。
3. 已有实例先完成[版本 12 升级检查](../../Deploy.md#升级到数据库版本-12)，暂停写入、停止旧 API 和 Worker，并在维护窗口完成[备份](./backup-restore.md)。日常部署脚本不会代做完整备份。
4. 确认 `MIGRATION_EXPECTED_VERSION=12` 与最新迁移编号一致。
5. 部署环境文件中的机密变量均已填写真实值，且文件权限禁止 group/other 读取。
6. 外层代理已启用 HTTPS，并按模板将 `/api/*`、`/oauth/(token|revoke|introspect)` 与 `/.well-known/(oauth-authorization-server|jwks.json)` 转发至 API（`/oauth/authorize` 保留由 Web 提供）。

## 部署与迁移闸门

```sh
export DEPLOY_ENV_FILE=/etc/anby-wiki/.env
export DEPLOY_CONFIRM="DEPLOY:$(sed -n 's/^RELEASE_ID=//p' "$DEPLOY_ENV_FILE")"

sh scripts/deploy.sh config
sh scripts/deploy.sh deploy
```

固定执行顺序：

1. 校验运行环境、`RELEASE_ID`、迁移目标、机密变量与环境文件权限；
2. 基于当前源码在本地依次构建六个业务镜像；
3. 运行 `storage-init` 修正宿主机数据目录属主；
4. 启动 PostgreSQL、Redis、RustFS、Meilisearch 并等待全部健康；
5. 运行 `object-storage-init`，通过官方 AWS CLI 创建私有存储桶；
6. 执行 `wiki-migrate up` 及 `wiki-migrate check 12`；
7. 运行 `wiki-doctor -format json` 数据一致性巡检；
8. 按 `Semantic Kernel → API → Worker → Web` 顺序滚动替换并等待各自 healthcheck 就绪；
9. HTTPS 冒烟验收通过后写入 `Secret/current-release`，并清理旧业务镜像、已退出的一次性容器、BuildKit 缓存及遗留部署备份目录。

任一阶段失败即立即中止，阻止后续容器替换。应用启动本身不会自动触发迁移，且生产环境严禁执行 `migrate down`。验收前失败会自动尝试恢复旧环境与旧应用镜像；验收通过后的清理阶段若出错，会返回非零退出码交由运维介入，但不会回滚已健康上线的新版本。

## 回滚

成功发布后会清理旧版业务镜像，因此默认不保证本机仍保留上一版本镜像。如需回滚，先检出历史提交并重新构建六个镜像，确认该版本的迁移目标与线上数据库版本一致，再将环境文件中的 `RELEASE_ID` 改回该版本并执行：

```sh
sh scripts/deploy.sh rollback
```

回滚命令不执行构建、`pull` 或 `push`，仅核验旧版本本地镜像存在性、校验迁移版本完全一致与 `doctor`，随后按 `Semantic Kernel → API → Worker → Web` 顺序切换容器，且不执行任何 `up`/`down` 迁移。若旧镜像已不兼容线上 Schema，禁止回滚，必须发布前向修复（forward fix）。

## 故障处置

- **数据层启动失败**：保留数据卷与容器日志，排查运行用户、tmpfs、环境变量或目录属主权限后重试。
- **`object-storage-init` 失败**：核对 RustFS 凭据与应用 S3 凭据是否一致，以及存储桶命名是否合规。
- **Meilisearch 不健康**：检查宿主机数据目录属主、Master Key、语义模型下载/缓存及内存水位；严禁将生产环境静默降级至容量不达标的 PostgreSQL 回退方案。
- **迁移失败或处于 `dirty` 状态**：立即停止发布，在备份恢复副本上准备幂等的前向修复脚本。
- **`doctor` 返回 `error`/`critical`**：按 [data-consistency-doctor.md](./data-consistency-doctor.md) 处置后复跑。
- **应用 healthcheck 失败**：切勿手工跳过；逐项核对配置、依赖连通性与镜像内置健康探测工具。

无 Docker 环境的开发机只能完成静态清单与 Shell 语法检查，不能代替真实镜像构建与 Compose 验收；CI 的 `deploy` Job 或具备 Docker daemon 的发布机仍须执行实测校验。
