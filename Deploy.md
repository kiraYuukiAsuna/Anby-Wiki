# Deploy.md — 开发与部署指南

本文件涵盖两种运行方式：

- **开发（dev）**：不使用 Docker，直接启动前端 `npm` 与后端 Go 进程；PostgreSQL、Redis、MinIO 作为外部依赖，通过 `.env` 提供连接信息。
- **生产（production）**：使用 Docker Compose 统一部署数据层与应用层，对象存储采用 RustFS，并由宿主机 Nginx 提供 HTTPS 与协作 WebSocket 代理。

> 当前阶段的取舍与安全边界见文末「当前部署限制」，上线前务必阅读。

---

## 1. 开发环境

### 1.1 前置依赖

宿主机需具备以下组件：

| 组件 | 说明 |
| --- | --- |
| Go | 版本要求见 `backend/go.mod` 的 `go` 指令 |
| Node.js + npm | 版本要求见 `apps/web/package.json` |
| PostgreSQL | 权威数据与 Outbox 存储，需可正常连接 |
| Redis | 缓存、限流计数与协作实时广播，可丢弃；协作权威更新保存在 PostgreSQL |
| S3 兼容对象存储 | 例如 MinIO |

上述三个数据组件**不由脚本安装或启动**——可使用本机安装、远端实例或共享环境，脚本仅负责拉起本仓库的三个应用进程。

### 1.2 首次配置

```sh
cp .env.example .env     # 填入外部依赖的连接串
make bootstrap           # 安装 Go 与前端依赖
```

`.env` 至少需配置以下变量，缺失时脚本会直接提示具体缺项：

```sh
DATABASE_URL=postgres://wiki:wiki_dev_password@localhost:5432/wiki?sslmode=disable
REDIS_URL=redis://localhost:6379/0
S3_ENDPOINT=http://localhost:9000
S3_BUCKET=wiki-assets
S3_ACCESS_KEY=minioadmin
S3_SECRET_KEY=minioadmin_dev
```

本地环境使用明文 HTTP，因此 `.env.example` 已将 `SESSION_COOKIE_SECURE=false`，否则浏览器不会回传会话 Cookie。

### 1.3 启动

```sh
sh scripts/dev.sh        # 或 make dev
```

脚本按顺序执行以下步骤：

1. 读取 `.env`；
2. 检查 `go`、`npm` 与必填环境变量；
3. 对 PostgreSQL、Redis、对象存储做 TCP 连通性探测，**不可达则立即失败并打印目标地址**，避免运行期暴露深层报错；
4. 执行数据库迁移；
5. 并行启动 `api`、`worker`、`web`；任一进程异常退出时自动停止其余进程，并返回该退出码。

服务就绪后访问 <http://localhost:3000>。前端会将 `/api/*` 反向代理到 `API_BASE_URL`（见 `apps/web/next.config.ts`），浏览器只需访问单个端口。

常用变体：

```sh
sh scripts/dev.sh --no-migrate   # 跳过迁移
sh scripts/dev.sh api worker     # 只起后端
sh scripts/dev.sh web            # 只起前端
```

按一次 `Ctrl-C` 即可停止全部子进程。

### 1.4 登录

打开 <http://localhost:3000/register> 注册本地账号。每个账号在创建时会原子初始化一个独立的私人 Wiki，并自动成为该 Wiki 的管理员；已有账号可通过 <http://localhost:3000/login> 使用用户名或邮箱加密码登录。账号创建完毕后，可将 `AUTH_REGISTRATION_ENABLED=false` 以关闭公开注册，需要新增账号时再受控开启。

本地调试也可启用 `AUTH_DEV_HEADER_ENABLED=true`，并通过请求头 `X-Actor-ID: <actor uuid>` 指定身份；该开关在 `production` 环境下会被配置校验强制拒绝。

### 1.5 Agent CLI

```sh
make cli-build
printf '%s\n' '{"action":"operations.list"}' | bin/anby-wiki
```

