# Platform audit log

The platform console's Runtime → Audit log tab lists management actions across the platform and every tenant: platform
admins' changes to tenants, quotas, users, plugins and capabilities, market review / visibility / delete
actions, LLM usage settings and purges, plus tenant admins' own recorded mutations (schema column shows
`platform` or the tenant schema).

Every mutating admin request is captured by a middleware, and high-risk handlers add semantic actions with
before/after snapshots (for example `tenant.quota.update`, `asset.review`, `endpoint.expose`). Passwords,
API keys, tokens and secrets are masked in request bodies and snapshots before storage.

Filter by tenant schema, date range, actor, action prefix or result; click a row for the full entry and its
before/after JSON. "Retention & permissions" sets the global automatic retention days (0 = keep forever), each tenant's optional
retention override (blank = follow the global default) and per-tenant purge permission (default off); "Purge log" previews and deletes a date range for all tenants or one tenant. Each purge is
recorded in the audit log itself. When retention days are 0 (keep forever), manual purge is disabled. When retention days are
greater than 0, manual purges cannot remove entries inside that retention window (ranges are capped at the cutoff).
