# Deploy.md — 开发与部署指南

本文件描述两种运行方式：

- **开发（dev）**：不使用 Docker。直接跑起前端 `npm` 与后端 Go 进程；
  PostgreSQL / Redis / MinIO 视为外部依赖，连接信息经 `.env` 提供。
- **生产（production）**：用 Docker Compose 一并部署数据层与应用，使用 RustFS 对象存储，
  由宿主机 Nginx 提供 HTTPS 与协作 WebSocket 代理。

> 当前阶段的运行约束与安全边界见文末「当前部署限制」，上线前必读。

---

## 1. 开发环境

### 1.1 前置依赖

宿主机需要：

| 组件 | 说明 |
| --- | --- |
| Go | 版本见 `backend/go.mod` 的 `go` 指令 |
| Node.js 22 + npm | Node.js 版本见 `Dockerfile` 与 `.github/workflows/ci.yml`；npm 依赖见 `apps/web/package.json` |
| Python 3.12 | 用于 `services/ai-kernel` 本地虚拟环境与测试 |
| Poppler 工具集 | `pdfinfo`、`pdftotext`、`pdftoppm`（用于 PDF 原生文本/页图提取与 Go 测试） |
| PostgreSQL | 权威数据 + Outbox，需可连接 |
| Redis | 缓存、限流计数与协作实时广播，可丢弃；协作权威更新保存在 PostgreSQL |
| S3 兼容对象存储 | 例如 MinIO |

PostgreSQL、Redis 与对象存储这三个数据组件**不由脚本安装或启动**：用本机安装、远端实例或共享环境都可以，
脚本只负责启动本仓库的应用进程。

### 1.2 首次配置

```sh
cp .env.example .env     # 填入外部依赖的连接串
make bootstrap           # 安装 Go、Web 与 AI Kernel（Python 3.12）依赖
```

`.env` 至少需要以下变量，缺失时脚本会直接指出缺哪一个：

```sh
DATABASE_URL=postgres://wiki:wiki_dev_password@localhost:5432/wiki?sslmode=disable
REDIS_URL=redis://localhost:6379/0
S3_ENDPOINT=http://localhost:9000
S3_BUCKET=wiki-assets
S3_ACCESS_KEY=minioadmin
S3_SECRET_KEY=minioadmin_dev
```

全站采用纯前端 OAuth 2.0 Bearer 认证，不依赖认证 Cookie；OAuth Access/Refresh Token 有效期由系统管理员在 `/admin` 在线配置（默认 8 小时 / 7 天），无需配置会话 Cookie 环境变量。

### 1.3 启动

```sh
sh scripts/dev.sh        # 或 make dev
```

脚本按顺序执行：

1. 读取 `.env`；
2. 检查 `go` / `npm` 与必填变量；
3. TCP 探测 PostgreSQL / Redis / 对象存储，**不可达就直接失败并指明地址**，
   而不是等到运行期报深层错误；
4. 执行数据库迁移；
5. 并行启动 `api`、`worker`、`web`；任一进程退出时停止其余进程并返回该退出码。

访问 <http://localhost:3000>。前端把 `/api/*`、`/oauth/(token|revoke|introspect)` 与
`/.well-known/(oauth-authorization-server|jwks.json)` 反代到 `API_BASE_URL`
（见 `apps/web/next.config.ts`），因此浏览器只需要一个端口。

常用变体：

```sh
sh scripts/dev.sh --no-migrate   # 跳过迁移
sh scripts/dev.sh api worker     # 只启动后端
sh scripts/dev.sh web            # 只启动前端
```

`Ctrl-C` 一次即停止全部子进程。

### 1.4 登录

打开 <http://localhost:3000/register> 创建本地账号。每个账号在注册时都会自动创建一个独立的私人 Wiki，并默认成为该 Wiki 的管理员；已有账号从 <http://localhost:3000/login>
使用用户名或邮箱和密码登录（已启用 TOTP MFA 时完成二次验证或使用恢复码）。
`AUTH_REGISTRATION_ENABLED` 作为系统运行配置未写入时的初始默认值；拥有系统管理员权限的账号
可在 `/admin` 在线切换注册开关并配置 SMTP（用于邮箱验证与密码找回）。

