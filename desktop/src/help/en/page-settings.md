# The Settings screen

The left side is the section navigation; the search box at the top jumps to a setting and highlights it.

## The thirteen sections

LLM configuration, MCP connection (outbound), RPC connection (outbound), MCP authentication (inbound), RPC
authentication (inbound), service credentials, user management, global variables, tenant quota, flow
runtime parameters, agent runtime parameters, agent permissions, audit log.

"Outbound" is us calling someone else's service; "inbound" is how others authenticate when calling us —
two directions, not to be mixed up.

## Audit log

Read-only trail of management changes in this tenant: who, when, which action, target and result, with
before/after JSON snapshots for high-risk actions (users, quotas, settings, endpoints, assets, LLM providers).
Passwords, API keys, tokens and secrets are masked before they reach the table; generic mutations are still
recorded by the request middleware, so an entry exists even when a handler has no explicit snapshot. Filter by
date range, action prefix, actor id or result, and click a row to see the before/after detail.

## Global variables

**"Global" here means global within this tenant, not across tenants.** Types are text / secret / number /
bool.

A secret is only read at runtime and never returned by the API; do not paste it into `AGENT.md` or
`SKILL.md`. When editing a secret, **empty means leave the current value alone**. Asset packages carry the
variable name, not the value.

The super agent can list the variables (`list_global_vars`: names / types / descriptions only) and read a
single value by name (`read_global_var`). A secret is withheld unless it passes `include_secret`, and the
returned value then enters that session's records — so reference variables by name instead of copying a value
into a prompt, a flow config or a document.

Whether it may write them is controlled by "Allow writing global variables" on the agent permissions page
(**on by default**) — see the next section.

## Agent permissions

Five switches decide which **write** operations the super agent may perform for you. All are on by
default, and a change applies to the next tool call (the backend reads the switches per call, no caching):

- **Allow writing global variables**: create, change or delete through `update_global_var`. A write is
  tenant-wide and immediate — there is no release step to undo it, so one wrong value reaches every flow,
  agent and document that references the name on its next run. Deleting is allowed only while nothing
  references the name, or after `force` was explicitly confirmed in the conversation.
- **Allow editing version drafts**: apply a historical version into the draft, delete a historical version.
  Only the draft and the history are touched; the version live in production is not.
- **Allow releasing versions**: release, roll back and take a version offline — the three moves that shift
  the production pointer. Turn it off and the policy becomes "prepare the draft here, publish by hand".
- **Allow adding and removing endpoints**: add or delete an mcp / rpc endpoint slot on an agent or a workflow.
  A new slot is not exposed, so it only serves calls from inside the tenant; an endpoint outside callers already
  use has to be retracted before it can be deleted.
- **Allow exposing endpoints**: expose endpoints to callers outside the tenant, and retract them again. This is
  the most consequential switch on the page, because once exposed a service credential is enough for an outside
  caller to get in. Retracting keeps the record and its configuration, it just stops answering outside callers.
  Exposing needs a released version (the supervisor's own endpoints are exempt).

The last two belong together: expose and retract share one switch for the same reason as the versioning pair —
allowed to expose but not to retract would leave the agent unable to undo an exposure it caused.

The switches govern writes, not visibility: reading tools (list variables, list versions, read a flow)
always work. With a switch off, the matching write tools are not handed to the agent for that run even when
its tool grants include them, and the reason it states is "this tenant does not allow it", not "you were not
granted it" — the two need different people to act. Only a person can turn such a switch back on, on this
page: no tool changes it, so the agent has to say so and stop. A call that still arrives is refused, naming
the switch to turn on. This is deliberately not per-tool authorization — that already exists on each agent's
tool grants, and a second ACL would only contradict it.

## Service credentials

Tenant-level, shared by MCP and RPC. This is the only place an API key is created.

A new binding starts as "restricted to a set of endpoints, with no target chosen" — unless you click
Configure and tick targets, the key **cannot reach any endpoint**. Granting an external credential a super
agent endpoint hands over tenant management; do not select everything out of convenience.

## Tenant quota

The tenant quota section edits the tenant-level resource ceilings, including the three LLM limits (daily tokens,
monthly tokens and calls per minute). They are tenant defaults; per-user overrides live in each user's quota
dialog and can only tighten the tenant value. The LLM usage ledger itself is not here — open Running → LLM usage
to see consumption and the breakdown.

## LLM configuration

Tenant-level: provider, model, base URL, API key, context and generation parameters. A provider preset
fills in the name, protocol and URL, but **you still have to supply the API key** — it is validated before
saving.

## Inbound connections

The MCP authentication / RPC authentication pages only hold the switch (API key or OAuth); the key-to-user
binding is done in service credentials.

## Account items are not on this page

Changing your password, switching language and signing out live in the top bar. The "reset password" on
this page is an admin resetting **another user**, not yourself.

## Two key fields with opposite semantics

A global variable's secret left empty means "keep the old value"; an LLM API key is required and empty is
rejected. Same-looking box, different behaviour.
