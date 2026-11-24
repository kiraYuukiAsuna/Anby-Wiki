# ADR-0017：生产机密统一写入部署环境文件

- 状态：已接受
- 日期：2026-07-27

## 背景

ADR-0016 采用 Compose file secrets 搭配 `*_FILE` 环境变量注入生产机密，需要额外维护 `SECRETS_DIR`、五个独立机密文件以及容器入口转换脚本。鉴于当前部署仍处于封闭早期阶段，为降低环境准备与日常维护成本，决定改用单一部署环境文件统一管理配置与机密。

## 决策

- 将 `POSTGRES_DB`、`POSTGRES_USER`、`POSTGRES_PASSWORD`、`S3_ACCESS_KEY`、`S3_SECRET_KEY` 直接写入仓库外的 `DEPLOY_ENV_FILE`。
- 通过 `docker compose --env-file` 将上述变量注入对应容器环境。
- 移除 Compose `secrets` 声明、`*_FILE` 转换逻辑及 `container-entrypoint`。
- `deploy.sh` 在执行任何生产变更前，校验上述必填变量非空，并拒绝权限允许 group/other 读取的环境文件。
- 环境文件保持 Shell 兼容的 `KEY=VALUE` 格式，严禁提交进 Git 仓库，也严禁输出至日志或工单。
- Compose 基于 `POSTGRES_*` 自动拼接内部 `DATABASE_URL`，避免重复存放数据库密码。

## 影响

- 部署运维只需保护与更新单个文件，流程显著简化。
- 机密会注入容器环境变量，具备 Docker 管理权限的人员可通过 `docker inspect` 读取。相比文件挂载其暴露面更大，属于当前阶段明确接受的安全权衡。
- 环境文件一旦泄露等同于数据库与对象存储凭据同时沦陷，必须严格设置 `0600` 权限、收紧宿主机访问面，并在疑似泄露时整体轮换。
- 本决策仅取代 ADR-0016 第 6 节；账号认证体系仍由 ADR-0019 定义。
- AI Provider 密钥的环境变量注入已被 ADR-0021 取代，部署环境文件现仅保留 AI 配置加密主密钥与 Sidecar 内网令牌。
