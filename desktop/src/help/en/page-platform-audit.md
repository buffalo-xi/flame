# Platform audit log

The platform console's audit page lists management actions across the platform and every tenant: platform
admins' changes to tenants, quotas, users, plugins and capabilities, market review / visibility / delete
actions, LLM usage settings and purges, plus tenant admins' own recorded mutations (schema column shows
`platform` or the tenant schema).

Every mutating admin request is captured by a middleware, and high-risk handlers add semantic actions with
before/after snapshots (for example `tenant.quota.update`, `asset.review`, `endpoint.expose`). Passwords,
API keys, tokens and secrets are masked in request bodies and snapshots before storage.

Filter by tenant schema, date range, action prefix or result; click a row for the full entry and its
before/after JSON. The audit log is append-only and is not purged from this screen.
