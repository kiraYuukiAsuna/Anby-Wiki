# scripts 目录

日常开发与质量检查优先使用仓库根目录的 `make <target>`，运行 `make help` 可查看按职责分组的公共命令入口。

本目录存放 Makefile 背后的实现脚本，以及需由运维人员显式执行的生产运维脚本：

| 路径 | 职责 |
| --- | --- |
| `dev.sh` | 读取根 `.env`，探测依赖并启动 API、Worker、Web |
| `dev-pg.sh` | 管理免 Docker 的本地 PostgreSQL |
| `dev-probe.go` | `dev.sh` 使用的连接探测辅助程序 |
| `build-cli-downloads.sh` | 构建六个平台 `anby-wiki` CLI 下载包到 Web `public/downloads/cli`，供 `make cli-downloads` 与 `Dockerfile` 使用 |
| `check-*.sh` | 部署静态、迁移规范和密钥扫描检查（`check-deploy-config.sh`、`check-migrations.sh`、`check-secrets.sh`） |
| `perf-db.sh` | 重建独立性能基准数据库 |
| `search-acceptance.py`、`search-zh.json` | 在新建的隔离索引上执行三轮固定中文查询评估，完成后清理该索引 |
| `deploy.sh` | 生产部署、迁移、诊断和回滚入口 |
| `deploy-production.sh` | Linux/root 一键拉取、初始化、构建、部署、TLS 配置与验收；支持 `--no-pull` |
| `cleanup-production.sh` | 成功部署后清理旧业务镜像、退出容器、构建缓存与遗留部署备份 |
| `prepare-production.py` | 生成根 `.env`、随机机密与 `data/{postgres,rustfs,meilisearch,upload-tmp,worker-tmp}`、`Secret/` 目录；保留已有配置，发布标识取 Git SHA |
| `production_environment.py`、`production_environment_test.py` | dotenv 文件读取、公开配置校验、进程环境注入、宿主机 Nginx 精确代理 IP 刷新及其单元测试；不执行环境文件内容 |
| `production-common.sh` | 宿主机脚本共用的域名读取与 Compose 调用；不可单独执行 |
| `bootstrap-administrator.py` | 通过回环 API（`127.0.0.1:API_HOST_PORT`）初始化首个管理员并经 `/api/v1/wiki/members` 校验后关闭公开注册；生产入口随后授予该账号系统管理员权限，并将凭据写入 `Secret/` |
| `install-nginx.sh` | 安装 `bootstrap`/`production` 站点配置，失败自动恢复；`--render` 仅预览输出 |
| `enable-tls.sh` | 通过 Certbot 签发或复用证书、安装续期 hook 并启用 `certbot.timer` |
| `reload-nginx.sh` | 证书续期成功后校验配置并重载 Nginx，不申请证书 |
| `smoke-production.sh` | 验证实际 HTTPS、API 就绪状态、主页、Worker 与 Doctor；不写入业务数据 |
| `import-acceptance.py` | 按 JSON 语料清单执行真实导入，校验 Chunk、阶段与质量断言，并拒绝测试 Proposal |
| `backup/` | PostgreSQL 与对象存储的备份及恢复演练脚本 |

生产入口与 `backup/` 下的脚本会改动外部环境，因此未包装为日常 Make 目标。请按 `Deploy.md` 和 `Docs/runbooks/` 中的指引设置确认令牌后显式调用。日常一键部署不会调用 `backup/`，也不会创建 PostgreSQL、对象存储、环境文件或 Nginx 的持久化备份。

搜索性能基准必须使用 `wiki_perf_*` 前缀的数据库与索引。`cmd/perf` 在开启 `SEARCH_SEMANTIC_ENABLED=true` 并显式配置 `MEILI_EMBEDDER_NAME`、`MEILI_EMBEDDER_SOURCE`、`MEILI_EMBEDDER_MODEL` 后，会额外测试 8 并发下的关键词、混合、语义及过滤查询，报告输出到 `/tmp`。使用 `-search-only` 可复用已生成的性能数据库，重建搜索索引并执行查询压测；库名、标记、环境与确认值校验仍会照常生效。注意该命令测量的是批量索引耗时，不代表 Worker 逐页全量重建 Projection 的时间。中文检索质量回归命令如下：

```bash
python3 scripts/search-acceptance.py \
  --base-url http://127.0.0.1:7700 \
  --index wiki_perf_search_quality \
  --report /tmp/anby-search-quality.json
```

如需认证，请通过环境变量传入 `MEILI_API_KEY`。脚本会拒绝覆盖已有索引，并仅清理自身创建的临时索引；每轮、每类查询均要求语义 Recall@5 不低于 `0.90`、MRR 不低于 `0.75`。默认语料清单包含 24 篇合成技术短文与 48 条预设目标查询，未经独立人工复核，仅作固定回归基准，不能替代真实生产语料验收。

`import-acceptance.py` 从环境变量读取 `ANBY_ACCEPTANCE_IDENTIFIER` 与 `ANBY_ACCEPTANCE_PASSWORD`，通过 `/api/v1/auth/login` 获取 OAuth 2.0 Bearer Access Token 访问导入与治理接口，凭据不会落入输出报告。清单中的文件路径均相对清单文件所在目录解析：

```json
{
  "version": 1,
  "cases": [
    {
      "name": "complex-pdf",
      "file": "complex.pdf",
      "route_mode": "auto",
      "expected_statuses": ["succeeded", "action_required"],
      "expected_stages": {"parse": "succeeded", "plan": "succeeded"},
      "required_chunk_types": ["page", "table"],
      "minimum_pages": 2,
      "minimum_located_chunks": 1,
      "minimum_plan_routes": 2,
      "maximum_plan_routes": 3,
      "expected_route_action_counts": {"create": 2},
      "required_route_titles": ["Architecture", "Operations"]
    }
  ]
}
```

```bash
ANBY_ACCEPTANCE_IDENTIFIER='admin' \
ANBY_ACCEPTANCE_PASSWORD='...' \
python3 scripts/import-acceptance.py \
  --base-url https://wiki.example.com \
  --manifest /tmp/import-corpus/manifest.json \
  --report /tmp/import-acceptance.json
```

任务成功后生成的 Proposal 会由治理 API 自动拒绝，`action_required` 状态的任务会被取消，脚本绝不会批准或发布测试内容。针对预期失败的用例，可通过 `expected_error_code`、`require_source_version` 和 `expected_stages` 断言原子性；多页面导入计划则支持通过 `minimum_plan_routes`、`maximum_plan_routes`、`expected_route_action_counts`、`required_route_actions`、`required_route_titles` 与 `required_related_titles` 断言路由结构。
