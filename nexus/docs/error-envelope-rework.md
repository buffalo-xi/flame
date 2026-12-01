# Error envelope rework: options, cost and staging

[中文](error-envelope-rework.zh.md) | English

This is a decision document, not a bug report. The current envelope works: every code the backend emits has an entry in
both bundles, and `scripts/check-locale.ps1 -Gate` now fails when that stops being true. The question recorded here is
narrower — the product is still open, so *is normalising the envelope worth doing now, and to which depth?*

Short answer: yes at two depths (the code table, and one frontend request layer), and no at the third (real HTTP status
codes) unless that request layer comes first. Doing the third one alone leaves the codebase worse than it is today.

## Status (2026-11-30)

The business envelope carries a real status: `statusOf` in `tools/xhttp` maps the outcome (200 / 400 / 507) onto the HTTP
status, so **not one of the 1453 `ErrCode` call sites changed** — not even in P3, when the integer left the body. All five
modules build and the RPC contract test still passes.

P1 landed the same day for the whole app: `desktop/src/net/client.js` is the one request layer, the tenant subtree goes
through it everywhere — 47 files, 232 call sites — and the console was folded in too, so **no `await fetch(` is left
outside the client**. `tenant/config/api.js` builds the tenant instance (`createClient({ getToken })`, deliberately
without `onUnauthorized`: a 401 in the workbench shows an error, it does not drop the session), `settings/http.js` is
gone, and `platform/api.js` is now a configuration of the same client: its own base path, its own token, `unwrap` to
`data`, and an `onUnauthorized` that clears the console session and throws the console's session-expired sentence (the
gateway's `message` is an English phrase and must not reach a localised bar). Its package download asks the client for
the raw response and builds the failure with the client's `errorFrom`, so a failed download still says "download
failed", not "unreadable response".

Two spots still read the body themselves, on purpose: install / import in `AssetMarket.vue` needs the failure `data`
(`can_overwrite`, `suggested_name`), so it asks for the raw response and parses it with the client's `readJson`.

One correction to the analysis below: L3 did not require funnelling all 49 `fetch` sites first. The trap was narrower —
only the sites that test `response.ok` **before** reading the body discard the reason, and there were fifteen of them
(`LlmTab`, `ServerAuthTab`, `Skills`). Those fifteen are what the client replaced; the remaining raw sites were already
silent on failure, and the migration left their handling as it was.

The flip also surfaced one latent bug worth recording: the console's `!resp.ok` branch hard-coded the error's `code` to 0,
and that branch now runs before the `payload.code !== 200` one — a quota failure would have lost its 507 identity on the
way to the caller that branches on it. That decision is `errorFrom`'s now (one place, both envelopes), and the identity
it preserves is the status, which is the only place 507 ever needed to live.

L2 has landed too: `nexus/shared/errcodes` is the single list, and a test in that package fails the build when a call
site emits a literal that is not registered — a typo such as `agent.not_foud` can no longer ship silently.

P3 shipped too, and it is the phase that changed the shape rather than the plumbing: a business failure is
`{error, params, data, trace}` at a real status (the integer `code` is gone), a transport failure is `{reason, message}`
(the field is no longer called `error`), and `msg` is sent only with `XHTTP_DIAGNOSTICS=1`. `formatError` renders the
business code and falls back to a generic failure sentence — never to the English diagnostic. Three smaller consequences:
the SSE `RUN_ERROR` frame uses the same field name (`error`), the quota branches in `Workbench.vue` read `err.status`, and
the `content-type` sniff in `assetTransfer.js` is gone — with a real status there is nothing left to guess.

Nothing in this plan is left open. The exit criterion of P3 ("`formatError` handles business codes only") is a property of
the code now, not a hope.

## What is actually wrong

Written against the old envelope; each item below is closed by now (see Status). It is kept because the argument for the
shape — not the shape itself — is what a future reader needs.

Three shapes, not one. Only the first is a defect.

