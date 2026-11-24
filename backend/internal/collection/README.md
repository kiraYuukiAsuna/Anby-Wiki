# collection — Manual/Rule Collection 领域服务

`collection` 是 Collection 定义与物化 Membership 的唯一权威写入入口。HTTP 层在当前登录 Wiki 范围内暴露列表、详情与成员查询；所有写入操作均由领域服务校验 Actor、Wiki 边界、规则引用与来源 Revision 后，在单个事务内完成。

## 模型与不变量

- Collection 仅支持 `manual` 与 `rule` 两种类型；`manual` 类型的 `query_json` 必须为空。
- Rule v1 仅支持 `entity_type` 与 `claim_exists` 条件，遇到未知字段、版本、实体类型或 Property 一律拒绝。
- `manual` 成员可指向同 Wiki 内处于 active 状态的 Page 或 Entity；`rule` 成员仅指向 Entity。
- 每条 Membership 均记录稳定的 `sort_key`、`source_type` 以及同 Wiki 下已发布的 `source_revision_id`。
- `rule` 集合重建在锁定 Collection 行后全量替换成员，重复执行幂等，并移除不再匹配规则的旧成员。
- 查询路径只读取 `collection_membership` 表，禁止在请求期扫描 AST 或执行任意动态查询。

## 分页

Collection 列表按 `(title, id)` 排序，Membership 列表按 `(sort_key, member_type, target_id)` 排序。游标采用 URL-safe Base64 编码的内部键；若缺少字段、UUID 为空、成员类型未知或编码非法，统一返回 `ErrInvalidCursor`。
