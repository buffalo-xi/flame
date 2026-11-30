# The `http` node

Sends one HTTP request, supporting JSON / form bodies and SSE streaming responses.

## config shape

```json
{
  "http": {
    "url": "https://api.example.com/search",
    "method": "POST",
    "headers": [{"key": "Authorization", "value": "Bearer {{ .input.token }}"}],
    "params": [{"key": "q", "value": "{{ .input.q }}"}],
    "body_type": "json",
    "body": "{\"q\": \"{{ .input.q }}\"}",
    "timeout": {"enabled": true, "seconds": 30},
    "response_mode": ""
  },
  "inputs": {"q": {"type": "string", "source_type": "argument", "source_key": "q"}},
  "outputs": {
    "body": {"type": "string", "description": "response body"},
    "mode": {"type": "string", "description": "response mode"},
    "status": {"type": "number", "description": "HTTP status code"},
    "headers": {"type": "string", "description": "response headers"},
    "sse_events": {"type": "array[object]", "description": "SSE event list"},
    "stream_finished": {"type": "boolean", "description": "whether streaming finished"}
  }
}
```

## Fields

| Key | Required | Default | Meaning |
|---|---|---|---|
| `http.url` | ✅ | — | templates supported |
| `http.method` | — | `GET` | |
| `http.headers` | — | `[]` | a **`[{key,value}]` array**, not an object; values support templates |
| `http.params` | — | `[]` | appended to the query string; same array shape |
| `http.body` | — | empty | templates supported |
| `http.body_type` | — | `json` | `json` / `form`; only decides the default `Content-Type` |
| `http.response_mode` | — | empty = automatic | when empty, decided by the response `Content-Type: text/event-stream`; may also force `complete` / `sse_stream` |
| `http.timeout` | — | off | `{enabled, seconds}`; when off (or unset) there is no node-level timeout and the run limit applies |
| `http.handler` | — | — | post-processing script `{script, lang, timeout{enabled,seconds}}`; **`template` is not supported** |
| `config.inputs` | — | — | source of template values |
| `config.outputs` | recommended to write in full | filled in by the executor | the six fixed variables; it still runs if they are missing |

## Output variables

Fixed: `mode` / `status` / `headers` / `body` / `sse_events` / `stream_finished`.
The `handler` runs once in complete mode, and in SSE mode once per event plus once at the end; it may only write **custom**
variables — returning `status` / `body` / `headers` / `sse_events` is ignored (the node writes them), and a custom key must
already be declared in `config.outputs` or the write fails with `output var <name> is not defined`.

`sse_events` is an **array of objects**, not strings: `{id?, event?, data}` — `data` is always there, `id` / `event` only when
the frame carried them. In SSE mode `body` stays an **empty string** (the payload was consumed as a stream): read
`sse_events`, or concatenate the `data` fields in a handler if downstream wants one string.

## A 4xx / 5xx fails the node

`status`, `headers` and `body` are written **before** the failure is decided, so an `on_error` handler still sees what the
server answered. The error code follows the status: `401` / `403` → `auth`, `404` → `not_found`, `408` / `504` → `timeout`,
`5xx` → `connection`, any other `4xx` → `other`. When "404" is a normal answer rather than an error, catch it with
`on_error.skip.codes: ["not_found"]` (or a handler that returns `skip`).

## Outgoing edges

An ordinary node: continues along **its first outgoing edge** when done.

## Credentials: prefer global variables

The pattern is to add an input sourced from a global variable in `config.inputs`, then reference it in the header:

```json
"inputs":  { "token": {"type": "string", "source_type": "global", "source_key": "CRM_TOKEN"} },
"headers": [{"key": "Authorization", "value": "Bearer {{ .input.token }}"}]
```

The value never lands in the flow definition, an asset export carries only the reference name, and after installing into
another tenant the target tenant's value fills it in.
**Do not** write `{{ .global_vars.X }}`: that form was removed and the flow fails at load time.

Do not put tokens or passwords directly into `headers` / `params` / `body` — they are cleared by key name when listing (the
installer has to fill them in again), and carrying them across tenants is a leak.

## Common errors

- `url is required` — `url` is missing (or renders empty).
- `HTTP 404 Not Found: {...}` / `auth` / `other` — the server answered with an error status; the mapping is above, and the
  message carries the first 200 characters of the body.
- `connection` / `timeout` — a network failure, a name that does not resolve, or a timeout. A bad host is reported as
  `host not found: <host>` within a few seconds (resolution and dial have their own limits, they do not wait for the node
  timeout). To retry either one, list both codes in `on_error.retry.codes`.
- Downstream cannot get `body` in an SSE scenario — when streaming, the payload is in `sse_events` and `body` is a fixed
  empty string.

Source: `service/flow/executors/http.go`