在浏览器登录后，前往 `/settings/cli` 生成一次性授权码，再通过 CLI 的 `auth.exchange` 兑换 Bearer Token。安装方式、JSON 协议、OpenAPI 校验、文件上传和协作 WebSocket 用法详见 [Agent CLI](Docs/AgentCLI.md)。

### 1.6 质量门禁

```sh
make check              # 提交前质量门禁
make ci                 # check + 生成物漂移 + 安全扫描
```

上述门禁包含代码格式化、静态分析、类型检查、构建、契约漂移检测、迁移规范校验、部署静态检查和安全扫描；Go 单元测试以及需要隔离全栈环境的 API/协作 E2E 见下文说明。

---

## 2. 生产部署

当前私人 Wiki Schema 不兼容旧版统一 Wiki 数据。首次部署此版本前，必须停止写入并完成全量备份，随后删除旧 PostgreSQL 数据库并从空库执行 `000001_initial_schema`；旧页面、账号、Session、AI 配置和投影均不做迁移。部署完成后需重新生成 `Secret/bootstrap-admin.json`、注册所需账号，并在各自 Wiki 中重新配置 AI 设置。

### 一键部署与更新（推荐）

Linux 宿主机需预先安装 Git、Docker Compose v2+、Python 3、Nginx、Certbot、OpenSSL、curl 和 flock。首次克隆仓库到 `/home/Services/Anby-Wiki` 后执行：

```sh
cd /home/Services/Anby-Wiki
# 二选一：沿用服务器现有 Certbot 账户，或指定证书联系邮箱。
export CERTBOT_ACCOUNT='<existing-account-id>'
# export CERTBOT_EMAIL='you@example.com'
export ANBY_DOMAIN=anbywiki.momiya.cloud
sudo -E sh scripts/deploy-production.sh
```

后续更新只需在该目录运行 `sudo sh scripts/deploy-production.sh`。脚本默认校验 Git 工作区干净并执行 `git pull --ff-only`，以提交 SHA 标记镜像，随后依次完成镜像构建、数据目录初始化、迁移门禁与 Doctor 自检、容器更新、证书申请/复用及验收（若代码已提前拉取，可追加 `--no-pull`）。

部署过程中的关键行为说明：

- **首次部署的可用性与启动耗时**：在管理员初始化和 HTTPS 配置完成前，公网站点返回 `503`。首次启动时 Meilisearch 会下载语义搜索模型，API/Worker 健康检查预留 10 分钟启动宽限，部署脚本最长等待 12 分钟；服务提前就绪即立刻继续。模型缓存持久化在 `data/meilisearch/`，后续重启通常无需重复下载。
- **验收后清理**：验收通过后，脚本自动删除旧版 Anby Wiki 镜像、已退出的一次性容器、未使用的 Docker 构建缓存及历史部署备份目录；正在运行的镜像、数据卷以及 `data/postgres`、`data/rustfs`、`data/meilisearch` 不受影响。

运行文件布局：

```text
Anby-Wiki/
  .env                         # 配置与机密，0600，Git/Docker 排除
  Secret/bootstrap-admin.json  # 引导账号及其私人 Wiki 凭据，0600
  Secret/current-release       # 当前成功发布的提交标识
  data/postgres/               # 权威数据库
  data/rustfs/                 # RustFS 对象存储
  data/meilisearch/            # 搜索索引及模型缓存
  data/upload-tmp/             # API multipart 临时文件，0700，响应结束即删除
  data/deploy.lock             # flock 锁，文件存在不等于仍被占用
```

引导账号由脚本通过本机 API 自动创建，同时拥有自己的私人 Wiki、Wiki 管理员权限和系统管理员权限；验证完毕后脚本会自动关闭公开注册。密码仅保存在 `Secret/bootstrap-admin.json`，不会输出到任何日志。后续如需新增用户，可由系统管理员在 `/admin` 运行设置中开启注册；各用户的 AI 供应商、模型与密钥则在登录后于 `/account` 个人中心独立配置。

