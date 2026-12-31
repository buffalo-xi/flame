# The Running screen

Four tabs at the top, **different data sources that cannot query each other**: running, flow
history, agent history, LLM usage.

## Running

The agents and flows executing in this tenant right now. The data comes from the backend's cross-instance
record (Redis), not from this page's memory, and only this tab polls.

The toolbar filters by type, by longest/newest first, and by a minimum duration. Rows over 30 minutes get
an orange bar on the left and orange duration text. Each row can only be **terminated**; the confirmation
has three outcomes: terminated / broadcast / not found (meaning it had already finished).

When the ledger cannot be read (Redis unavailable) a yellow bar warns you and the list only shows what this
instance is running.

## Flow history

Filter by flow, initiator, session id, status (succeeded/failed/cancelled) and time range. Twenty rows per
page, with "load more" appending.

The list has a **version** column: a production call records the released version it actually executed, while a
debug or trial run works on the draft and says "draft". That column is the only evidence for "which version did
this production run execute" — the timestamp cannot answer it.

The detail drawer shows: run id, flow, user, session, status, entry, version, start/end, duration, error, and a
node table (node, status, duration, error). A run stopped by an `exit` node still counts as succeeded, so the
drawer adds a "stop reason" row naming that node (the node table also shows it) — that is the only way to
tell "ran to the end" from "cut short". **No inputs/outputs, and no re-run** — node variables and logs live
in the flow editor's run panel. Export to CSV and conditional bulk cleanup are available.

## Two 24-hour traps

- The time range is a fixed window computed **when the page was opened**; it does not slide while the page
  sits open. After midnight, re-apply a shortcut to move it.
- "Filter by this session" **clears the time range**. Otherwise that session's earlier runs are silently
  filtered out by the default 24 hours and look lost.

"Cleanup" starts disabled: the default 24 hours does not count as a filter, so you must actually pick one.

## LLM usage

Model calls through this tenant (metadata and token counts only — prompts and replies are never stored).
The date range defaults to the last 30 days and applies to both views; pick Today / 7 days / 30 days or a custom
range. **Summary** shows total calls / tokens / cost, a breakdown by user, agent, workflow or model, and today /
this month's consumption against the tenant quota (plus the signed-in user's own quota line). Click a group row
(or "All details") to open **Details**: one row per model call — time, user, source, agent/workflow/node, model,
status + error code, token split, latency, cost and run id — filterable by status, run id and session id, with
"load more" pagination. Clicking a row opens the call's metadata panel (no prompt/completion text exists to show;
an "estimated" usage source means the upstream did not report usage). The three LLM limits themselves (daily /
monthly tokens, calls per minute) are configured under Settings → Tenant quota, not here.

When "Clean up records" is shown (allowed by default; the platform can revoke it per tenant), a dialog clears
usage records older than N days or within a date range. It rolls each affected day up into the daily summary
first, then deletes the raw per-call rows; "also delete daily rollups" removes the summaries for the same range
too. Only complete UTC days before the current month can be purged, and the dialog previews how many rows will
be deleted before you confirm.

## Agent history

Agent-side history, queried separately from flow history. To see which nodes ran and what the variables
held, go to the corresponding editor.

## Call chain (run trace)

The run detail panels (flow history, agent history and an LLM usage record with a run id) and the run-id box on
the Running tab open the unified call chain of one run: tool calls, LLM calls and flow nodes merged and sorted
by start time, with duration, status, error and bounded input/output previews. Tokens and cost come from the
LLM usage ledger; agent tool calls are recorded per run with secrets masked. Flow nodes come from the node run
records. Copies of prompts or tool output longer than 4 KiB are truncated in the preview.

## Audit log

Read-only trail of management changes in this tenant, under the Running page's "Audit log" tab: who, when, which
action, target and result, with before/after JSON snapshots for high-risk actions. Passwords, API keys, tokens and
secrets are masked before they reach the table; generic mutations are still recorded by the request middleware.
Filter by date range, action prefix, actor id or result, and click a row to see the before/after detail. Purge is not
available by default; when the platform administrator grants this tenant purge permission, a "Purge log" button deletes
selected date ranges after a preview (the purge itself is recorded as an audit entry; when the platform has set a retention window, only entries older
than it can be purged).

## Do not expect to see live runs here

"Running" comes from the live ledger, history comes from database records. A running call never appears in
history, and a finished run never appears under "Running".
