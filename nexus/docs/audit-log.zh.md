# 管理审计日志

中文 | [English](audit-log.md)

租户与平台 API 上的管理类写操作记录在 `platform.audit_logs` 中，用于回答「谁在什么时候改了什么、改之前是什么样」。

## 记录内容

`/admin` 与 `/platform` 下所有已鉴权的写请求（`POST`、`PUT`、`PATCH`、`DELETE`）由审计中间件兜底记录；登录、网关测试与文件下载路由跳过。
处理器没有显式记录更具体的条目时，中间件写入一条通用记录（`http:<METHOD> <路由>`），以脱敏后的 JSON 请求体作为 `after`，
响应状态记为 `ok` / `error`。

高风险处理器会通过 `audit.Record` 写入带显式前后快照的语义动作（变更前先用现有仓储 getter 读取）：租户创建/修改/启停/删除/配额、
平台配额更新、资产审核/可见范围/删除、端点创建/修改/开放/收回/删除、用户 LLM 配额，以及 LLM 用量设置、清理授权与清理。

## 字段

`platform.audit_logs`：`id`、`occurred_at`、`schema_name`（`''` 表示平台级）、`actor_kind`（`platform_user` / `tenant_user` /
`service_user` / `system`）、`actor_id`、`actor_name`（快照）、`action`、`target_type`、`target_id`、`target_name`、
`http_method`、`path`、`status`（`ok` / `error`）、`error_code`、`before`（jsonb）、`after`（jsonb）。

## 脱敏

`shared/redact` 会在写入前递归清空键名匹配 `(?i)(password|passwd|api[_-]?key|token|secret|credential|authorization|private[_-]?key)`
的值，覆盖中间件的请求体快照和所有显式前后快照；密码、API Key 与 secret 全局变量不会进入表。请求体最多保留 64 KiB，multipart 上传不保存。

写入通过有界异步写入器完成（512 条缓冲）；审计写入失败只记日志，不影响原请求。

## 接口与界面

- 租户：`GET /admin/audit?from=&to=&action=&actor_id=&target_type=&target_id=&status=&limit=&offset=`（始终限定为调用方 schema）与
  `GET /admin/audit/:id`（含前后快照）。界面：「设置 → 审计日志」。
- 平台：`GET /platform/audit?...&schema=`（全部租户或指定租户）与 `GET /platform/audit/:id`。界面：平台控制台 → 审计日志。
- 查不到 id 时返回错误码 `audit.not_found`。

审计日志只追加，不提供清理接口。

## 清理与保留期

审计日志的查看页只读，但提供受限的清理机制：

- **平台管理员**：在平台控制台「运行 → 审计日志」的「保留期与清理权限」对话框中设置 `retention_days`
  （0 = 永久保留；大于 0 时每小时后台任务删除超过该天数的记录），并按租户开关清理权限；「清理日志」可按
  日期范围清理全部租户（含平台自身）或指定租户，确认前先预览条数。平台自身记录（`schema_name=''`）只能
  由平台管理员清理。
- **按租户保留天数**：每个租户可通过 `platform.audit_tenant_settings.retention_days` 覆盖全局保留期
  （未设置/NULL = 跟随全局缺省；0 = 该租户永久保留；大于 0 为该租户天数）。自动清理与手动清理都按各租户生效
  的保留期执行（清理全部租户时按 schema 分别截断）。
- **永久保留（`retention_days = 0`）**：既不自动清理，也禁止手动清理；必须先把保留天数设为大于 0 才允许清理。
- **保留期下限**：`retention_days > 0` 时，手动清理（平台或租户）不能删除晚于 `now - retention_days` 的记录；
  跨截止点的范围会截断到截止点（预览返回 `effective_to`），完全落在保留期内的范围返回 `audit.purge_retention`。
- **租户管理员**：默认**不允许**清理审计日志，需要平台管理员为该租户打开
  `audit_purge_grants.purge_allowed`；开启后「运行 → 审计日志」才显示「清理日志」按钮，且只能清理本租户
  的记录；未授权时接口返回 `audit.purge_forbidden`。
- 每次手动清理都会写入一条 `audit.purge` 审计记录（操作人、范围、日期、删除条数）；自动保留期清理在
  实际删除记录时写入 `audit.retention_purge`。被清理的记录本身不可恢复。

存储：`platform.audit_settings`（单行 `id=1`）、`platform.audit_purge_grants` 与
`platform.audit_tenant_settings`（均由 `001_platform.sql` 创建）。