公网入口为 `https://anbywiki.momiya.cloud/`。宿主机默认将 Web 容器 `3000` 端口映射到 `127.0.0.1:60019`，将 API 容器 `8080` 端口映射到 `127.0.0.1:60018`，两者均仅限宿主机反向代理访问。Worker `9091`、AI Kernel `8090`、PostgreSQL `5432`、Redis `6379`、RustFS `9000`、Meilisearch `7700` 均只在 Docker 私有网络内通信。域名、`WEB_PORT` 与 `API_HOST_PORT` 均可在 `.env` 中自定义。RustFS Console 默认关闭；官方 `1.0.1` 镜像固定 digest，使用独立凭据与 `data/rustfs/` 目录，不与同机其他 RustFS 实例共享数据或存储桶。大文件 multipart 上传时，API 仅在内存中缓冲 1 MiB，其余落盘至 `data/upload-tmp/`；单 API 进程默认同时只处理 1 个上传请求，防止多个 300 MiB 请求叠加引发磁盘与内存峰值。

Nginx 站点模板位于 `infra/deploy/nginx/`，安装前会先校验语法，失败则自动恢复原站点配置。模板以 `$remote_addr` 覆盖 API 和 Web 的来源头；一键部署会在容器创建及失败回滚后，自动刷新 `.env` 中的精确可信代理 IP。如绕过一键脚本手工重建 Web 容器或恢复环境文件，请按 [部署 Runbook](Docs/runbooks/deployment.md) 重新发现并应用代理配置。Certbot 采用 webroot 校验，证书存放在 `/etc/letsencrypt/live/<域名>/`，由 `certbot.timer` 自动续期，续期成功后自动校验配置并重载 Nginx；请确保 80 端口的 ACME 验证路径持续可达。

```sh
sh scripts/install-nginx.sh production --render  # 只预览
sh scripts/smoke-production.sh                  # HTTPS/就绪/Worker/Doctor 验收
sudo certbot renew --cert-name anbywiki.momiya.cloud --dry-run --run-deploy-hooks
```

更新失败时，脚本会恢复原环境并尝试切回旧应用镜像（仍受数据库兼容窗口约束），但不会执行 `down` 迁移，也不会删除已有数据。全新实例没有可回滚的旧镜像，修复问题后直接重跑即可。需注意，部署前导出不能替代完整备份；完整灾备还需覆盖对象存储、`.env`、`Secret/`、Nginx 配置和 `/etc/letsencrypt/`。

**旧命名卷部署迁移提醒：** 本清单现改用根目录 `data/` 下的宿主机绑定挂载。已运行的旧实例必须先停止写入，并将原 PostgreSQL 与 Meilisearch 数据及目录权限迁移至对应路径；MinIO 中的对象必须通过 S3 接口导出并恢复到 RustFS，不可直接拷贝 MinIO 数据目录。若检测到 `data/minio/` 非空，一键入口会主动拒绝部署，防止误用空对象存储。本次 `anbywiki.momiya.cloud` 为独立新实例。

### 2.1 拓扑

```text
 外部访问 ──► 宿主机 Nginx ──┬── 页面 ──► 127.0.0.1:60019 ──► web:3000
                            └── /api/* ─► 127.0.0.1:60018 ──► api:8080
                                                               │
                    ┌────────── docker network: app ────────────┤
                    │                              worker ──────┤
                    │                                          ├──► postgres:5432
                    │                                          ├──► redis:6379
                    │                                          ├──► rustfs:9000
                    │                                          └──► meilisearch:7700
                    └────────────────────────────────────────────────────┘
```

要点：