调试也可用 `AUTH_DEV_HEADER_ENABLED=true` + 请求头 `X-Actor-ID: <actor uuid>`，
该开关在 `production` 下被配置校验强制拒绝。

### 1.5 Agent CLI

```sh
make cli-build
printf '%s\n' '{"action":"operations.list"}' | bin/anby-wiki
```

浏览器登录后可运行 `bin/anby-wiki auth login` 经 OAuth 2.0 PKCE 授权，或在 `/settings/cli`
生成一次性授权码再由 `auth.exchange` 经 `/oauth/token` 兑换 Bearer Token。安装、JSON 协议、
OpenAPI 校验、文件上传和协作 WebSocket 用法见 [Agent CLI](Docs/AgentCLI.md)。

### 1.6 质量门禁

```sh
make check              # 提交前质量门禁（静态检查、Web 单测、构建、迁移与部署静态校验）
make ci                 # 全量测试（Go + AI Kernel + Web）+ check + 客户端漂移 + 安全扫描
```

上述门禁覆盖 Go/Web 格式化与静态分析、TypeScript 类型检查、单元/集成测试、构建、
生成客户端漂移、迁移连续性、部署静态检查和安全扫描；需要隔离全栈的 API/协作 E2E 另按下文执行。

---

## 2. 生产部署

数据库结构通过 `backend/migrations/` 下的冻结基线 `000001_initial_schema` 与连续编号增量迁移
（`000002`..`000012`，当前 `MIGRATION_EXPECTED_VERSION=12`）前向演进。发布流程在滚动更新应用容器前
显式执行 `wiki-migrate up` 并校验迁移版本与目标版本一致，应用进程启动时不会自动修改数据库。
复杂 PDF 与图片导入由 Worker 内置的 Poppler 工具提取原生文本与页图，并经私网 `ai-kernel`
调用各账号配置的多模态模型完成布局与区域识别。

### 升级到数据库版本 12

版本 12 要求同步升级 API、Worker、Web 和 CLI。已有实例请安排维护窗口。空库直接执行全部迁移。

1. 升级前检查当前页面、待处理提案、协作文档和离线草稿中的 `update_dataset_record` 按钮动作。使用升级前的编辑器移除或改写后发布。保留历史修订和来源证据，旧动作不能直接再次提交。已有导入计划应在升级前完成或重新规划。
2. 确认前端及外部调用方已按 [ADR-0028](Docs/adr/0028-current-contracts-and-outbox-leases.md) 切换。数据集只使用 `view_type`、`config.sorts` 和 `config.groups`，协作光标采用 v1 或空心跳。上传声明标准 MIME，例如 `text/markdown`、`text/csv`、`application/json` 和 `image/jpeg`。
3. 暂停写入，排空请求并停止旧 API 与 Worker。按[备份恢复手册](Docs/runbooks/backup-restore.md)备份数据库和对象存储。检查 Nginx 的 API、OAuth、发现端点及探针分流，再执行部署。生产 Web 不再代转后端请求。
4. 发布脚本执行 `wiki-migrate up`、`wiki-migrate check 12` 和 `wiki-doctor`。迁移 11 转换视图类型与配置，发现冲突会中止。迁移 12 增加 Outbox 租约标识。不要让旧 Worker 在新库上消费事件。
5. 验收登录与令牌刷新、页面发布、协作连接、数据集查询和投影消费，再恢复写入。旧投影缺少实体标识时通过 Worker 重建。生产环境只做前向修复。

### 一键部署与更新（推荐）

Linux 宿主机需要 Git、Docker Compose v2+、Python 3、Nginx、Certbot、OpenSSL、curl
和 flock。首次克隆到 `/home/Services/Anby-Wiki` 后执行：

