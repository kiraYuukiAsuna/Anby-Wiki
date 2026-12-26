# CI 与质量门禁

工作流：`.github/workflows/ci.yml`。触发条件为 push / PR 到 `main`，以及手动
`workflow_dispatch`。同一 ref 的新运行会取消进行中的旧运行。

仓库维护 Go 单元/集成测试、AI Kernel pytest 与 Web 单元测试；需要独立数据库、对象存储、
Meilisearch、Redis 或多实例环境的完整全栈 E2E 按 `Deploy.md` 显式执行，不在每次 CI 中连接生产。
CI 同时覆盖静态分析、构建、契约生成物、数据库迁移、部署清单和安全扫描。

## 各 Job

| Job | 内容 | 本地复现 |
| --- | --- | --- |
| `backend` | 安装 `poppler-utils`、`go mod verify`、`gofmt -l backend contracts`、`go vet ./...`、`go test -count=1 ./...`、`go build ./...` | `make lint-go test-go build-go` |
| `ai-kernel` | Python 3.12、固定依赖与 Semantic Kernel、`pytest -q` | `make test-ai` |
| `web` | `npm ci`、`npm test`、`next typegen` 与 TypeScript `typecheck`、ESLint、Next.js `build` | `make test-web lint-web build-web` |
| `security` | `gitleaks`、`govulncheck`、`npm audit --omit=dev --audit-level=high` | `make security` |
| `deploy` | Shell 语法与部署静态检查，构建 `api`/`worker`/`web`/`cli`/`migrate`/`ai-kernel` 六个 OCI target 并校验非 root 用户与 healthcheck 元数据 | `make deploy-check` |
| `contracts` | OpenAPI 3.1 规范校验，重新生成 TypeScript 客户端并校验 `contracts/generated/typescript` 无 Git diff（Go 端经 `contracts/embed.go` 直接嵌入权威文件） | `make gen-check`（需 JDK 21+） |
| `migrations` | 迁移文件命名与连续性校验，并在空 PostgreSQL 17 上执行全量 `up → down → up` 及版本核验，再验证 Outbox 重领、导入重试与翻译事务 | `make migration-check`、`make migrate-up`、`go run ./cmd/migrate down N` |

## 迁移文件规范

`make migration-check` 检查：

- 命名为 `{seq}_{name}.up.sql` / `{seq}_{name}.down.sql`；
- up/down 成对且名称一致；
- 六位序号从 `000001` 连续无跳号；
- 名称为非空小写蛇形；
- 除 `README.md` 外不存在游离文件。

CI 的 `migrations` Job 另起 PostgreSQL 17，对空库真实执行 `up → down → up`，
每一步读取迁移版本；`down` 步数由迁移文件数量确定。本地可通过 `.env` 指向自备
PostgreSQL 后运行 `make migrate-up`；完整回滚只在隔离测试库执行。

## 部署配置门禁

`make deploy-check` 检查全部 Shell 语法、Dockerfile target、non-root 用户、
Compose 只读根文件系统、capability drop、`no-new-privileges`、环境模板完整性和
`MIGRATION_EXPECTED_VERSION` 同步状态。Docker daemon 可用时追加 `docker compose config --quiet`。

GitHub Actions 的 `deploy` Job 进一步构建 `api`、`worker`、`web`、`cli`、`migrate`、`ai-kernel`
六个 OCI target，并检查运行用户（`10001:10001`、`10002:10002`、`node`）与 healthcheck 元数据。
本地没有 Docker 时，静态检查仍可运行，但不能替代 CI 的真实镜像构建。

## 安全门禁

工具版本固定在根 `Makefile` 与 CI 中。`npm audit --omit=dev --audit-level=high`
以 production high/critical 为阻断条件，不使用 `--force` 自动执行破坏性降级。
`gitleaks` 仅精确豁免 `.next` 本地生成目录与环境模板中的字面占位值。

## 失败排查

1. `backend`：确认本机已安装 Poppler（`pdfinfo`/`pdftotext`/`pdftoppm`），运行 `make lint-go test-go build-go`。
2. `ai-kernel`：运行 `make test-ai`（首次先执行 `make bootstrap` 初始化 Python 3.12 虚拟环境）。
3. `web`：运行 `make test-web lint-web build-web`。
4. `contracts`：修改 `contracts/openapi/openapi.yaml` 后运行 `make gen-client`（或 `make gen-check`）并提交生成物。
5. `migrations`：先运行 `make migration-check`，再对隔离空库验证 `up → down → up`。
6. `deploy`：运行 `make deploy-check`；OCI 构建问题不得通过改为 root 或移除 healthcheck 规避。
7. `security`：按扫描报告升级最小兼容版本，不降低审计级别。

一次性执行本地提交前检查：`make check`（执行 Go/Web 静态检查、Web 单测、构建、迁移与部署静态门禁）。
一次性执行完整本地等价 CI：`make ci`（依次执行 `make test`、`make check`、`make gen-check` 与 `make security`）。
