# Agent MCP/RPC connection tools

The model-facing authoring guide for these tools is the built-in protected skill `connection-authoring`
(`nexus/platform/provision/template/files/skills/connection-authoring/SKILL.md`).

[中文](agent-connections.zh.md) | English

The super agent can inspect this tenant's MCP/RPC connections and, when the tenant allows it, create streamable_http
connections. Management beyond that (update, delete, enable/disable, stdio, OAuth) stays in the console's connection
settings.

## Read-only tools

- `list_connections` (optional `kind`: `mcp` / `rpc`, `name` filter) returns a whitelisted summary per connection:
  kind, id, name, display name, description, transport, active flag, sanitized URL (no query/userinfo), tool count and
  last update time. `auth`, `env`, `command`, `args` and `work_dir` are never returned.
- `list_connection_tools` (`kind`, `connection` name or id, optional `refresh`) returns the persisted tools with name,
  description and `input_schema` (schemas longer than 4 KiB are marked truncated). With `refresh=true` the server
  rediscovers the tool list first.

Both tools are in the ordinary built-in category `connection-read` (`builtin:connection-read`): grantable to any agent or
declared by any skill on its own. They are read-only and not governed by a tenant switch.

## Controlled creation

`create_mcp_connection` and `create_rpc_connection` live in the supervisor-only category `connection-admin`
(`builtin:connection-admin`) and accept `name` (ASCII letters/digits), `display_name`, `description`,
`url`, and one optional credential pair: `token` + optional `header_name`. Omit `token` for no auth;
with a token, an empty/`Authorization` header sends `Authorization: Bearer <token>`, while a custom header
(e.g. `X-API-Key`) sends the token directly in that header. They enforce:

- the tenant switch `agents_manage_connections` (Settings → Agent permissions, default on; fail-closed when unreadable);
- streamable_http only: `command`, `args`, `env`, `work_dir`, `transport=stdio` and raw credentials are rejected;
- public `http`/`https` URLs only: no embedded credentials, no self-link to the tenant's own service endpoint, and no
  loopback / private / link-local / CGNAT / metadata addresses (checked after DNS resolution by `shared/netguard`);
- the credential is stored as `{"type":"bearer","token":...}` (empty/`Authorization` header) or
  `{"type":"api_key","headers":{<header_name>:<token>}}`, depending on `header_name`; it is masked in run trace
  and audit, and tool results never echo it.

Creation starts with the connection disabled, runs tool discovery, and enables it only when discovery succeeds. A
failed discovery returns a warning and leaves the connection disabled (`is_active=false`) so an administrator can fix
it in the console. Every creation writes an audit entry `connection.create` with a redacted summary.

## Files

- tools: `nexus/service/agent/tools/connection.go`
- implementation: `nexus/service/agent/connections.go`
- validation: `nexus/shared/connections` (name/self-link) and `nexus/shared/netguard` (outbound URL / SSRF)
- policy: `nexus/shared/tenantpolicy`, column `platform.tenant_settings.agents_manage_connections`
  (`nexus/platform/sql/001_platform.sql`)