```sh
cd /home/Services/Anby-Wiki
# 二选一：沿用服务器现有 Certbot 账户，或指定证书联系邮箱。
export CERTBOT_ACCOUNT='<existing-account-id>'
# export CERTBOT_EMAIL='you@example.com'
export ANBY_DOMAIN=anbywiki.momiya.cloud
sudo -E sh scripts/deploy-production.sh
```

以后更新只需在该目录运行 `sudo sh scripts/deploy-production.sh`。脚本默认检查干净
Git 工作区并 `git pull --ff-only`，使用提交 SHA 标记镜像，然后顺序构建、初始化数据
目录、执行迁移闸门与 Doctor、更新容器、申请/复用证书并验收。已经拉取代码时可传
`--no-pull`。首次部署过程中公网站点返回 503，直到管理员初始化和 HTTPS 配置完成。
首次启动时 Meilisearch 会下载语义搜索模型；API/Worker 健康检查提供 10 分钟启动
宽限，部署最多等待 12 分钟。若服务提前就绪，脚本会立即继续；模型缓存会保留在
`data/meilisearch/`，后续重启通常无需重新下载。验收成功后脚本删除旧版 Anby Wiki
镜像、退出的一次性容器、未使用的 Docker 构建缓存及历史部署备份目录；运行中镜像、
数据卷和 `data/postgres`、`data/rustfs`、`data/meilisearch` 不受影响。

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
  data/worker-tmp/             # Worker Poppler/PDF 渲染临时文件，0700，任务结束即删除
  data/deploy.lock             # flock 锁，文件存在不等于仍被占用
```

引导账号由脚本通过本机回环 API（`127.0.0.1:API_HOST_PORT`）创建并经 `/api/v1/wiki/members` 校验管理员权限，同时获得自己的私人 Wiki、Wiki 管理员权限和
系统管理员权限；验证后脚本会关闭注册。密码只保存在 `Secret/bootstrap-admin.json`，不会出现在日志中。
新增用户时，系统管理员在 `/admin` 运行设置中开启注册；每个用户的 AI 供应商、模型和 Key 分别在其登录后的
`/account` 个人中心配置。

公网入口为 `https://anbywiki.momiya.cloud/`。宿主机默认把 Web 容器 `3000`
映射到 `127.0.0.1:60019`，把 API 容器 `8080` 映射到
`127.0.0.1:60018`；两个端口都只供宿主机代理访问。Worker `9091`、AI Kernel
`8090`、PostgreSQL `5432`、Redis `6379`、RustFS `9000`、Meilisearch `7700`
仍只在 Docker 私有网络使用。域名、`WEB_PORT` 和 `API_HOST_PORT` 可在 `.env` 中修改。
RustFS Console 关闭；官方 `1.0.1` 镜像固定 digest，使用独立凭据与 `data/rustfs/`，
不与服务器上的其他 RustFS 实例共享数据或存储桶。
大文件 multipart 只在 API 内存保留 1 MiB，其余写入 `data/upload-tmp/`；单 API
进程默认同时处理一个上传，避免多个 300 MiB 请求叠加磁盘和内存峰值。

Nginx 模板位于 `infra/deploy/nginx/`；安装前先检查，失败恢复原站点配置。
该模板用 `$remote_addr` 覆盖 API 和 Web 的来源头；一键部署在容器创建和失败回滚后
自动刷新 `.env` 中的精确可信代理 IP。绕过一键入口手工重建 Web 或恢复环境文件时，
按 [部署 Runbook](Docs/runbooks/deployment.md) 重新发现并应用代理配置。
Certbot 使用 webroot 验证，证书位于 `/etc/letsencrypt/live/<域名>/`，通过
`certbot.timer` 自动续期，成功续期后检查并 reload Nginx。80 端口的 ACME 路径需持续可用。

```sh
sh scripts/install-nginx.sh production --render  # 只预览
sh scripts/smoke-production.sh                  # HTTPS/就绪/Worker/Doctor 验收
sudo certbot renew --cert-name anbywiki.momiya.cloud --dry-run --run-deploy-hooks
```

