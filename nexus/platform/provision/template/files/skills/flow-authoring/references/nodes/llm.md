# The `llm` node

Calls the model once for a text result (streaming supported). Three fixed output variables; scripts may only write custom
variables.

## config shape

```json
{
  "llm": {
    "gateway_model": "",
    "messages": [
      {"role": "system", "content": "You are a data analyst"},
      {"role": "user", "content": "Write 3 key points from this data: {{ .input.data }}"}
    ],
    "params": {"temperature": 0.3, "max_tokens": 800},
    "response_mode": "complete"
  },
  "inputs": {"data": {"type": "string", "source_type": "node", "source_ref": "2", "source_key": "body"}},
  "outputs": {
    "content": {"type": "string", "description": "reply text"},
    "reasoning_content": {"type": "string", "description": "reasoning trace"},
    "tool_calls": {"type": "array[object]", "description": "tool call list"}
  }
}
```

## Fields

| Key | Required | Default | Meaning |
|---|---|---|---|
| `llm.messages` | ✅ | — | `[{role, content}]`; `role` defaults to `user`; `content` supports templates; an empty array → `config` error |
| `llm.gateway_model` | — | empty = tenant default model | set but not found → `not_found`; a tenant with no default model also gives `not_found` |
| `llm.response_mode` | — | `complete` | accepts `complete` / `sse_stream` only; anything else is a `config` error |
| `llm.params` | — | `{}` | `max_tokens` / `temperature` / `top_p` / `extra_params` |
| `llm.handler` | — | — | post-processing script `{script, lang, timeout{enabled,seconds}}`; its `input` is described under "Handler script"; **`template` is not supported** (a `config` error, which `on_error` cannot catch) |
| `config.inputs` | — | — | source of the `{{ .input.x }}` templates |
| `config.outputs` | recommended to write in full | filled in by the executor | the three fixed variables; it runs without them (`ensureFixedOutputs` adds them), and the front end writes them all |
| `config.locals` | — | — | **not read by this node**: locals belong to the containers (`loop` / `process` / `function`), so `validate_flow` reports `ignored_locals` and the node tools drop the block. A value you need later belongs in `config.outputs` |

## Output variables

Fixed: `content`(string) / `reasoning_content`(string, only reasoning models produce it) / `tool_calls`(array[object]).
The `handler` may only write custom outputs; writing these three is blocked.

`tool_calls` is `[]` - never `null` - when the model called no tool, and it is `[]` after a `skip` as well, so a template or
a script can read its length without a nil check. Each element is `{id, name, args}`: `args` is always an object (`{}` when
the call has none), and whether the call arrived structured or as a text marker is a transport detail that is not exposed.

## Handler script

`llm.handler` runs after the model answered and may only write custom output variables (a returned fixed variable is
ignored and logged).

Its `input` is **this node's own result** - not `config.inputs`, and not the values the upstream node produced:

| Key | Value |
|---|---|
| `mode` | `complete` or `sse_stream` |
| `content` | the reply text; in `sse_stream` this is **this frame's delta**, not the text so far |
| `reasoning_content` | the reasoning text of the same scope (a frame delta in `sse_stream`) |
| `tool_calls` | the tool calls of the same scope (`[]` when there are none) |
| `done` | `true` on the frame closing the stream (`complete` runs once, with `true`) |

`sse_stream` calls the script **once per frame - the closing `done` frame included - with no state carried between calls**.
The return value must be an **object** keyed by custom output names; returning a bare string fails with `var`
(`the handler script must return a map, got string`). Inside that object a **string field is appended** to the variable and
any other value overwrites it, so accumulate with `return { acc = input.content }` - never by reading a variable back from
the previous frame. The node's own `content` output is the **whole** text (frames accumulate); only `input.content` is the
delta.

Upstream data reaches the model only through the message templates (`{{ .input.x }}`); the handler never sees it as
`input`. Declaring `config.inputs` for the handler has no effect at all.

`local` / `output` are **not** in that `input` either. This node keeps no locals at all, so `.local` stays empty even in the
`messages` templates - a value you need later belongs in `config.outputs`, read as `{{ .output.x }}`. And the handler is a
script, not a template: `{{ ... }}` written inside it arrives as a literal string.

`template` is rejected here - use `lua` / `python` / `javascript`. `validate_flow` reports it as `handler_template`; at run
time it is a `config` error, which bypasses `on_error`, so no `skip` / `retry` / `post` can rescue the node.

## Errors and retries

`on_error.retry` works on this node. `max` counts the **extra** attempts (the first call is not counted; omitting it or
setting 0 makes the whole block silent and useless), `delay_ms` is a fixed wait before every retry - there is no backoff
and no jitter. A retry re-runs the whole node, model lookup included.

The wait sits **outside** every attempt: the last attempt's `start_time` is the moment the wait ended and its `duration_ms`
covers only that attempt, so a gap between the previous node's end and this node's start is the retry delay, not work. The
`retry #n, running in Nms` line is logged on the attempt that failed. Every attempt is persisted as its own node record, but
the node row, the final status and the values downstream read all come from the **last** one.

`config` and `internal` never reach `on_error`: an unusable config (an empty `messages`, an unknown `response_mode`, a
`template` handler, an input the platform cannot resolve - `source_type: "global"` naming a variable that does not exist, or
an unknown source node) fails the run outright. Catchable codes: `not_found` (wrong `gateway_model`, or no default model),
`connection`, `timeout`, `script`, `var`, `busy`, `other`.

## Outgoing edges

An ordinary node: continues along **its first outgoing edge** when done.

## Prompts and global variables

Global variables enter the prompt through input variables: declare `{"source_type": "global", "source_key": "NAME"}` in
`config.inputs` and write `{{ .input.xxx }}` in `messages[].content`. **There is no** `{{ .global_vars.X }}` form (it was
removed; leaving it in the config makes the flow fail at load time instead of rendering `<no value>`).

The run's output language arrives the same way: declare `{"source_type": "builtin", "source_key": "language"}` and use
`{{ .input.xxx }}`. It is a BCP-47 tag such as `zh-CN`, and an **empty string** when no caller specified one. The node does
**not** append an "answer in X" rule by itself — whether the prompt says so is the author's decision, and a prompt that
should follow the language has to spell it out.

Referencing a `secret` global variable is **not blocked**, but a warning is logged: the value enters the model context, and
also `session_records` and SSE. Prefer using secrets in connection / tool configuration (`http.headers`, `mcp` / `rpc`
connection parameters) rather than in prompts.

## Common errors

- `messages must not be empty` — `messages` is an empty array or is not an array.
- `unsupported response_mode` — something like `auto` was written.
- `the handler does not support the template language` — `llm.handler.lang` is `template` (code `config`; `on_error` cannot
  catch it, so `validate_flow` reports it as `handler_template` instead).
- `model "x" is not configured in this tenant` — `gateway_model` matches no model of the tenant (code `not_found`); the
  message names the model and carries no driver text, and a plain miss writes nothing extra to the node log - `not_found`
  is the whole diagnosis. A database failure is the other case: it is logged, and reported as `other` instead.
- `no model specified and the tenant has no default model` — `gateway_model` is empty and no model is marked default
  (code `not_found`).
- `failed to get variable g: global variable "x" does not exist` — a `config.inputs` entry names a global variable the
  tenant does not have (code `config`, so `on_error.codes: ["var"]` does not match it). `validate_flow` reports it as
  `unknown_global_var` because it reads the tenant's names; fix the name there, since the run stops before the node starts.

Source: `service/flow/executors/llm.go`
