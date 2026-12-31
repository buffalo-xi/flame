# Management audit log

[中文](audit-log.zh.md) | English

Management mutations on the tenant and platform APIs are recorded in `platform.audit_logs`, so an operator can
answer "who changed what, when, and what did it look like before".

## What is recorded

Every authenticated mutating request (`POST`, `PUT`, `PATCH`, `DELETE`) under `/admin` and `/platform` is captured
by the audit middleware. Login, gateway-test and file download routes are skipped. Unless a handler records a more
specific entry, the middleware stores one generic row (`http:<METHOD> <route>`) with the sanitized JSON body as
`after` and the response status as `ok` / `error`.

High-risk handlers add semantic actions with explicit before/after snapshots (read through the existing repository
getters, then `audit.Record`): tenant create / update / status / delete / quotas, platform quota updates, asset
review / visibility / delete, endpoint create / update / expose / retract / delete, user LLM quota, and LLM usage
settings, purge permission and purge.

## Columns

`platform.audit_logs`: `id`, `occurred_at`, `schema_name` (`''` = platform-level), `actor_kind`
(`platform_user` / `tenant_user` / `service_user` / `system`), `actor_id`, `actor_name` (snapshot),
`action`, `target_type`, `target_id`, `target_name`, `http_method`, `path`, `status` (`ok` / `error`),
`error_code`, `before` (jsonb), `after` (jsonb).

## Redaction

`shared/redact` blanks values under keys matching
`(?i)(password|passwd|api[_-]?key|token|secret|credential|authorization|private[_-]?key)` recursively before
anything is written. This applies to the middleware's request body snapshot and to every explicit before/after
snapshot; passwords, API keys and secret global variables never reach the table. Request bodies are capped at
64 KiB; multipart uploads are not stored.

Writes go through a bounded asynchronous writer (512-entry channel); a failed audit write is logged and never
fails the request.

## API and UI

- Tenant: `GET /admin/audit?from=&to=&action=&actor_id=&target_type=&target_id=&status=&limit=&offset=`
  (always restricted to the caller's schema) and `GET /admin/audit/:id` (with before/after). UI: Settings →
  Audit log.
- Platform: `GET /platform/audit?...&schema=` (all tenants or one) and `GET /platform/audit/:id`. UI: platform
  console → Audit log.
- A detail lookup for an unknown id returns `audit.not_found`.

The audit log is append-only; no cleanup API is provided.

## Purge and retention

The audit log is append-only in the read views, but it can be cleaned up under explicit controls:

- **Platform administrator**: in the platform console's Runtime → Audit log tab, the "Retention & permissions"
  dialog sets `retention_days` (0 = keep forever; a positive value lets the hourly worker delete entries older
  than that) and toggles each tenant's purge permission. The "Purge log" dialog deletes entries by date range for
  all tenants (including platform rows) or one tenant, after a preview count. Platform audit rows
  (`schema_name=''`) can only be purged by a platform administrator.
- **Per-tenant retention**: each tenant may override the global retention with `platform.audit_tenant_settings.retention_days`
  (unset/NULL = follow the global default; 0 = keep this tenant's entries forever; positive = days). Auto pruning and
  manual purge both use the tenant's effective window (per-schema when purging all tenants).
- **Keep forever (`retention_days = 0`)**: neither automatic pruning nor manual purge can delete entries; a positive
  retention window must be configured before any purge is allowed.
- **Retention floor**: when `retention_days > 0`, manual purge (platform or tenant) cannot delete entries newer than
  `now - retention_days`; a range crossing the cutoff is clamped to it (preview returns `effective_to`), and a range
  entirely inside the retention window returns `audit.purge_retention`.
- **Tenant administrator**: audit purge is **off by default** and requires the platform administrator to grant
  `audit_purge_grants.purge_allowed` for that tenant. When granted, Running → Audit log shows "Purge log" for
  the tenant's own rows only; otherwise the API returns `audit.purge_forbidden`.
- Every manual purge records an `audit.purge` entry (actor, scope, date range, deleted count); automatic
  retention pruning records `audit.retention_purge` when it deletes rows. Purged rows themselves are gone and
  cannot be recovered.

Storage: `platform.audit_settings` (single row `id=1`), `platform.audit_purge_grants` and
`platform.audit_tenant_settings` (all created by `001_platform.sql`).
