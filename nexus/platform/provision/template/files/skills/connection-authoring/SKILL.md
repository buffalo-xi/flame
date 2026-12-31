# MCP / RPC Connection Authoring Guide

## Purpose

Manage this tenant's outbound **MCP and RPC connections**: list them, inspect the tools they expose, and create a
streamable_http connection so an agent can use an external service through `mcp:<connection>[:<tool>]` /
`rpc:<connection>[:<tool>]` grants.

## When to use

Read this skill before:

- listing connections or checking which tools / `input_schema` a connection exposes;
- connecting the tenant to an external MCP or RPC server ("add this MCP server", "connect our RPC service");
- granting or explaining `mcp:<connection>` / `rpc:<connection>` tool refs for an agent;
- diagnosing a connection whose tool list is empty or stale (refresh), or a create that returned a warning.

## Two ways to get it done

| Who | How | What they can do |
|---|---|---|
| Super agent | `list_connections` / `list_connection_tools` / `create_mcp_connection` / `create_rpc_connection` | read connections and tools; create streamable_http connections when the tenant switch is on |
| A person | Settings → MCP connections / RPC connections | full management: update, delete, enable/disable, stdio, OAuth, credentials |

This skill declares two groups:

- `builtin:connection-read` — read-only tools (`list_connections` / `list_connection_tools`), an ordinary group that any
  agent or skill can be granted on its own (no tenant switch needed);
- `builtin:connection-admin` — create tools (`create_mcp_connection` / `create_rpc_connection`), supervisor only and
  gated by the tenant switch `agents_manage_connections`.

Update, delete, enable/disable, stdio and OAuth are **console-only**; do not claim a tool exists for them.

## How to do it

### 1. Discover first (always available, no tenant switch)

- `list_connections` — optional `kind` (`mcp` / `rpc`) and `name`; returns whitelisted summaries (transport,
  `is_active`, sanitized URL, `tool_count`, update time). Credentials, `env`, `command`, `args` and `work_dir` are
  never returned.
- `list_connection_tools` — required `kind` and `connection` (name or id); returns tool name, description and
  `input_schema` (long schemas are marked truncated). Pass `refresh: true` to rediscover tools from the remote
  server first; use this when a server's tools changed.

The connection name is the identifier used in grant refs; prefer it over the id.

### 2. Create a connection (tenant switch is checked)

`create_mcp_connection` / `create_rpc_connection` require the tenant switch
`agents_manage_connections` (Settings → Agent permissions → "Allow managing MCP/RPC connections", on by default).
When it is off, the tool refuses and names that switch; ask the user to turn it on rather than working around it.

Arguments:

| Argument | Rule |
|---|---|
| `name` | ASCII letters and digits only (for example `erp` or `searchApi`); immutable in practice — used in refs |
| `display_name` / `description` | optional display copy |
| `url` | `http` or `https` only; must be publicly reachable; no userinfo, no query secrets, not the tenant's own `/service/...` URL |
| `token` | optional credential value: omitted = no auth; stored in the connection auth/headers and masked in trace/audit |
| `header_name` | optional. Empty / `Authorization` = `Authorization: Bearer <token>`; a custom header (e.g. `X-API-Key`) sends the token directly in that header |

Pass the credential as `token` (there is no separate `auth_type`): omit `header_name` for a Bearer token, or set
`header_name` to the header the provider requires (for example `X-API-Key`) for an API key. The token enters the
conversation and session record when given by the user; it is written to the connection and masked in trace/audit.

What creation does: the row is saved disabled → tools are discovered → the connection is enabled only when discovery
succeeds. On discovery failure the tool returns a `warning` and the connection stays `is_active=false`; tell the user
to fix the URL/credential in Settings → connections and enable it there. Do **not** retry `create_*` with the same
name (duplicate name is deterministic).

Not accepted by these tools: `transport=stdio`, `command`, `args`, `env`, `work_dir`, OAuth, arbitrary/custom auth
headers, old split auth arguments (`auth_type`, `api_key`, `token_global_var`, `api_key_global_var`),
private/loopback/link-local/metadata URLs.

### 3. Grant the discovered tools

- Whole connection: `grant_agent_tool(agent="<target>", ref="mcp:<connection>")` or `rpc:<connection>`.
- Single tool: `grant_agent_tool(agent="<target>", ref="mcp:<connection>:<tool>")` or `rpc:<connection>:<tool>`.
- Use `search_tools(query="<connection>")` to confirm the exact refs and current grant state before granting;
  the model-side tool names are `mcp__<connection>__<tool>` / `rpc__<connection>__<tool>`.

After granting, the target agent sees the tools on its next run (a released agent version needs a new release or
the user's console flow, as usual for definition changes).

## Cautions

- **Read-only tools never need the tenant switch** and can be granted to any agent or skill as `builtin:connection-read`
  alone. Creation (`builtin:connection-admin`) is supervisor-only and needs `agents_manage_connections` (on by default).
- **Never leak credentials**: tool results and audit snapshots never echo the credential (trace/audit mask it); do
  not repeat a token in prompts, files, or other tool calls. The token enters the conversation by design when the user
  provides it.
- **SSRF / self-link checks are hard refusals**: public http(s) URLs only; a refusal means ask the user for a
  reachable public endpoint, not for a bypass.
- **One connection name per tenant**: if `create_*` reports a duplicate, use `list_connections` to inspect the
  existing one instead of creating another.
- **Failed discovery leaves the connection disabled**: report the warning, tell the user the row exists in
  Settings, and do not silently delete or recreate it.
- **Keep connection names short and readable**: they appear in `mcp:<name>:<tool>` refs and in model tool names.
