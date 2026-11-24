# Anby Wiki CLI

`anby-wiki` 是 Anby Wiki 的 Go 命令行客户端。它既支持面向 Agent 的单 JSON 协议模式，也提供适合日常终端使用的命令行封装。两种模式共用同一套执行引擎：HTTP 接口由 OpenAPI `operationId` 驱动，Yjs 实时协作 WebSocket 则通过专用 action 调用。

## 下载与安装

登录站点后打开 `/settings/cli`，在「下载 CLI」中选择对应平台即可获取预编译包。安装包由站点 Web 服务直接提供，覆盖 macOS、Windows 与 Linux 的 `amd64` / `arm64` 平台，均为 `.tar.gz` 压缩包。解压后可直接执行 `./anby-wiki --help`（Windows 为 `.\anby-wiki.exe --help`），也可将其加入 `PATH`。页面同时提供版本号与 SHA-256 校验文件。

构建生产 Web 镜像时，会自动从同一份源码交叉编译六个平台的二进制产物，版本号取自构建参数 `VERSION`，并随 Web 镜像一起发布或回滚。静态下载地址为 `/downloads/cli/anby-wiki-<darwin|linux|windows>-<amd64|arm64>.tar.gz`，下载本身无需 Token，调用 API 仍需完成授权。注：macOS 包未经苹果签名或公证。

本地开发时可先运行 `make cli-downloads`（可按需传入 `VERSION`）再启动 Web；生成的下载产物不会提交到 Git。

## 本地构建

```sh
make cli-build
# 产物：bin/anby-wiki

make cli-install
# 安装到当前 Go bin
```

## 命令行模式

直接传入子命令时，CLI 会按常规参数解析，并默认输出便于终端阅读的格式：

```sh
bin/anby-wiki --help
bin/anby-wiki version
bin/anby-wiki auth exchange anby_code_... --base-url https://anbywiki.example.com
bin/anby-wiki auth status
bin/anby-wiki operations list --tag pages --search page
bin/anby-wiki describe create-page
bin/anby-wiki collaboration run --page-id 0198... --client-id 0198...
bin/anby-wiki get-page-by-id --id 0198... --content-mode html
```

`describe create-page`、`create-page --help` 与 `call create-page --help` 都会直接展示该操作的详细文档（无需加 `--json`），包括参数位置、类型、必填项，以及请求体字段的说明、枚举、默认值、示例与约束。请求体按 `$.title`、`$.items[].name` 等路径展开，必填标记相对于所属对象，`oneOf` / `anyOf` / `allOf` 分支会分别列出，递归引用保留 `$ref`。响应部分显示状态码与内容类型，完整响应 Schema 可通过 `describe ... --json` 查看。

顶层字段可以直接写作 `--title '页面标题'` 或 `--field 'title=页面标题'`；当字段名与 CLI 选项或接口参数重名时，用 `--field` 显式指定请求体字段。嵌套对象和数组可通过 `--body @request.json` 或 `--field 'metadata={"key":"value"}'` 传入（点号路径不会自动构建嵌套对象）。`format=binary` 文件字段使用 `--file field=/absolute/path/file` 上传。这些帮助与查询命令仅读取本地内嵌契约，不会向服务端发请求。

所有 OpenAPI operation 都可以直接用 kebab-case 命令名调用，也可以显式通过 `call` 执行：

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
- `--timeout SECONDS`：覆盖请求超时时间；
- `--json`：在命令行模式下同样输出完整的 JSON envelope；
- `--path key=value`、`--query key=value`、`--header key=value`：显式指定路径、查询或请求头参数；
- `--param key=value`：按 OpenAPI 定义自动归入 path / query / header；
- `--field key=value`：设置顶层 JSON 或 multipart body 字段；
- body 顶层字段也可直接作为同名 flag 传入，例如 `--title 'CLI Created Page'`；
- `--body '{...}'`、`--body @file.json`、`--body-file file.json`：传入完整 JSON 请求体；
- `--file key=PATH`：设置 multipart 上传文件字段。

operation 的 path / query / header 参数同样支持直接写作同名 flag，例如 `--id PAGE_ID`、`--content-mode html`。随时可用以下命令查看参数与请求体 Schema：

```sh
bin/anby-wiki describe create-page
```

## JSON Agent 模式

不传子命令时，CLI 每次从标准输入（或 `--input request.json`）读取一个 JSON 对象，并仅向 `stdout` 输出一个 JSON 结果。查看 JSON 协议帮助可执行 `{"action":"help"}`：

```sh
printf '%s\n' '{"action":"help"}' | bin/anby-wiki
printf '%s\n' '{"action":"version"}' | bin/anby-wiki
bin/anby-wiki --input request.json
```

成功与失败共用同一套 envelope 结构：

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

退出码约定：成功为 `0`，输入或契约校验错误为 `2`，远端或运行期错误为 `1`。

## 测试

运行 CLI action、183 个 HTTP operation、multipart 上传、二进制响应与协作 WebSocket 的本地回归测试：

```sh
cd backend
go test ./internal/wikicli ./internal/clicontract -count=1
go test -race ./internal/wikicli ./internal/clicontract -count=1
```

在独立的测试 API 环境中，可用一次性测试 Token 通过 CLI transport 逐个验证所有 operation：

```sh
cd backend
CLI_E2E_BASE_URL=http://127.0.0.1:14545 \
CLI_E2E_TOKEN='anby_token_...' \
go test ./internal/wikicli \
  -run '^TestAllOperationsAgainstAPI$' -count=1 -v
```