- **Compose 不包含反向代理**：`web` 与 `api` 仅绑定宿主机回环端口；宿主机 Nginx 将 `/api/*`、`/healthz`、`/readyz` 直接转发至 API，其余请求转发至 Web。
- **Next.js rewrite 仅作兼容路径**：开发环境或未配置上述分流的外部代理仍可经由 Web 转发 API，但 Next.js 会按 `proxyClientMaxBodySize` 缓冲请求体，不适合作为生产大文件入口。
- **Compose 不终结 TLS**：一键部署由宿主机 Nginx 配合 Certbot 提供 HTTPS。
- **数据层持久化**：PostgreSQL、RustFS、Meilisearch 均挂载根目录 `data/` 持久化；Redis 仅为可丢弃缓存。
- **安全边界内置于 API**：限流、安全响应头与身份头清洗全部在 Go API 内部实现，不依赖外层代理。

协作 API 多副本必须共用同一个 PostgreSQL 实例及相同的 `REDIS_URL`（含 DB 编号）。Redis Pub/Sub 频道按 DB 编号隔离，文档更新、Presence 与快照结果均可跨副本同步，不要求 WorkingDocument 连接粘性；协作广播逻辑也独立于 `RATE_LIMIT_ENABLED`。配置 Redis 后，API 启动会等待订阅确认，失败则直接退出；运行期若广播中断，会主动断开协作连接，由客户端重连并从 PostgreSQL 恢复最新状态。此外，API 每 10 秒自动补查一次更新，兜底覆盖提交后的广播遗漏。本地未配置 Redis 时仅支持进程内广播；多副本上线前应执行跨副本协作验证：

```bash
COLLABORATION_E2E_BASE_URL=http://api-a:8080 \
COLLABORATION_E2E_PEER_URL=http://api-b:8080 \
COLLABORATION_E2E_PASSWORD=<test-password> \
go -C backend test ./cmd/api -run TestCollaborationE2E -count=1
```

该测试会注册临时账号并创建、编辑与发布页面，仅限指向专用验收环境。

### 2.2 准备环境文件

```sh
cp infra/deploy/.env.example /etc/anby-wiki/.env
sudo chmod 0600 /etc/anby-wiki/.env
```

环境文件同时存放普通配置与敏感机密，权限必须收紧至仅部署用户可读，并严禁提交到 Git 或打入 Docker 构建上下文。手动部署可继续使用仓库外文件，一键部署默认使用根目录 `.env`。Docker Compose 会将机密注入容器环境变量，因此拥有 Docker 管理权限的用户可通过 `docker inspect` 查看；切勿将环境文件、Compose 展开配置或容器环境变量贴入日志或工单。

必须修改的配置项：

| 变量 | 说明 |
| --- | --- |
| `RELEASE_ID` | 本地镜像版本标签，只允许字母、数字、点、下划线和连字符 |
| `POSTGRES_DB` `POSTGRES_USER` | PostgreSQL 数据库名和用户名 |
| `POSTGRES_PASSWORD` | PostgreSQL 密码；只允许字母、数字、点、下划线和连字符，建议使用 `openssl rand -hex 32` 生成 |
| `S3_ACCESS_KEY` `S3_SECRET_KEY` | 同时作为 RustFS 凭据与应用 S3 凭据 |
| `MEILI_MASTER_KEY` | 同时作为 Meilisearch Master Key 与应用内部 API Key，必须替换模板占位值 |
| `SEARCH_BACKEND` | 生产保持 `meilisearch`；PostgreSQL 仅作开发回退 |
| `AUTH_REGISTRATION_ENABLED` | 是否允许注册账号及其私人 Wiki；完成受控账号创建后建议设为 `false` |
| `AI_CONFIG_MASTER_KEY` | 32 字节随机密钥的 base64 编码，用于 AES-256-GCM 加密管理员保存的 Provider 密钥；建议用 `openssl rand -base64 32` 生成 |
| `AI_KERNEL_INTERNAL_TOKEN` | API/Worker 与私网 Semantic Kernel Sidecar 之间的共享随机令牌 |
| `S3_BUCKET` | 对象存储桶名称 |
| `SESSION_COOKIE_SECURE` | 外层提供 HTTPS 时设为 `true`，否则设为 `false` |
| `COLLABORATION_ORIGIN_PATTERNS` | 当 Next.js rewrite 或反向代理改写上游 `Host` 时，填写允许建立协作 WebSocket 的公开 Origin；多个值用逗号分隔，生产建议带上 `https://` 以锁定协议 |
| `WEB_BIND` `WEB_PORT` | Web 服务的宿主机监听地址与端口；默认 `127.0.0.1:60019`，仅绑本机 |
| `API_HOST_PORT` | API 的宿主机回环端口；默认 `60018`，监听地址不可设为公网 |
| `IMPORT_UPLOAD_MAX_CONCURRENCY` | 单 API 进程同时落盘并校验的上传并发数；目标机默认 `1` |
| `TRUSTED_PROXY_IPS` | 宿主机一键部署会自动写入 app 网关和 Web 的实际 IP，并在失败回滚后刷新；其他拓扑下仅填写已清洗来源头的精确代理 IP，不支持 CIDR |

