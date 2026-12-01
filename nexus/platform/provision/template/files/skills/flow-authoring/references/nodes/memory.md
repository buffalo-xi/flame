# The `memory` node

Reads this flow's own past runs in the current session, to be used as history in a later prompt. Records are scoped by flow
as well as by session: two flows sharing one `session_id` do not see each other's runs.

The read is scoped to the run type as well. A real call (`run_type: call`) reads only real calls; a debugger or trial run
reads every type, because otherwise the node could not be debugged - the rows it just wrote would be filtered out. Retention
is per run type too: debugger rows never push real history out of the `max_session_records` budget.

## config shape

```json
{
  "outputs": {"messages": {"type": "array[object]"}},
  "limit": 10,
  "window": {"enabled": false, "unit": "hour", "value": 24}
}
```

## Fields

| Key | Required | Default | Meaning |
|---|---|---|---|
| `outputs` | — | filled in automatically | fixed output `messages`(array[object]) |
| `limit` | — | unset → `ResolveMaxSessionRecords()` | take the most recent N **records** (not messages: each record yields one user + one assistant message, so the output holds up to 2N entries); `<=0` counts as unset. A non-numeric value is a config error (the node fails) |
| `window` | — | `{enabled:false, unit:"hour", value:24}` | time window; effective only when `enabled=true` and `value>0`; `unit`: `second` / `minute` / `hour` / `day`. An unknown unit, a non-numeric `value` or a non-boolean `enabled` is a config error |

It **does not read** `inputs` / `locals`. With no `session_id` (a stateless call) it outputs **an empty array** and the node
succeeds: there is no history to read. A malformed `limit` or `window` is not that case - it is a **config error**, because
treating it as "unset" would read more history than the author asked for.

## Output variables

`messages`: `[{role, content, timestamp}]`, oldest → newest; one conversation record is split into a user and an assistant entry, so a `limit: N` read yields up to 2N messages.

## Outgoing edges

An ordinary node: continues along **its first outgoing edge** when done.

## Common errors

- Getting an empty array without an error — there is no session context (a stateless call), or `session_memory` is off for the flow.
- A `config` error naming `memory limit` / `memory window.*` — the config has a non-numeric `limit`, a non-boolean `enabled`, a non-numeric `value`, or an unknown `unit`; fix the value instead of relying on a fallback.

Source: `service/flow/executors/memory.go`