更新失败时恢复原环境，仅在旧镜像声明的版本与数据库实际版本一致时尝试切回。脚本不会执行
down 迁移，也不会删除数据。新实例没有可回滚的旧镜像，修复原因后重新运行即可。
部署前导出不代替完整备份；完整恢复还需要对象存储、`.env`、`Secret/`、Nginx 和
`/etc/letsencrypt/`。

### 2.1 拓扑

```text
 外部访问 ──► 宿主机 Nginx ──┬── 页面 ──► 127.0.0.1:60019 ──► web:3000
                            └── /api/* ─► 127.0.0.1:60018 ──► api:8080
                                                               │
                    ┌────────── docker network: app ───────────┤
                    │                              worker ─────┤
                    │                                          ├──► ai-kernel:8090
                    │                                          ├──► postgres:5432
                    │                                          ├──► redis:6379
                    │                                          ├──► rustfs:9000
                    │                                          └──► meilisearch:7700
                    └────────────────────────────────────────────────────┘
```

要点：

- **Compose 不含反向代理。** `web` 和 `api` 只发布宿主机回环端口；宿主机 Nginx
  将 `/api/*`、令牌/撤销/内省接口、OAuth 发现与 JWKS、`/healthz`、`/readyz` 直送 Go。
  `/oauth/authorize` 和其余页面交给 Web，完整路径见下方 Nginx 示例。
- **开发代理**仅在 `next dev` 启用，上传缓冲上限为 301 MiB。
- **Compose 不终结 TLS。** 一键入口使用宿主机 Nginx 和 Certbot 提供 HTTPS。
- 数据与搜索层由 Compose 拉起，PostgreSQL、RustFS、Meilisearch 使用根目录 `data/` 持久化；Redis 是可丢弃缓存。
- 限流、安全响应头、身份头清洗全部在 Go API 内实现，不依赖代理。

协作 API 副本必须共用 PostgreSQL 和相同的 `REDIS_URL`（含 DB 编号）。
Redis Pub/Sub 频道按 DB 编号隔离，update、Presence 和快照结果可跨副本传递，
不要求 WorkingDocument 连接粘性；协作广播独立于 `RATE_LIMIT_ENABLED`。
配置 Redis 后，API 启动会等待订阅确认，失败则退出；运行中广播中断会断开协作连接，
客户端重连从 PostgreSQL 恢复。API 另每 10 秒补查更新，覆盖提交后广播遗漏。
本地未配置 Redis 时只提供进程内广播；多副本部署前应执行：

```bash
COLLABORATION_E2E_BASE_URL=http://api-a:8080 \
COLLABORATION_E2E_PEER_URL=http://api-b:8080 \
COLLABORATION_E2E_PASSWORD=<test-password> \
go -C backend test ./cmd/api -run TestCollaborationE2E -count=1
```

测试会注册临时账号并创建、编辑与发布页面，只能指向专用验收环境。

### 2.2 准备环境文件

```sh
cp infra/deploy/.env.example /etc/anby-wiki/.env
sudo chmod 0600 /etc/anby-wiki/.env
```

该文件同时包含普通配置和机密，必须仅允许部署用户读取且不进入 Git/Docker。
手动入口可继续使用仓库外文件；一键入口默认根目录 `.env`。
Compose 会把机密注入容器环境，因此具有 Docker 管理权限的人可通过
`docker inspect` 查看；不要把环境文件、Compose 展开结果或容器环境写入日志和工单。

必须修改的项：

