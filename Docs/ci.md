# CI 与质量门禁

工作流定义位于 `.github/workflows/ci.yml`，在推送或提 PR 至 `main` 时自动触发，也支持手动执行 `workflow_dispatch`。同一 ref 触发新流水线时会自动取消进行中的旧运行。

仓库内维护 Go 单元/集成测试与 AI Kernel `pytest`；依赖独立数据库、对象存储、搜索引擎、Redis 或真实浏览器登录态的全栈 E2E 仍按 Runbook 显式触发，不在常规 CI 中连接生产环境。此外，CI 全程覆盖静态分析、构建、契约校验、迁移验证、部署清单检查与安全扫描。

## 各 Job

| Job | 内容 | 本地复现 |
| --- | --- | --- |
| `backend` | `go mod verify`、`gofmt`、`go vet ./...`、`go test ./...`、`go build ./...` | `make test-go lint-go build-go` |
| `ai-kernel` | Python 3.12、锁定依赖、`pytest` | `make test-ai` |
| `web` | `npm ci`、TypeScript 类型检查、ESLint、Next.js 构建 | `make lint-web build-web` |
| `security` | `gitleaks`、Go module 校验、`govulncheck`、`npm` 生产依赖审计 | `make security` |
| `contracts` | OpenAPI 3.1 规范校验，以及权威 Schema 与 Go 内嵌副本的字节级防漂移检查 | `make contracts-check`（OpenAPI 校验需 JDK） |
| `client-drift` | 重新生成 TypeScript 客户端并校验 Git diff 为空 | `make gen-check` |
| `migrations` | 迁移文件规范检查，并在空 PostgreSQL 17 上实跑 `up → 完整 down → 再次 up`，逐步核对版本号 | `make migration-check`、`make migrate-up`、`go run ./cmd/migrate down N` |
| `deploy` | Shell 语法检查、Dockerfile/Compose 静态检查、OCI target 构建与运行元数据核验 | `make deploy-check` |

## 迁移文件规范

`make migration-check` 校验以下规则：

- 文件命名严格遵循 `{seq}_{name}.up.sql` 与 `{seq}_{name}.down.sql`；
- `up` 与 `down` 成对出现且名称完全一致；
- 六位数字序号从 `000001` 起严格连续，不允许跳号；
- 名称为非空小写蛇形（`snake_case`）；
- 除 `README.md` 外不存在任何游离文件。

CI 的 `migrations` Job 会拉起全新 PostgreSQL 17 实例，对空库依次执行 `up → down → up` 并逐阶段核验版本号（`down` 步数由迁移文件总数决定）。本地开发可将 `.env` 指向自备 PostgreSQL 后执行 `make migrate-up`；完整 `down` 回滚仅限隔离测试库运行。

## 部署配置门禁

`make deploy-check` 统一检查全部 Shell 语法、Dockerfile target、非 root 运行用户、Compose 只读根文件系统、capability 剥离、`no-new-privileges`、环境模板完整性以及迁移版本同步。若本机 Docker daemon 可用，还会追加 `docker compose config --quiet` 校验。

GitHub Actions 的 `deploy` Job 会进一步构建 `api`、`worker`、`web`、`migrate` 四个 OCI target，并校验运行用户与 healthcheck 元数据。本地缺少 Docker 时仍可运行静态检查，但不能替代 CI 中的真实镜像构建。

## 安全门禁

安全扫描工具版本统一锁定在根目录 `Makefile` 与 CI 配置中。`npm audit --omit=dev --audit-level=high` 仅以生产依赖的 high/critical 漏洞作为阻断门槛，严禁使用 `--force` 自动执行破坏性降级。`gitleaks` 仅豁免 `.next` 本地构建产物目录。

## 失败排查

1. `backend`：运行 `make lint-go build-go` 定位格式、静态检查或编译问题。
2. `web`：运行 `make lint-web build-web` 排查类型、Lint 或构建报错。
3. `client-drift`：运行 `make gen-check` 重新生成客户端并提交变更。
4. `contracts`：运行 `make contracts-check`；务必先修改权威 Schema，再同步 Go 内嵌副本。
5. `migrations`：先运行 `make migration-check`，再针对空库运行 `make migrate-up`。
6. `deploy`：运行 `make deploy-check`；遇到 OCI 构建失败时，严禁通过改回 root 用户或移除 healthcheck 来规避。
7. `security`：根据漏洞报告升级至最小兼容安全版本，不得下调审计级别。

如需在本地一次性执行等价全套门禁，运行 `make ci`（`make check` 不包含测试；`make ci` 会先跑 `make test`，再依次执行构建、生成物漂移校验与安全扫描）。
