# Anby Wiki CLI

`anby-wiki` 是 Anby Wiki 的 Go CLI。它保留面向 Agent 的单 JSON envelope
输入输出，同时提供面向人工使用的普通命令行封装。两种模式共用同一个执行入口：
HTTP 能力仍以 OpenAPI `operationId` 覆盖，Yjs 协作 WebSocket 仍由专用 action 覆盖。

## 下载与安装

登录站点后打开 `/settings/cli`，在「下载 CLI」选择平台。下载文件由本站 Web
服务提供，支持 macOS、Windows、Linux 的 amd64/arm64，均为 tar.gz 压缩包。
解压后运行 `./anby-wiki --help`（Windows 为 `.\anby-wiki.exe --help`），
也可以将程序放入 PATH 目录。下载区域提供版本与 SHA-256 校验文件。

生产 Web 镜像构建时自动从同一份源码编译六个平台产物，版本采用构建参数
`VERSION`，随 Web 镜像发布或回滚。静态下载路径为
`/downloads/cli/anby-wiki-<darwin|linux|windows>-<amd64|arm64>.tar.gz`，
下载无需 Token；使用 API 仍需授权。macOS 包未签名或公证。

本地开发先运行 `make cli-downloads`（可设置 `VERSION`），再启动 Web。
下载产物不提交到 Git。

## 构建与安装

```sh
make cli-build
# 产物：bin/anby-wiki

make cli-install
# 安装到当前 Go bin
```

## 人类命令模式

直接传入子命令时，CLI 会按普通命令行参数解析，并默认输出更适合终端阅读的内容：

```sh
bin/anby-wiki --help
bin/anby-wiki version
bin/anby-wiki auth login --base-url https://anbywiki.example.com
bin/anby-wiki auth exchange anby_ac_... --base-url https://anbywiki.example.com
bin/anby-wiki auth status
bin/anby-wiki operations list --tag pages --search page
bin/anby-wiki describe create-page
bin/anby-wiki collaboration run --page-id 0198... --client-id 0198...
bin/anby-wiki get-page-by-id --id 0198... --content-mode html
```

所有 OpenAPI operation 都可以用 kebab-case 命令名直接调用，也可以显式通过 `call` 调用：

```sh
bin/anby-wiki create-page \
  --namespace main \
  --title 'CLI Created Page' \
  --language zh-Hans \
  --content-model block-v1

bin/anby-wiki call create-import-upload-job \
  --title '导入资料' \
  --route-mode auto \
  --file file=/absolute/path/source.pdf \
  --timeout 600
```

常用参数：

- `--base-url URL`：覆盖配置中的服务地址；
- `--config PATH`：覆盖本地配置文件路径；
- `--timeout SECONDS`：覆盖请求超时；
- `--json`：人类命令也输出完整 JSON envelope；
- `--path key=value`、`--query key=value`、`--header key=value`：显式设置请求部分；
- `--param key=value`：按 OpenAPI 参数定义自动放入 path/query/header；
- `--field key=value`：设置顶层 JSON 或 multipart body 字段；
- body 顶层字段也可直接写成同名 flag，例如 `--title 'CLI Created Page'`；
- `--body '{...}'`、`--body @file.json`、`--body-file file.json`：使用完整 JSON body；
- `--file key=PATH`：设置 multipart 文件字段。

operation 的 path/query/header 参数也可以直接写成同名 flag，例如
`--id PAGE_ID`、`--content-mode html`。需要查看参数和 body schema 时使用：

```sh
bin/anby-wiki describe create-page
```

## JSON Agent 模式

不传子命令时，CLI 进入 JSON Agent 模式：每次读取一个 JSON 对象，并仅向 stdout 输出一个 JSON 结果。可从
stdin 读取，也可用 `--input request.json`。JSON 协议帮助使用 `{"action":"help"}`：

```sh
printf '%s\n' '{"action":"help"}' | bin/anby-wiki
printf '%s\n' '{"action":"version"}' | bin/anby-wiki
bin/anby-wiki --input request.json
```

成功与失败使用同一个 envelope：

```json
{
  "ok": true,
  "action": "operation.call",
  "data": {},
  "meta": {
    "operation_id": "getSession",
    "http_status": 200,
    "request_id": "..."
  }
}
```

```json
{
  "ok": false,
  "action": "operation.call",
  "error": {
    "code": "validation_failed",
    "message": "request validation failed: ..."
  }
}
```

进程成功退出码为 `0`，输入/契约错误为 `2`，远端或运行错误为 `1`。

## 测试

CLI action、全部 OpenAPI HTTP operation、multipart、二进制响应和协作 WebSocket 的本地
回归：

