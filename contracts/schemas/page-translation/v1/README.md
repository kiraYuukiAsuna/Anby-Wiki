# 页面翻译事件 v1

`page.translation_requested` 采用通用 Outbox envelope，其中 `aggregate_type` 为 `page`，`aggregate_id` 为源页面 ID，payload 遵循 `requested.schema.json`。

事件会固定源 Revision 与目标语言，并由 `page_translation.event_id` 指向当前有效的翻译请求。Worker 自动重试时沿用同一事件；人工触发重试则会替换事件 ID，使旧任务无法发布。创建译文页、发布译文与写入关联关系在同一领域事务内原子完成。已存在的译文不会自动覆盖更新。

接口契约详见 `contracts/openapi/openapi.yaml` 中的 `PageTranslations` 与 `/api/v1/pages/{id}/translations`。默认阅读语言属于账号级偏好设置，不影响源页面本身的语言字段。

导入回滚会在恢复页面的同一事务内清除未完成的活动翻译请求。Worker 提交译文时会在源页面锁内重新检查活动请求，若记录缺失或已被新事件替换则直接丢弃结果。删除任一语言版本的页面后，存活页面可重新建立新的翻译关联，被删页面的历史 Revision 仍予保留。