环境文件采用逐行 `KEY=VALUE` 的 dotenv 格式，支持单/双引号，不执行 Shell、不做变量插值，也不支持多行值或行尾注释。生产 `DATABASE_URL` 由 Compose 根据 `POSTGRES_DB`、`POSTGRES_USER`、`POSTGRES_PASSWORD` 自动拼接，无需重复配置；`VCS_REF` 与 `BUILD_DATE` 由部署脚本根据当前 Git 提交与 UTC 时间自动生成。

### 2.3 在部署机本地构建

Anby Wiki 为商业软件，业务镜像只在部署机本地基于当前源码构建，不登录业务镜像仓库，也不对业务镜像执行 `push` 或 `pull`：

```sh
export DEPLOY_ENV_FILE=/etc/anby-wiki/.env
sh scripts/deploy.sh build
```

构建将产出六个带版本标签的本地镜像：

- `anby-wiki-api:$RELEASE_ID`
- `anby-wiki-worker:$RELEASE_ID`
- `anby-wiki-ai-kernel:$RELEASE_ID`
- `anby-wiki-web:$RELEASE_ID`
- `anby-wiki-cli:$RELEASE_ID`
- `anby-wiki-migrate:$RELEASE_ID`

执行 `deploy` 时会自动触发本地增量构建，因此单独运行 `build` 仅用于提前验证构建链路。PostgreSQL、Redis、RustFS、Meilisearch、Alpine 等第三方基础镜像仍会在本地缺失时从上游拉取。部署目录需保留完整且受访问保护的源码与 Docker 构建上下文。

### 2.4 部署

```sh
export DEPLOY_ENV_FILE=/etc/anby-wiki/.env
export DEPLOY_CONFIRM="DEPLOY:$(sed -n 's/^RELEASE_ID=//p' "$DEPLOY_ENV_FILE")"

sh scripts/deploy.sh config     # 校验清单可解析
sh scripts/deploy.sh deploy     # 本地构建并正式发布
```

`deploy` 按以下顺序执行：

1. 校验 `ENV=production`、`RELEASE_ID`、机密变量与环境文件权限；
2. 基于当前源码在本地构建六个带 `RELEASE_ID` 标签的业务镜像；
3. 运行 `storage-init`，修正根目录 `data/` 的文件属主；
4. 启动数据层（`postgres` / `redis` / `rustfs` / `meilisearch`）并等待全部健康；
5. 运行 `object-storage-init`，通过官方 AWS CLI 创建存储桶并移除匿名访问策略；
6. 执行数据库迁移，并校验当前 Schema 版本落在镜像兼容窗口内；
7. 运行 `doctor` 自检；
8. 按 `ai-kernel` → `api` → `worker` → `web` 顺序滚动替换容器。

任一环节失败都会立即中止，不会继续替换后续应用容器。

#### 2.4.1 外层 HTTPS 代理

