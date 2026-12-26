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
