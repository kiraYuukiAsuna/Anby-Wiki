# ADR-0028 单一运行时契约与 Outbox 租约隔离

- 状态为已接受
- 日期为 2026-12-26

## 决策

- 每次领取 Outbox 事件时分配新的租约 ID。续租、确认和失败回写都校验事件 ID、领取状态和租约 ID。死信重放会重置尝试次数，因此尝试次数不能标识持有者。处理器继续按稳定的事件 ID 幂等执行。
- 数据集视图的十种类型直接存入 `dataset_view.view_type`，排序与分组统一使用 `sorts` 和 `groups` 数组。通过一次性迁移转换已有数据，API、CLI 和 Web 同步升级。
- Yjs Presence 接受空心跳或含 `version: 1`、`anchor`、`head` 的光标。按钮只允许通知、插入块和 Webhook。移除已下线工作台的重定向、旧投影字段推断、旧调用方的隐式模型预算、单 Wiki 旧路由（`/api/v1/admin/users*`、`/api/v1/admin/ai-config*`）与旧服务包装方法，以及 CLI `x-anby-cli-only` 与前端/脚本遗留兼容层。
- OpenAPI 3.1 契约统一使用原生可空类型语法（`type: [T, "null"]`、`anyOf`、`enum` 含 `null`），移除 OpenAPI 3.0 `nullable: true` 转换逻辑。
- AI Kernel 使用 NDJSON v2，每行一条事件，并移除非 NDJSON 协议兜底。取消或断流时保留所有已完整收到的回执。

## 变更边界

本次按同步发布处理 AST v1 的按钮动作收缩，作为仅允许增量扩展规则的一次例外。现有修订不重写。数据集、表单、旧成员页及旧模型设置页的跳转入口与后端旧路由（`/api/v1/admin/users*`、`/api/v1/admin/ai-config*`）同步下线。成员管理统一使用 `/admin/members`（API `/api/v1/wiki/members*`），文档理解模型配置统一使用 `/account#document-understanding-model`（API `/api/v1/account/ai-config*`），批量审核入口位于 `/governance/review`。生产 Nginx 负责后端分流。

## 部署影响

升级前暂停写入并停止旧 Worker，检查当前页面、待处理提案和草稿中的停用动作，按业务意图修改后重新发布。历史修订和证据保持不可变，含停用动作的旧内容不能直接重新提交。先迁移再启动同版本 API、Worker、Web 和 CLI。生产环境只做前向修复。降级脚本仅用于隔离验证，旧客户端不能继续提交旧字段。