| 变量 | 说明 |
| --- | --- |
| `RELEASE_ID` | 本地镜像版本标签，只允许字母、数字、点、下划线和连字符 |
| `MIGRATION_EXPECTED_VERSION` | 迁移目标版本，须等于仓库最新迁移序号（当前为 `12`） |
| `POSTGRES_DB` `POSTGRES_USER` | PostgreSQL 数据库名和用户 |
| `POSTGRES_PASSWORD` | PostgreSQL 密码；只允许字母、数字、点、下划线和连字符，建议使用 `openssl rand -hex 32` 生成 |
| `S3_ACCESS_KEY` `S3_SECRET_KEY` | 同时作为 RustFS 凭据与应用 S3 凭据 |
| `MEILI_MASTER_KEY` | 同时作为 Meilisearch Master Key 与应用内部 API Key，必须替换模板占位值 |
| `SEARCH_BACKEND` | 生产保持 `meilisearch`；PostgreSQL 只作为开发 fallback |
| `AUTH_REGISTRATION_ENABLED` | `system_runtime_config` 未写入时的初始注册开关默认值；部署后优先在 `/admin` 管理 |
| `AI_CONFIG_MASTER_KEY` | 32 字节随机密钥的 base64，用于 AES-256-GCM 加密 AI Provider 密钥、OAuth ES256 签名私钥、TOTP 密钥与系统 SMTP 密码；建议 `openssl rand -base64 32`，须与数据库同步备份 |
| `AI_KERNEL_INTERNAL_TOKEN` | API/Worker 与私网 Semantic Kernel Sidecar 的共享随机令牌 |
| `S3_BUCKET` | 对象存储桶名 |
| `COLLABORATION_ORIGIN_PATTERNS` | Next.js rewrite 或反向代理改写上游 `Host` 时，填写允许建立协作 WebSocket 的公开 Origin；多个值用逗号分隔，生产建议包含 `https://` 以固定协议 |
| `WEB_BIND` `WEB_PORT` | 宿主机端口；默认 `127.0.0.1:60019` 只绑本机 |
| `API_HOST_PORT` | API 的宿主机回环端口；默认 `60018`，绑定地址不可配置为公网 |
| `IMPORT_UPLOAD_MAX_CONCURRENCY` | 单 API 进程同时落盘并校验的上传数；目标机默认 `1` |
| `TRUSTED_PROXY_IPS` | 宿主机一键部署自动写入 app 网关和 Web 的实际 IP，并在失败回滚后刷新；其他拓扑只填写已清洗来源头的精确代理 IP，不支持 CIDR |

环境文件使用逐行 `KEY=VALUE` 的 dotenv 格式，支持单/双引号，不执行 Shell，不进行
变量插值；不支持多行值或行尾注释。生产 `DATABASE_URL` 由 Compose
根据 `POSTGRES_DB`、`POSTGRES_USER`、`POSTGRES_PASSWORD` 自动生成，无需重复填写。
`VCS_REF` 和 `BUILD_DATE` 由部署脚本从当前 Git 提交和 UTC 时间自动生成。

### 2.3 在部署机本地构建

Anby Wiki 是商业软件，业务镜像只在当前部署机从当前源码构建，不登录业务
registry、不执行 push，也不会从 registry pull 业务镜像：

```sh
export DEPLOY_ENV_FILE=/etc/anby-wiki/.env
sh scripts/deploy.sh build
```

生成六个带版本的本地镜像：

- `anby-wiki-api:$RELEASE_ID`
- `anby-wiki-worker:$RELEASE_ID`
- `anby-wiki-ai-kernel:$RELEASE_ID`
- `anby-wiki-web:$RELEASE_ID`
- `anby-wiki-cli:$RELEASE_ID`
- `anby-wiki-migrate:$RELEASE_ID`

`deploy` 会自动再次执行本地增量构建，因此单独运行 `build` 只用于提前确认构建过程。
PostgreSQL、Redis、RustFS、Meilisearch、Alpine 等第三方基础镜像仍会在本机缺失时从其上游拉取。
部署目录必须保留完整且受保护的商业源码与 Docker 构建上下文。

### 2.4 部署

```sh
export DEPLOY_ENV_FILE=/etc/anby-wiki/.env
export DEPLOY_CONFIRM="DEPLOY:$(sed -n 's/^RELEASE_ID=//p' "$DEPLOY_ENV_FILE")"

sh scripts/deploy.sh config     # 校验清单可解析
sh scripts/deploy.sh deploy     # 本地构建并正式发布
```