```sh
cd backend
go test ./internal/wikicli ./internal/clicontract -count=1
go test -race ./internal/wikicli ./internal/clicontract -count=1
```

在独立 API 环境中，用一次性测试 Token 逐个经过 CLI transport 调用全部 operation：

```sh
cd backend
CLI_E2E_BASE_URL=http://127.0.0.1:14545 \
CLI_E2E_TOKEN='<oauth-access-token>' \
go test ./internal/wikicli \
  -run '^TestAllOperationsAgainstAPI$' -count=1 -v
```

该测试会创建、修改和查询数据，并可配合专用测试 Token 执行完整回归。只能使用独立 database、bucket、Meilisearch index、Redis DB 和专用
测试 Token，禁止指向生产数据。

## 授权（OAuth 2.0）

`anby-wiki` 统一使用内置 OAuth 2.0 公共客户端 `anby-cli`，支持两种授权方式，签发的 ES256 JWT Access Token（默认 8 小时）与 Refresh Token（默认 7 天）有效期遵循系统管理台 `/admin` 配置，CLI 在 Access Token 临近过期时自动通过 `POST /oauth/token`（`grant_type=refresh_token`）轮换续期：

### 方式一：浏览器 OAuth 2.0 PKCE 登录（推荐）

```sh
bin/anby-wiki auth login --base-url https://anbywiki.example.com [--client-id anby-cli] [--scope ...]
```

CLI 启动本机回环回调端口（RFC 8252）并生成 PKCE S256 参数，打开 `/oauth/authorize` 授权确认页；在浏览器确认授权（可选绑定本人或机器 Actor）后自动通过 `POST /oauth/token` 兑换并保存 Access Token 与 Refresh Token。支持 `--client-id` 与 `--scope` 覆盖默认客户端或权限范围。

### 方式二：手动一次性授权码兑换（无浏览器/远程环境）

1. 浏览器登录站点并打开 `/settings/cli`。
2. 选择绑定身份并输入 Agent 名称，生成 10 分钟有效的一次性 OAuth 授权码（`anby_ac_...`）。
3. 通过 CLI 兑换（底层调用 `POST /oauth/token`，`redirect_uri=urn:ietf:wg:oauth:2.0:oob`）：

```json
{
  "action": "auth.exchange",
  "base_url": "https://anbywiki.example.com",
  "code": "anby_ac_..."
}
```

默认把 Token 与过期元数据保存到系统用户配置目录：

- macOS：`~/Library/Application Support/anby-wiki/cli.json`
- Linux：`~/.config/anby-wiki/cli.json`
- Windows：`%AppData%\anby-wiki\cli.json`

macOS 和 Linux 新建配置目录使用 `0700`，凭据文件使用 `0600`。Windows 在创建文件时设置仅允许当前用户访问的受保护 DACL。指定自定义路径时，请选择本人控制的目录，CLI 不修改已有目录的权限。

可用环境变量覆盖：

- `ANBY_WIKI_CONFIG`
- `ANBY_WIKI_BASE_URL`
- `ANBY_WIKI_TOKEN`

保存的凭据仅用于对应的站点地址。覆盖地址后不会将原站点的访问令牌或刷新令牌发送到新站点。显式设置 `ANBY_WIKI_TOKEN` 时只使用该令牌，退出时保留磁盘中的其他凭据。轮换刷新令牌前会检查配置目录，写入失败返回 `config_write_failed`。

授权码只能兑换一次；服务端仅保存授权码与 Refresh Token 的 SHA-256，并在每次 API 请求时实时校验 Access Token 签名、撤销状态、OAuth Scope 及所属 Actor 的实时 RBAC/PageProtection 权限。后台撤销、账号停用或角色撤销立即生效。

机器身份先在 `/governance/ai-trust` 的「创建机器 Actor」填写名称，选择 `ai` 或
`import`。创建者必须是当前 Wiki 的活跃真人管理员；新 Actor 默认
`untrusted/100%`。随后在 `/settings/cli` 的「绑定身份」选择它并兑换授权码，CLI
无需另外传入 Actor ID。`auth.status`、`config.show` 和授权记录均显示实际绑定的
`actor_id`、`actor_type` 与 `wiki_id`，机器 Proposal 的 `created_by` 使用该 Actor。

机器身份只可读取所属 Wiki、创建和提交自己的 Proposal，不继承创建者的管理、
直接编辑、审核或 Apply 权限。默认机器提案最终必须真人审核；Full Access 仅对导入提案
自动批准并由 Worker 应用。信任与抽样策略记录复核标记，抽样使用完整 Proposal ID
的哈希，重试不会改变结果。