### 1. `error` carries two incompatible grammars

| | business envelope (`xhttp.ErrCode`) | transport envelope (`xhttp.SendErrorResponse`) |
|---|---|---|
| HTTP status | always 200 | the real one (401 / 403 / 404 / 409 / 500 / 503) |
| body | `{code:400, error:"domain.action", params, msg, trace}` | `{error:"unauthorized", message:"…"}` |
| meaning of `error` | a business code, two segments | a reason enum, one segment |
| `params` | yes | no |

The frontend has one resolver and applies one formula to both:

```js
const key = res.error ? `error.${res.error}` : ''
if (key && te(key)) return t(key, res.params || {})
return res.msg || res.message || ''
```

- Before the rework: `error.unauthorized`, `error.conflict` and `error.not_found` were not keys in either bundle (none of
  the 25 domains had such a top level), so `te()` was always false and the transport path always fell through to the
  English `message`. That is where the eight English islands come from.
- And worse: if anyone had added a top-level `error.not_found` for an unrelated reason, every transport 404 would have
  silently changed from its specific sentence to that generic one, without a single call site changing. That is why the
  fix is a rename, not a key.

RPC / MCP already does this correctly: the protocol code stays in `error.code` and the business code travels in
`error.data.error`. The HTTP side merged the two to save one field name.

### 2. `msg` is both operator diagnostics and the user-facing fallback

`msg` is meant to be English text for logs and `curl`, and it was also `formatError`'s last resort. One channel cannot be
closed without closing the other, so any path without a code showed English to the user. Closed by P3: no frontend path
reads `msg` any more, and the backend sends it only under `XHTTP_DIAGNOSTICS`.

### 3. `code` duplicates the HTTP status, and `507` is itself a status code

`code` only ever took 200 / 400 / 507 while the response was already an HTTP 200. `507 Insufficient Storage` inside an
HTTP 200 body gave one fact two identities. It was also load-bearing — the canvas branches on `err.code === 507` in
`Workbench.vue` — so it could not simply be deleted: the status had to carry the outcome first (P2), and the branch had to
read `err.status` in the same commit as the field went away (P3).

### The cost was already being paid

- `desktop/src/tenant/utils/assetTransfer.js` sniffed `content-type` to tell a successful zip from a failed JSON body,
  because the status code could not: `if (!res.ok || contentType.includes('application/json'))`. P3 removed the sniff.
- `desktop/src/tenant/components/settings/http.js` existed only because of this and said so in its own comment
  ("只看 `response.ok` 会漏判"). P1 deleted it: one client now owns both halves of the decision.

## Scale

Measured 2026-11-30:

| Fact | Number |
|---|---|
| `ErrCode` call sites in Go | 1453, in 64 files |
| distinct codes | 205 |
| `SendErrorResponse` sites | 27 (18 of them 401) |
| raw `await fetch(` in the desktop sources | 49 files |
| hand-written `body.code !== 200` / `=== 507` | ~134, in 34 files |
| shared request layer | none — `platform/api.js` covers the platform subtree only |

The last row decides everything: without a shared client there is no single place where a protocol can be changed.

After P1 the same measurement reads: one `fetch` — inside `src/net/client.js` — and two hand-written `code` checks, both
in `AssetMarket.vue` (install / import needs the failure `data`). Everything else asks the client.

After P3: zero `code` fields in the envelope (the status carries the outcome), the transport field is `reason`, and the
only "did this fail" test in the frontend is `isBizError` — one expression, in one file.

## Three depths

### L1 ✅ — body shape only (`error` → `reason`, drop `code`)

Not worth doing alone, and that is still true: dropping `code` required the frontend to stop reading it first. It shipped
as the last step, as a consequence of L3, not as an alternative to it.

### L2 ✅ — typed error codes (Go side)

The cleanest win per unit of risk, and it needed no call-site changes: a table of the 205 codes, plus a test that walks the
sources and asserts every literal belongs to it. Shipped ahead of everything below.