`deploy` 的执行顺序：

1. 校验 `ENV=production`、`RELEASE_ID`、机密变量和环境文件权限；
2. 从当前源码本地构建六个带 `RELEASE_ID` 标签的业务镜像；
3. 运行 `storage-init` 修正根目录 `data/` 的属主；
4. 启动数据层 postgres / redis / rustfs / meilisearch 并等待健康；
5. 运行 `object-storage-init`，通过官方 AWS CLI 创建 bucket 并移除匿名策略；
6. 执行迁移，校验数据库版本与目标版本完全一致且无脏迁移；
7. 运行 `doctor` 自检；
8. 按 `ai-kernel` → `api` → `worker` → `web` 顺序滚动替换。

任一步失败即中止，不会继续替换应用容器。

#### 2.4.1 外层 HTTPS 代理

外层代理必须把页面请求（含 `/oauth/authorize` 授权确认页）指向环境文件中的 `WEB_BIND:WEB_PORT`，并把 `/api/*`、
`/oauth/(token|revoke|introspect)`、`/.well-known/(oauth-authorization-server|jwks.json)`、
`/healthz`、`/readyz` 指向 `127.0.0.1:API_HOST_PORT`，不能假定端口始终为默认值。
宿主机 Nginx 的最小站点配置示例：

```nginx
map $http_upgrade $anbywiki_connection_upgrade {
    default upgrade;
    '' close;
}

server {
    listen 443 ssl;
    http2 on;
    server_name anbywiki.example.com;

    location ~ ^/(?:api(?:/.*)?|oauth/(?:token|revoke|introspect)|\.well-known/(?:oauth-authorization-server|jwks\.json)|healthz|readyz)$ {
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
        proxy_set_header X-Forwarded-For $remote_addr;
        proxy_set_header Upgrade $http_upgrade;
        proxy_set_header Connection $anbywiki_connection_upgrade;
    }
}
```

对应部署环境应设置：

```sh
WEB_BIND=127.0.0.1
WEB_PORT=4444
API_HOST_PORT=4443
COLLABORATION_ORIGIN_PATTERNS=https://anbywiki.example.com
```

不要只在一次 `docker compose` 命令中临时覆盖 `WEB_BIND`、`WEB_PORT` 或
`API_HOST_PORT`。后续 release 重建容器时仍会读取部署环境文件；缺失时会回退到
Compose 默认端口，可能与宿主机其他站点冲突并使发布中止。

修改代理后必须先运行 `nginx -t`，再平滑 reload。部署完成后同时验证：

```sh
curl -fsS https://anbywiki.example.com/healthz
curl -fsS https://anbywiki.example.com/readyz
curl -fsS https://anbywiki.example.com/ | grep '<title>Anby Wiki</title>'
```

容器 healthy 只能证明内部服务正常，不能证明域名没有误指向宿主机上的其他端口或
容器。协作发布还应通过 `COLLABORATION_E2E_BASE_URL=https://...` 的 WSS E2E。

### 2.5 其他命令

```sh
sh scripts/deploy.sh build      # 只在本机构建六个业务镜像
sh scripts/deploy.sh migrate    # 只跑迁移与闸门
sh scripts/deploy.sh doctor     # 只跑自检
sh scripts/deploy.sh rollback   # 切回 RELEASE_ID 对应的已有本地镜像
sudo sh scripts/cleanup-production.sh # 清理旧业务镜像与未使用构建缓存
```

一键部署只在本次进程的临时目录中保存失败自动回滚所需状态，退出即删除，不持久化
部署备份。成功部署会删除旧版六个业务镜像；需要手工回滚时，先检出旧提交并重新构建
对应镜像。回滚命令要求旧版本的迁移目标与线上数据库版本一致。版本不一致时发布前向修复。

### 2.6 隔离全 API E2E