只有创建者账号可以签发和管理机器凭证；所属 Wiki 的真人管理员可以启用或停用
Actor。停用撤销全部 Token 并清除待兑换授权码，重新启用须重新授权，旧凭证不会
恢复。每次兑换和 API 调用都检查机器、所属账号及创建者管理员权限。
删除管理账号会永久停用其机器 Actor、撤销凭证并保留历史署名，同时在删除审计日志中记录相关机器 ID。
普通 Web 导入可在「提案作者」中选择本人拥有、当前 Wiki 内启用的 `ai/import`
Actor。省略选择时继续使用真人作者；选定后，最终 Proposal 使用机器身份，任务和
来源操作仍归真人发起者，发起者可读取生成的提案。重试、确认和重新规划保留作者；
停用或失去绑定权限时阻止后续生成/提交，恢复后可重试，已有提案仍可由真人审核与应用。

## HTTP Operation

列出能力：

```json
{"action":"operations.list"}
```

按标签或关键字过滤：

```json
{"action":"operations.list","tag":"knowledge","search":"entity"}
```

查看输入、响应 Schema：

```json
{"action":"operation.describe","operation_id":"createPage"}
```

调用 operation：

```json
{
  "action": "operation.call",
  "operation_id": "createPage",
  "body": {
    "namespace": "main",
    "title": "Agent 创建的页面",
    "language": "zh-Hans",
    "content_model": "block-v1"
  }
}
```

路径、查询和请求头分别放入 `path`、`query`、`headers`：

```json
{
  "action": "operation.call",
  "operation_id": "getPageSection",
  "path": {
    "id": "0198...",
    "section_key": "0198..."
  }
}
```

```json
{
  "action": "operation.call",
  "operation_id": "createProposal",
  "headers": {
    "Idempotency-Key": "0198..."
  },
  "body": {
    "target_type": "wiki",
    "risk_level": "medium"
  }
}
```

CLI 会在发请求前按 OpenAPI 校验路径参数、query、header、JSON body 或 multipart
字段，并在收到 JSON 后校验对应状态码的响应 Schema。未知字段、缺少必填项、非法
UUID/枚举/范围不会发到服务器。

## 文件与二进制

上传使用 `files`，值是本地路径：

```json
{
  "action": "operation.call",
  "operation_id": "createImportUploadJob",
  "headers": {
    "Idempotency-Key": "0198..."
  },
  "body": {
    "title": "导入资料",
    "route_mode": "auto"
  },
  "files": {
    "file": "/absolute/path/source.pdf"
  },
  "timeout_seconds": 600
}
```

非 JSON 响应统一放进 base64：

```json
{
  "encoding": "base64",
  "content": "...",
  "size_bytes": 1234
}
```

## 协作 WebSocket

`collaboration.run` 恢复指定 Page 的 WorkingDocument，并可顺序发送 update、
Presence 或 snapshot。Yjs bytes 必须用 base64。

人类命令模式：

```sh
bin/anby-wiki collaboration run \
  --page-id 0198... \
  --client-id 0198... \
  --last-sequence 0

bin/anby-wiki collaboration run \
  --page-id 0198... \
  --client-id 0198... \
  --last-sequence 12 \
  --message '{"type":"presence","cursor":{}}'
```

复杂消息数组可以通过 `--messages @messages.json` 传入。

恢复：

```json
{
  "action": "collaboration.run",
  "page_id": "0198...",
  "client_id": "0198...",
  "last_sequence": 0
}
```

发送幂等 update：

```json
{
  "action": "collaboration.run",
  "page_id": "0198...",
  "client_id": "0198...",
  "last_sequence": 12,
  "messages": [
    {
      "type": "update",
      "update_id": "0198...",
      "data_base64": "..."
    },
    {
      "type": "presence",
      "cursor": {
        "version": 1,
        "anchor": { "block_id": "0198a1b2-c3d4-7e5f-8a9b-0c1d2e3f4a01", "offset": 2 },
        "head": { "block_id": "0198a1b2-c3d4-7e5f-8a9b-0c1d2e3f4a01", "offset": 5 }
      }
    }
  ]
}
```

无选区时发送空对象 `{}`。选区使用 v1 字符光标，偏移量以 UTF-16 代码单元计，详见[协作协议](../contracts/schemas/collaboration/v1/README.md)。

输出中的 snapshot/update 同样以 base64 表示，并包含 durable sequence。

## 凭据状态与撤销

```json
{"action":"auth.status"}
```

撤销当前 OAuth 授权（调用 `POST /oauth/revoke` 吊销 Refresh/Access Token）并删除本地凭据：

```json
{"action":"auth.logout"}
```

网页 `/settings/cli` 与 `/account` 也可撤销任意已签发 OAuth 授权。Refresh Token 与授权码明文在签发后不会由服务端再次返回。