### L3 ✅ — real HTTP status codes

The most standard end state and the only part that was a genuine rework. It had a hard prerequisite: the 49 `fetch` sites
funnelled through one client — P1 did that, the console included. Skipping it would have produced a backend on the new
protocol with a frontend on the old assumptions — worse than before, because the 134 hand-written checks would not have
disappeared, they would each have gained a second condition.

## Staging

| Phase | Content | Ships independently | Exit criterion |
|---|---|---|---|
| P0 ✅ | `desktop/src/net/client.js` — neutral, session injected by each subtree | yes, zero risk | shipped 2026-11-30 — new code uses it, nothing existing moved |
| P1 ✅ | the 45 `fetch` files, subtree by subtree: settings → agents → skills → flows → capabilities → workbench, then the console | yes, one batch per subtree | shipped 2026-11-30 — 47 tenant files / 232 call sites on the client, `settings/http.js` deleted, `platform/api.js` reduced to a configuration of it; no `await fetch(` left outside the client |
| P2 ✅ | the business envelope carries the real status (`statusOf` in `tools/xhttp`); the body is unchanged | yes | shipped 2026-11-30 — every module builds, no call site changed |
| P3 ✅ | drop `code`, rename the transport `error` to `reason`, make `msg` diagnostic-only | yes | shipped 2026-11-30 — the envelope carries `error` (business) or `reason` (transport), `XHTTP_DIAGNOSTICS=1` is the only way to see `msg`, `formatError` handles business codes only and falls back to `common.failed` |

P1 was the watershed. After it every remaining phase was cheap; before it, P2 was a trap.

## Decision rule (the one that was applied)

- Many screens still to be written → P0 first, and let new screens pull the rest along. The rework gets cheaper with every
  screen that never copies the old pattern. That is the branch this plan took.
- Screens essentially frozen → P1 would be pure cost, and only one argument would carry it: the open phase needs error-rate
  visibility (gateway logs, APM, `curl -f`, alerting), which an always-200 envelope does not provide.
- Only the eight English islands and the field collision matter → neither P1 nor L3. Two small edits would do it: add
  `ErrCodeStatus` (keeps the status, carries a code) and make `formatError` accept only values containing a `.`.

## Non-goals

- converting the 18 × 401 sites: the console's `onUnauthorized` localises them and clears the session, and changing how
  their status is handled would break login redirects;
- translating `msg` / `message`: AGENTS.md requires them to stay English diagnostics;
- renaming business codes: a rename has to move symbols, API fields, the database, the bundles, the docs and the
  migration scripts together (see `terminology.md`);
- touching the MCP / RPC envelope: it is already the shape this document argues for.

## Baseline this plan starts from

- section 5b of `scripts/check-locale.ps1`: an emitted code with no entry in either bundle, a one-sided key, a
  `{placeholder}` no call site fills, and a documented domain missing from `error.json` all fail `-Gate` now;
- `error-codes.md` lists the codes the extraction cannot see at the call site (`quota.*` via `quotaErrCode`, `ce.Code`,
  `flow.check.code.*`), so "never emitted" is not read as "dead".

## Open questions

- ~~how much frontend is still to be written — this decides whether P0 or P1 comes first~~: settled — P0 came first and
  P1 followed the same day, so screens written from now on inherit the client instead of the old pattern;
- ~~whether an external HTTP consumer already speaks the current envelope~~: the one consumer inside the product — the peer
  market (`admin/share/remote.go`) — already keys off `resp.StatusCode`, never off `body.code`, so it needed no change.
  What it does assume is a **peer on the new version**: an instance still answering business errors with HTTP 200 looks
  like an empty catalog rather than an error. Mixed-version sites have to upgrade together; there is no compatibility
  shim, because the old contract cannot express "over quota" without the body;
- ~~whether anything would consume the 4xx / 5xx split~~: `curl -f`, proxy logs and the gateway cover it; the frontend
  uses the 507 specifically for the quota path.