全 API 测试会创建、审核、应用、回滚和归档数据，并覆盖站点 AI 配置，只能指向独立的
PostgreSQL database、MinIO bucket、Meilisearch index 和 Redis DB，禁止对生产数据运行。
测试账号必须在空隔离库迁移后重新注册；每个账号会使用独立 Wiki。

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

`TestAPIContractE2E` 从 OpenAPI 动态读取全部 operation；除故意不可达模型配置产生的
契约内 502/504 外，任何 5xx 都失败。成功工作流另行验证权威写入、异步投影、治理状态机、
Import 恢复点和同账号双会话协作语义。

同一隔离环境还应使用专用 CLI Token 验证全部 operation 确实经过 CLI 的参数、请求体
与响应 Schema 校验：

```sh
cd backend
CLI_E2E_BASE_URL=http://127.0.0.1:14545 \
CLI_E2E_TOKEN='<isolated-cli-token>' \
go test ./internal/wikicli \
  -run '^TestAllOperationsAgainstAPI$' -count=1 -v
```

测试覆盖账户级模型配置与全部公开 OpenAPI operation；完成后请撤销专用测试 Token。清理隔离
资源时必须先把 database、bucket、index、container 名保存到独立的 `E2E_*` 变量，再加载
生产环境；禁止让生产 `.env` 中的同名变量覆盖隔离资源名。

### 2.7 备份

数据在根目录 `data/postgres`、`data/rustfs` 与 `data/meilisearch` 中，随容器重建保留。
一键部署不创建或保留数据备份。需要手工灾备时，显式运行
`scripts/backup/postgres-backup.sh`、`scripts/backup/object-storage-backup.sh`；
这些备份不属于部署流程，也不会由部署清理脚本扫描。

---

## 3. 当前部署限制

以下运行约束是当前生产拓扑的显式边界；待办事项统一维护在 `Docs/OutstandingIssues.md`。

1. **邮件恢复链路依赖 SMTP 配置，且双因素与邮箱同时丢失不设人工绕过。**
   本地账号已内置 TOTP MFA、一次性恢复码、邮箱验证/变更、密码恢复与登录设备管理，
   详情见 [账号安全与系统管理](Docs/AccountSecurity.md)。公网部署需由系统管理员在
   `/admin` 配置并测试 TLS/STARTTLS SMTP 后，邮箱验证与密码找回方可投递；备份数据库时
   必须同步备份 `AI_CONFIG_MASTER_KEY`，丢失该密钥将使已保存的 TOTP、SMTP 与 AI Provider 凭据无法解密。

2. **默认无 TLS。**
   Compose 不终结 HTTPS。明文暴露时 OAuth Bearer 令牌和登录凭据会在网络上可见，
   请务必在外层提供 HTTPS。

3. **搜索容量与语义质量仍需目标环境验收。**
   生产已接入 Meilisearch，PostgreSQL 只保留开发 fallback 与可重建 staging。
   正式发布前仍需按 ADR-0012 的 10 万页面口径复测吞吐、尾延迟、重建时间、
   模型下载和中文语义召回。

4. **限流为应用层 + Redis 固定窗口。**
   Redis 不可达时**放行**并记日志（可用性优先于严格限流），
   因此限流不能作为唯一的滥用防线。每个客户端 IP 的默认额度为：登录、注册及
   `/oauth/token` 令牌接口共 10 次/分钟，普通 API（含会话和 CLI 管理）1200 次/分钟，
   上传 3 次/分钟。429 返回向上取整的 `Retry-After`；前端保留已有会话并显示恢复
   时间，Session 自动重试遵循该响应头，只有实际 401 才按未登录处理。
   Nginx 用 `$remote_addr` 覆盖 API 和 Web 的 `X-Forwarded-For`，Web 的服务端
   请求继续传递清洗后的地址。一键部署只信任实际 app 网关及 Web IP，容器更新和
   失败回滚后刷新；其他拓扑留空则按直连对端计数。API 从右往左选择最近的非可信
   地址，畸形链回退直连对端，并统一 IPv6/IPv4 映射格式。
