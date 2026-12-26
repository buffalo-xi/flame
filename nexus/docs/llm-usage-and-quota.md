# LLM usage ledger and quota

[中文](llm-usage-and-quota.zh.md) | English

Tenants bring their own LLM providers (`llm_providers` / `llm_models` live in each tenant schema), so the
platform does not pay for tokens. This document describes how the platform makes those calls observable and
controllable without storing any prompt or completion text.

## Data model

Platform schema: tables and LLM quota columns are part of the platform baseline (`nexus/platform/sql/001_platform.sql`).

| Table | Purpose |
|---|---|
| `platform.llm_usage_records` | one row per model call: tenant, user, initiator kind, source, run / session / agent / flow / node, model, status, token counts, usage source, latency, optional cost |
| `platform.llm_usage_daily` | daily rollup kept permanently; unset dimensions use the zero uuid (`00000000-0000-0000-0000-000000000000`) |
| `platform.quota_configs` (new columns) | `max_llm_tokens_daily`, `max_llm_tokens_monthly`, `max_llm_rpm` on the tenant / system rows |

Tenant schema additions (in `provision/template/schema.sql`):

- `{schema}.user_quotas`: the same three LLM limit columns (NULL / no row = follow the tenant, -1 = unlimited);
- `{schema}.llm_models`: `input_price`, `output_price` (optional, per 1M tokens, entered by the tenant; unset = cost
  is not computed).

## Capture and attribution

`service/llm/meter` is the single choke point for runtime LLM calls (`Generate` / `Stream`):

1. `Admit` checks the per-tenant and per-user limits before the call (see below);
2. the call is forwarded to `gateway.Current`; the gateway reports upstream `usage` on the non-streaming response and
   on the trailing SSE chunk (`stream_options.include_usage`); when the upstream reports none, the meter estimates
   tokens from the prompt / accumulated content and marks `usage_source=estimated`;
3. one ledger row is written asynchronously (bounded queue; a ledger failure never fails the user call) and the Redis
   counters are incremented. Failed / aborted calls are recorded too (prompt tokens still count).

Attribution: `user_id` is the run initiator (`manage` → `initiator_kind=user`, `service` → `service`, empty →
`system` and tenant-level). `source` is `agent`, `flow_llm`, `flow_intent`; `gatewaytest` admin calls use
`source=test` and are exempt from quota. `run_id`, `session_id`, `agent_id/name`, `flow_id/name` and `node_id` are
copied from the run context. Cost is computed at write time from the model's price snapshot when both prices are set.

## Quota resolution and counters

Limits are resolved as tenant row → system row → code fallback (default `-1` unlimited for all three LLM limits), with
a `user_quotas` override clamped to the tenant value — the same rules as the existing session quotas
(`shared/quota`). Enforcement checks both the tenant scope (whole tenant usage) and, when a user is present, the user
scope (that user's usage).

Counters live in Redis (`llm:quota:{schema}:{day|month}` hash field `t` / `u:{userId}` for tokens,
`llm:rpm:{schema}:{minute}` for calls); a miss is rebuilt from `platform.llm_usage_records`. When Redis is unavailable
the check fails open and logs, with the ledger as the source of truth. Token windows are UTC day / UTC calendar
month.

Refusals return `quota.llm_tokens_exceeded` (`params.scope`, `window`, `used`, `limit`) and
`quota.llm_rate_limited` (`params.scope`, `limit`); see `error-codes.md`.

## APIs and maintenance

- Tenant side: `GET /admin/llmusage/summary`, `GET /admin/llmusage/records`, `GET /admin/llmusage/run?run_id=`,
  `GET /admin/llmusage/me`; quota values are edited through `/admin/tenantquota` and `/admin/users/:id/quota`.
  Both `summary` and `records` take `from`/`to` (YYYY-MM-DD inclusive or RFC3339; the UI defaults to the last 30 days)
  and the filters `user_id`/`agent_id`/`flow_id`/`model_id` (uuid or the sentinel `__none__` = IS NULL, for the
  summary's unassigned group), `run_id`, `session_id`, `status`, plus `limit`/`offset` on records. The tenant UI
  (Running → LLM usage) switches between Summary and Details; clicking a summary group row drills into the per-call
  records with that filter and a detail panel shows one call's metadata.
- Platform side: `GET /platform/llm-usage/summary` (cross-tenant totals; lists every non-deleted tenant, zero-usage ones
  included with `has_usage: false`, so the per-tenant cleanup permission can be revoked before the first call);
  system / tenant quotas through the existing
  `/platform/system/quota` and `/platform/tenants/:schema/quota` endpoints.
- Housekeeping (`meter.StartMaintenance` in `cmd/main.go`, hourly): roll up yesterday into `llm_usage_daily` and purge
  raw records older than the retention read from `platform.llm_usage_settings` (default 90; fallback
  `llm.usage_retention_days`).
- Cleanup / purge: `platform.llm_usage_settings` stores the raw retention days; `platform.llm_usage_tenant_grants`
  stores the per-tenant purge permission (default **allowed**; only an explicit `false` revokes it; read errors are
  fail-closed). `Purge` rolls each affected UTC day up into `llm_usage_daily` first, deletes raw rows in bounded
  batches, and optionally deletes the daily rollups of the same range; only complete UTC days before the current UTC
  month are eligible (cutoff clamped to the month start so monthly quota counters stay exact). APIs:
  tenant `GET /admin/llmusage/purge/preview`, `POST /admin/llmusage/purge`; platform
  `GET/PUT /platform/llm-usage/settings`, `PUT /platform/llm-usage/tenants/:schema/purge`,
  `POST /platform/llm-usage/purge/preview`, `POST /platform/llm-usage/purge`.
- UI placement: the read-only usage ledger lives on the runtime views — tenant **Running → LLM usage** and platform
  **Runtime → LLM usage**; only the limit fields stay on the configuration screens (Settings → Tenant quota, user
  quota dialog, model prices, platform system / tenant quotas). Both usage views pick a date range (Today / Last 7
  days / Last 30 days / custom, default last 30 days) and pass it as `from` / `to`; the platform view summarises
  all tenants in that range.