外层代理必须将页面请求转发至环境文件中的 `WEB_BIND:WEB_PORT`，并将 `/api/*`、`/healthz`、`/readyz` 转发至 `127.0.0.1:API_HOST_PORT`，不要硬编码默认端口。宿主机 Nginx 最小站点配置示例：

```nginx
map $http_upgrade $anbywiki_connection_upgrade {
    default upgrade;
    '' close;
}

server {
    listen 443 ssl;
    server_name anbywiki.example.com;

    location ~ ^/(?:api(?:/.*)?|healthz|readyz)$ {
        proxy_pass http://127.0.0.1:4443;
        proxy_http_version 1.1;
        proxy_set_header Host $host;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_set_header X-Forwarded-For $remote_addr;
        proxy_set_header Upgrade $http_upgrade;
        proxy_set_header Connection $anbywiki_connection_upgrade;
        proxy_request_buffering off;
    }

    location / {
        proxy_pass http://127.0.0.1:4444;
        proxy_http_version 1.1;
        proxy_set_header Host $host;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header Upgrade $http_upgrade;
        proxy_set_header Connection $anbywiki_connection_upgrade;
    }
}
```

对应的部署环境文件应配置为：

```sh
WEB_BIND=127.0.0.1
WEB_PORT=4444
API_HOST_PORT=4443
SESSION_COOKIE_SECURE=true
COLLABORATION_ORIGIN_PATTERNS=https://anbywiki.example.com
```

切勿仅在单次 `docker compose` 命令中临时覆盖 `WEB_BIND`、`WEB_PORT` 或 `API_HOST_PORT`。后续发版重建容器时仍以环境文件为准，若其中缺省则会回退到 Compose 默认端口，可能与宿主机其他站点冲突并导致发布中断。

修改 Nginx 配置后，必须先执行 `nginx -t` 校验语法，再平滑重载。部署完成后需同时核验以下入口：

```sh
curl -fsS https://anbywiki.example.com/healthz
curl -fsS https://anbywiki.example.com/readyz
curl -fsS https://anbywiki.example.com/ | grep '<title>Anby Wiki</title>'
```

容器状态为 `healthy` 只能说明内部进程存活，无法保证域名没有误指向宿主机上的其他端口或容器。涉及协作功能的发布，还应通过 `COLLABORATION_E2E_BASE_URL=https://...` 运行 WSS E2E 验证。

### 2.5 其他命令

```sh
sh scripts/deploy.sh build      # 只在本机构建六个业务镜像
sh scripts/deploy.sh migrate    # 只跑迁移与闸门
sh scripts/deploy.sh doctor     # 只跑自检
sh scripts/deploy.sh rollback   # 切回 RELEASE_ID 对应的已有本地镜像
sudo sh scripts/cleanup-production.sh # 清理旧业务镜像与未使用构建缓存
```

一键部署仅在当次进程的临时目录中保存失败自动回滚所需状态，脚本退出即清理，不会持久化部署备份。成功发版后会移除旧版六个业务镜像；若需手工回滚，请先检出历史提交并重新构建对应镜像。回滚不会执行 `down` 迁移，因此旧镜像必须显式兼容线上数据库版本；如需缩减表结构，应先发布一个同时兼容新旧两版的过渡版本。

### 2.6 隔离全 API E2E

全 API 测试会执行创建、审核、应用、回滚、归档等写操作，并覆写站点 AI 配置，因此只能指向独立的 PostgreSQL 数据库、MinIO 存储桶、Meilisearch 索引与 Redis DB，严禁对生产环境运行。测试账号必须在空隔离库完成迁移后重新注册，每个账号对应各自的独立 Wiki。

