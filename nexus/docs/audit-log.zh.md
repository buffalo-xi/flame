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