该端到端测试会真实创建、修改和查询数据，并在最后调用 `revokeCurrentCLIToken` 撤销本次测试 Token。请务必在完全隔离的数据库、对象存储桶、Meilisearch 索引与 Redis DB 中使用专用测试 Token 运行，严禁指向生产环境。

## 授权

1. 在浏览器登录站点。
2. 打开 `/settings/cli`。
3. 选择绑定身份，填写 Agent 名称与 Token 有效期，生成一次性授权码。
4. 在 10 分钟内完成兑换：

```json
{
  "action": "auth.exchange",
  "base_url": "https://anbywiki.example.com",
  "code": "anby_code_..."
}
```

兑换后的 Token 默认保存在系统用户配置目录：

- macOS：`~/Library/Application Support/anby-wiki/cli.json`
- Linux：`~/.config/anby-wiki/cli.json`

目录权限设为 `0700`，文件权限设为 `0600`。也可通过以下环境变量覆盖：

- `ANBY_WIKI_CONFIG`
- `ANBY_WIKI_BASE_URL`
- `ANBY_WIKI_TOKEN`

授权码仅限兑换一次，服务端只保存授权码与 Token 的 SHA-256 哈希。绑定本人身份时，权限沿用该个人账号的 RBAC 与页面保护规则；在后台撤销 Token、停用账号或调整角色后会立即生效。

如需绑定机器身份，先在 `/governance/ai-trust` 的「创建机器 Actor」中填写名称并选择 `ai` 或 `import`。创建者须为当前 Wiki 的活跃管理员；新创建的机器 Actor 默认处于 `untrusted / 100%` 策略。随后在 `/settings/cli` 的「绑定身份」中选中该 Actor 并兑换授权码，CLI 调用时无需再手工传 Actor ID。`auth.status`、`config.show` 与授权记录都会展示实际绑定的 `actor_id`、`actor_type` 和 `wiki_id`，机器提交的 Proposal 也会以该 Actor 作为 `created_by`。

机器身份只能读取所属 Wiki，并创建、提交自己的 Proposal，不继承创建者的管理、直接编辑、审核或应用权限。默认情况下，机器提案仍须人工审核；仅当策略设为 `Full Access` 时，导入提案才会自动批准并由 Worker 应用。信任与抽样策略会记录复核标记，抽样依据完整 Proposal ID 的哈希计算，重试不会改变抽样结果。

仅创建者账号能为该机器 Actor 签发和管理凭证；所属 Wiki 的任意管理员均可启用或停用该 Actor。停用后会立即撤销全部 Token 并作废待兑换授权码，重新启用后须重新授权，旧凭证不会恢复。每次兑换授权码与 API 调用都会校验机器 Actor 状态、所属账号及创建者的管理员权限。删除管理账号会永久停用其名下机器 Actor、撤销全部凭证并保留历史署名，同时在删除审计中记录关联的机器 ID。在 Web 端发起普通导入时，可在「提案作者」中选择自己名下且当前 Wiki 内已启用的 `ai` / `import` Actor；不选则默认使用个人账号。选定后，最终生成的 Proposal 归属该机器身份，导入任务与来源操作仍记在发起人名下，发起人可正常查看生成的提案。重试、确认和重新规划都会沿用原定作者；若机器被停用或失去绑定权限，后续生成与提交将被拦截，恢复后可重试，已有提案仍可由人工审核并应用。

## HTTP Operation

列出全部可用接口：

```json
{"action":"operations.list"}
```

按标签或关键词筛选：

```json
{"action":"operations.list","tag":"knowledge","search":"entity"}
```

查看输入与响应 Schema：

```json
{"action":"operation.describe","operation_id":"createPage"}
```

调用具体 operation：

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

路径、查询与请求头参数分别放入 `path`、`query` 和 `headers`：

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

CLI 在发出请求前会依据 OpenAPI 校验路径参数、`query`、`headers`、JSON body 及 multipart 字段，并在收到 JSON 响应后按对应状态码校验返回 Schema。存在未知字段、缺少必填项或 UUID / 枚举 / 数值范围不合法的请求会在本地直接拦截，不会发往服务端。

## 文件上传与二进制响应

上传文件使用 `files` 字段，值为本地文件路径：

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

非 JSON 响应统一编码为 base64 返回：

```json
{
  "encoding": "base64",
  "content": "...",
  "size_bytes": 1234
}
```

## 协作 WebSocket

`collaboration.run` 用于恢复指定页面的 `WorkingDocument`，并按顺序发送 `update`、`presence` 或 `snapshot`。所有 Yjs 二进制数据均须经过 base64 编码。

命令行模式：

```sh
bin/anby-wiki collaboration run \
  --page-id 0198... \
  --client-id 0198... \
  --last-sequence 0

bin/anby-wiki collaboration run \
  --page-id 0198... \
  --client-id 0198... \
  --last-sequence 12 \
  --message '{"type":"presence","cursor":{"block_id":"0198...","selection":"text"}}'
```

批量或复杂消息数组可通过 `--messages @messages.json` 传入。

恢复会话：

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
        "block_id": "0198...",
        "selection": "text"
      }
    }
  ]
}
```

输出中的 `snapshot` 与 `update` 同样以 base64 表示，并附带持久化序号（durable sequence）。

## 凭据状态与撤销

查看当前授权状态：

```json
{"action":"auth.status"}
```

撤销当前 Token 并删除本地保存的明文：

```json
{"action":"auth.logout"}
```

也可在网页端 `/settings/cli` 随时撤销任意已签发的 Token。Token 明文仅在授权码兑换时返回一次，之后服务端不再提供查看。