```sh
cd backend
API_E2E_BASE_URL=http://127.0.0.1:14545 \
API_E2E_PASSWORD='<isolated-test-password>' \
API_E2E_RUN_ID='<isolated-run-id>' \
go test ./cmd/api -run 'TestAPI.*E2E$' -count=1 -v

COLLABORATION_E2E_BASE_URL=http://127.0.0.1:14545 \
COLLABORATION_E2E_PASSWORD='<isolated-test-password>' \
go test ./cmd/api -run TestCollaborationE2E -count=1 -v
```

`TestAPIContractE2E` 会从 OpenAPI 契约动态读取全部接口（operation）；除刻意构造不可达模型配置触发的契约内 `502`/`504` 外，出现任何 `5xx` 均视为失败。成功路径测试则进一步验证权威写入、异步投影、治理状态机、Import 恢复点以及同账号双会话协作语义。

同一隔离环境下，还应使用专用 CLI Token 验证全部接口均通过 CLI 的参数、请求体与响应 Schema 校验：

```sh
cd backend
CLI_E2E_BASE_URL=http://127.0.0.1:14545 \
CLI_E2E_TOKEN='<isolated-cli-token>' \
go test ./internal/wikicli \
  -run '^TestAllOperationsAgainstAPI$' -count=1 -v
```

该用例会将 `revokeCurrentCLIToken` 安排在最后执行，测试完成后该 Token 即自动失效。清理隔离环境资源时，务必先把 database、bucket、index、container 名称存入独立的 `E2E_*` 变量后再加载生产环境文件，严防生产 `.env` 中的同名变量覆盖隔离资源名。

### 2.7 备份

持久化数据保存在根目录的 `data/postgres`、`data/rustfs` 与 `data/meilisearch` 下，重建容器不会丢失数据。一键部署不会自动创建或留存数据备份；如需手工灾备，请显式运行 `scripts/backup/postgres-backup.sh` 和 `scripts/backup/object-storage-backup.sh`。这类备份独立于部署流程，也不会被部署清理脚本扫描或删除。

---

## 3. 当前部署限制

以下取舍属于当前阶段的显式决策，**在宣称商业发布门禁全部关闭前必须逐项收口**。完整清单同步跟踪于 `Docs/OutstandingIssues.md`。

1. **账号恢复与二次验证尚未提供**：本地账号已具备独立用户名、邮箱与 Argon2id 密码哈希，但尚未支持邮箱验证、忘记密码、MFA 或登录设备管理。面向公网商业部署前，应接入邮件服务并补齐上述能力。

2. **默认无 TLS**：Compose 本身不终结 HTTPS。明文传输会暴露会话 Cookie 与登录凭据，务必在外层代理配置 HTTPS，并同步将 `SESSION_COOKIE_SECURE=true`。

3. **搜索容量与语义质量仍需在目标环境验收**：生产已切换至 Meilisearch，PostgreSQL 仅作为开发回退与可重建 staging 的选项。正式发布前仍需按 ADR-0012 的 10 万页面口径复测吞吐、尾延迟、全量重建耗时、模型下载与中文语义召回表现。

4. **限流为应用层 + Redis 固定窗口**：Redis 不可达时会**放行**请求并记录日志（可用性优先于严格限流），因此不能作为唯一的防滥用屏障。单个客户端 IP 的默认配额为：登录、注册及 CLI 凭证兑换合计 10 次/分钟，普通 API（含会话与 CLI 管理）1200 次/分钟，文件上传 3 次/分钟。触发 `429` 时会返回向上取整的 `Retry-After`；前端保留当前会话并展示恢复倒计时，Session 自动重试严格遵循该响应头，仅在收到实际 `401` 时判定为未登录。Nginx 以 `$remote_addr` 覆盖 API 和 Web 的 `X-Forwarded-For`，Web 的服务端请求会透传清洗后的地址。一键部署仅信任实际 app 网关与 Web IP，并在容器更新及失败回滚后自动刷新；其他拓扑若留空则按直连对端 IP 计数。API 从右向左选取最近的非可信地址，遇到畸形代理链则回退至直连对端，并统一规范 IPv6/IPv4 映射格式。
