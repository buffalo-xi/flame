# The Runtime screen (platform side)

The platform runtime screen is **read-only**: it answers how much capacity the pools have left, what is running
right now, and how many LLM tokens tenants have consumed.

## Four tabs

The screen has four tabs, and **only the visible one refreshes** (switching away stops polling):

| Tab | Content | Cost |
|---|---|---|
| Sandbox & browser (default) | pool health and capacity | two HTTP scrapes |
| Running now | what each tenant runs and for how long | one Redis read per tenant |
| LLM usage | LLM token/call usage per tenant in a chosen date range (default last 30 days; Today / 7 days / 30 days or custom), plus raw-record retention days, the per-tenant "Allow tenant cleanup" switch (on by default), and a manual cleanup dialog (all tenants or one, preview before delete). Every non-deleted tenant is listed, including tenants with zero usage in the range, so the switch can be set before the first call | one ledger query |
| Audit log | management actions across the platform and every tenant (tenant filter, date range, action, result); click a row for the redacted before/after JSON | one audit query |

The pools tab links to "See what is running" at the bottom — the two are two halves of one question: how busy the pool
is, then who is taking it.

## Three blocks

| Block | Source | What it shows |
|---|---|---|
| Sandbox | `/v1/metrics` at the address in `sandbox.url` (sandboxd or sandboxg) | instance health, total load, exec inflight, code pool occupancy, long-interaction sessions |
| Browser pool | `/v1/metrics` at the address in `browser.url` (browserd or browserg) | per-instance workers / sessions / busy / queue |
| Running now | the cross-tenant run ledger (Redis `run:active:<schema>`) | which tenant runs what, for how long, on which instance |

## Reading the load numbers

- `exec inflight`: one-shot command executions (an agent's exec / skill scripts) currently holding a connection;
- `code pool`: execution slots borrowed from that language's pool by workflow code nodes, split by language (its own
  table below);
- `active calls`: processes inside a long-interaction (shell) that are **really working**; idle processes are not load.

## The code-pool table

| Column | Source | Meaning |
|---|---|---|
| Prewarm | `code.pools.<lang>.idle.initial` | hosts kept resident from startup, topped back up by the refiller |
| Resident cap | `idle.max` | how many hosts the idle pool may hold (lent-out ones do not count) |
| Idle ready | runtime `len(idle)` | hosts that can be reused right now |
| In use | runtime `len(sem)` | concurrency slots lent out; past "max parallel" the next call queues and then answers busy |
| Max parallel | `max_concurrent` | how many scripts can run at the same time |

When `in use` reaches `max parallel` the number turns amber — that means "the next call will queue", not a fault. Behind a
gateway each instance gets its own row: two machines may run different language sets and different limits.

The gateway's `total load` is exactly the sum of those three. It reaching no particular ceiling is not a fault — it is
what the gateway uses to pick the least busy instance.

## Per-sandbox config

Every row of the sandbox block (or the block head, when the address points straight at one sandboxd) has a "Config"
button: it expands **that instance's** static configuration directly under the row, and "Collapse" folds it back.

- **isolation and network** — the isolation mode, and the network policy of the exec / code channels (both are
  deployment ceilings, not the result of one call);
- **resource caps** — memory, CPU, PIDs, single file, timeout, output; every request value is clamped under them, and a
  `0` means "no extra cap";
- **code nodes** — slot wait, total duration, and each language's prewarm / resident / concurrency bounds;
- **long interaction** — idle reclaim, ephemeral reclaim, sweep interval;
- **languages** — what can be executed, and what a workflow code node may choose.

The panel covers nothing: it stays open across the page's 10-second refresh and only its content changes, so the config
and the live numbers stay side by side. Only one panel is open at a time — opening another row moves it, and config and
sessions share the slot. It is read-only, because the file lives in each sandbox host's own `config.yaml`. The page
refreshes every 10 seconds,
but the config section rides on the capability snapshot (about once a minute), so a restart with a new config shows up
here within a minute. Behind a gateway every instance is listed separately; a sandboxd that predates the field shows a
one-line note and leaves the rest of the pool numbers untouched.

The browser pool uses the same entry and the same read-only rule, with different groups: **isolation and engine** (the
isolation mode, the Chromium engine and version, whether headless is the default, whether headed is allowed),
**capacity** (total workers — also the rough order of the memory ceiling — and the per-tenant cap), and **queue and
reclaim** (queue timeout, idle reclaim, sweep interval). A `0` means "no cap", and an em dash means the item was not
reported.

The **session count in the instance table is clickable**: it lists the sessions this machine holds per tenant, biggest
first, with untagged sessions called out on their own line. When the pool is full and the queue is growing, this is the
first thing to open — it answers "whose". Only the gateway aggregates this, so the entry does not exist when the
address points straight at one browserd.

## Unreachable and incomplete

- An unreachable pool writes the reason in its own block (address, status, timeout) and **does not** turn the page into
  an error screen: the other two blocks are normally still useful;
- if the ledger block says it was not read in full, Redis was unavailable or one tenant's read failed, so the list **may
  be missing runs** — that is "incomplete", not "nothing running".

## The detail list starts folded

"Running now" first shows a **per-tenant aggregate**: how many agent runs and workflow runs each tenant has, and how long
its oldest one has been going — that table already answers "where is the pressure".

The detail list below shows 20 rows and can be expanded. It has three ways to narrow it down:

- **longest first**: the run that has been going for an hour stays on top instead of being buried by the short ones
  that just started;
- **only runs over 5 minutes**: flip the switch when you are hunting for something stuck;
- **click a tenant row** to drill down: the detail list then shows only that tenant; click again to clear.

The server also caps the detail list (50 by default, the page asks for more when it needs it), so the aggregate numbers
are always complete while the detail is "the most recent slice".

## What this screen does not do

- It never stops a run: that belongs to the "Running" screen of the tenant console;
- it keeps no history: finished runs live in the tenant's run history, this page shows **now**;
- it cannot break browser sessions down per tenant when the address points straight at one browserd (only the gateway
  aggregates that), and it never shows what a session is actually doing.
