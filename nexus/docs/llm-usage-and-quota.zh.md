# LLM 用量账本与配额

中文 | [English](llm-usage-and-quota.md)

租户自己配置外部大模型（`llm_providers` / `llm_models` 在各租户 schema 内），平台不承担 token 费用。本文说明平台如何在不保存任何
提示词 / 回复正文的前提下，让这些调用可观测、可控制。

## 数据模型

平台表结构：相关表与 LLM 配额列包含在平台基线 `nexus/platform/sql/001_platform.sql` 中。

| 表 | 作用 |
|---|---|
| `platform.llm_usage_records` | 一次模型调用一行：租户、用户、发起类型、来源、run / session / agent / flow / node、模型、状态、token 数、用量来源、耗时、可选成本 |
| `platform.llm_usage_daily` | 永久保留的日汇总；未设置的维度用零 uuid（`00000000-0000-0000-0000-000000000000`） |
| `platform.quota_configs`（新增列） | 租户行 / 系统行上的 `max_llm_tokens_daily`、`max_llm_tokens_monthly`、`max_llm_rpm` |

租户 schema 新增（位于 `provision/template/schema.sql`）：

- `{schema}.user_quotas`：同样的三个 LLM 上限列（NULL / 无行 = 跟随租户，-1 = 不限）；
- `{schema}.llm_models`：`input_price`、`output_price`（可选，每 100 万 token 的单价，由租户填写；未填 = 不计算成本）。

## 采集与归属

`service/llm/meter` 是运行时 LLM 调用的唯一入口（`Generate` / `Stream`）：

1. 调用前 `Admit` 检查租户级和用户级上限（见下）；
2. 调用转发给 `gateway.Current`；网关在非流式响应和流式最后一个 SSE chunk（`stream_options.include_usage`）上报上游
   `usage`；上游未上报时由计量层按提示词 / 已累积内容估算，并标记 `usage_source=estimated`；
3. 异步写入一行账本（有界队列；账本写入失败绝不影响用户调用），同时递增 Redis 计数。失败 / 中止的调用也会记录（提示词 token 照样计入）。

归属：`user_id` 是运行发起者（`manage` → `initiator_kind=user`，`service` → `service`，为空 → `system` 并按租户归
集）；`source` 为 `agent`、`flow_llm`、`flow_intent`，`gatewaytest` 调试调用记 `source=test` 且不占配额。
`run_id`、`session_id`、`agent_id/name`、`flow_id/name`、`node_id` 从运行上下文带入。成本在写账本时按模型价格快照计算（两个单价都配置了才算）。

## 配额生效与计数

上限按「租户行 → 系统行 → 代码兜底」解析（三个 LLM 上限默认均为 `-1` 不限），`user_quotas` 的用户覆盖被钳制在租户值以内 —— 与现有会话配额
（`shared/quota`）同一套口径。准入同时检查租户范围（全租户用量）和用户范围（该用户用量，当存在用户时）。

计数放在 Redis（`llm:quota:{schema}:{day|month}` hash 字段 `t` / `u:{userId}` 存 token；`llm:rpm:{schema}:{minute}` 存调用次数），
未命中时从 `platform.llm_usage_records` 重建。Redis 不可用时放行并记日志，以账本为准。token 窗口按 UTC 自然日 / UTC 自然月计。

超限返回 `quota.llm_tokens_exceeded`（`params.scope`、`window`、`used`、`limit`）和 `quota.llm_rate_limited`（`params.scope`、`limit`），
见 `error-codes.md`。

## 接口与维护

- 租户侧：`GET /admin/llmusage/summary`、`GET /admin/llmusage/records`、`GET /admin/llmusage/run?run_id=`、
  `GET /admin/llmusage/me`；配额值通过 `/admin/tenantquota` 与 `/admin/users/:id/quota` 编辑。
  `summary` 与 `records` 都接受 `from`/`to`（YYYY-MM-DD 按整天包含或 RFC3339；界面缺省近 30 天）以及筛选
  `user_id`/`agent_id`/`flow_id`/`model_id`（uuid 或哨兵值 `__none__` = IS NULL，对应汇总里的未归属分组）、
  `run_id`、`session_id`、`status`，`records` 另有 `limit`/`offset`。租户界面（运行 → LLM 用量）在「汇总 / 明细」
  之间切换；点汇总分组行会带着该筛选进入逐次调用明细，点行打开单次调用的元数据详情。
- 平台侧：`GET /platform/llm-usage/summary`（跨租户汇总；列出全部未删除租户，无用量租户以 `has_usage: false` 显示为
  0，因此可在租户首次调用前收回清理权限）；系统 / 租户配额沿用 `/platform/system/quota` 与
  `/platform/tenants/:schema/quota`。
- 维护任务（`cmd/main.go` 中的 `meter.StartMaintenance`，每小时）：把前一天汇总进 `llm_usage_daily`，并按
  `platform.llm_usage_settings` 中的保留天数清理原始记录（默认 90 天，未配置时回退 `llm.usage_retention_days`）。
- 清理 / 删除：`platform.llm_usage_settings` 存原始记录保留天数；`platform.llm_usage_tenant_grants` 存按租户的清理
  权限（默认**允许**，只有显式 `false` 才收回；读取失败按不允许处理）。`Purge` 先把涉及的每个 UTC 日汇总进
  `llm_usage_daily`，再分批删除原始记录，可选同时删除同范围的日汇总；只能清理当前 UTC 月份之前的完整日期
  （截止夹到当月 1 日，保证月度配额计数准确）。接口：租户 `GET /admin/llmusage/purge/preview`、
  `POST /admin/llmusage/purge`；平台 `GET/PUT /platform/llm-usage/settings`、
  `PUT /platform/llm-usage/tenants/:schema/purge`、`POST /platform/llm-usage/purge/preview`、
  `POST /platform/llm-usage/purge`。
- 界面位置：只读的用量账本放在运行视图 —— 租户「运行 → LLM 用量」与平台「运行 → LLM 用量」；配置页面只保留上限字段（设置 → 租户配额、用户配额弹窗、模型单价、平台系统/租户配额）。两处用量视图都可选择日期范围（今天 / 近 7 天 / 近 30 天 / 自定义，缺省近 30 天）并通过 `from` / `to` 传给后端；平台视图按该范围汇总各租户。
