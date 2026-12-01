# The `code` node

Runs a script in the sandbox and assigns the returned values to declared output variables.

## config shape

```json
{
  "code": {
    "lang": "lua",
    "script": "return { total = input.a + input.b }",
    "timeout": {"enabled": true, "seconds": 10}
  },
  "inputs": {
    "a": {"type": "number", "source_type": "node", "source_ref": "2", "source_key": "total"},
    "b": {"type": "number", "source_type": "argument", "source_key": "b"}
  },
  "outputs": {"total": {"type": "number", "description": "sum"}}
}
```

## Fields

| Key | Required | Default | Meaning |
|---|---|---|---|
| `code.script` | ✅ | — | the script source; it receives an `input` object and **returns a map** |
| `code.lang` | — | `lua` | prefer `lua`; take another language only when it is listed under "workflow script languages" in the system prompt **and** the task needs something Lua cannot do (a third-party library, `xlsx` / `zip` / `pdf` output). A language written from memory only reports `unsupported_lang` at runtime. When that list is unavailable, use `lua`. `template` is also accepted here: it renders in pure Go and the rendered text is decoded as JSON into the output map (invalid JSON fails with `script`), so the template has to produce an object keyed by declared names — see [`../script-languages.md`](../script-languages.md) |
| `code.timeout` | — | not enabled → the run limit applies | `{enabled, seconds}` |
| `config.inputs` | — | — | resolved into the script's `input` |
| `config.outputs` | ✅ | — | every key the script returns must be declared here; an undeclared key fails the node with `the script returned an undeclared variable: X` |
| `config.targets` | — | — | used to write results into an **ancestor container**'s outputs/locals or into **flow variables** (`source_type: node` / `flow`) |

`config.locals` is **not read here**: locals belong to the containers (`loop` / `process` / `function`), so `validate_flow`
reports `ignored_locals` and the node tools drop the block. A returned key must be declared in `outputs` or `targets`.

## Return value

The node reads a **return value**, not stdout, and the form depends on `code.lang`:

| `lang` | How the script returns |
|---|---|
| `lua` | a top-level `return` of a table |
| `python` | assign to **`__return__`** |
| `js` | an ordinary `return` of an object |

In every language the value must be an **object whose keys are declared variable names** (outputs / targets).
`print` / `log` is not a return: it only reaches the node log, so a script that only prints succeeds with every output
empty.

Three shapes, three outcomes — the same in every language:

| The script returns | Result |
|---|---|
| an object keyed by declared names | each key is dispatched to `outputs` / `targets` |
| **nothing** (no `return`; python `__return__` left at `None`; JS `undefined` or `null`; a bare lua `return`) | **success**, and every declared output stays at its zero value |
| any other value — a number, a string, a boolean, an array | fails with `script`: `unexpected return type: <value>` (an array is not an object here: wrap it, `{ items = ... }`) |

The reasoning, the three-language examples and the same convention for every other script surface (conditions, handlers,
on_error, binding transforms) are in [`../script-languages.md`](../script-languages.md).

`template` is a compatibility surface here rather than a scripting language: it renders text in-process and decodes it into
the output map, so it keeps working when code execution is disabled for the tenant and costs no sandbox round trip — but it
cannot compute, every string value has to be wrapped in the `json` function (`{"note": {{ json .input.n }}}`), and nothing
interrupts a large `range`. The desktop language picker does not offer it on this node. Prefer `lua`.

A missing or **empty** `code.script` is **only a creation warning** — the node is still created, then fails at run time with
`script not found` (an empty script is refused, not treated as "does nothing"). Missing `config.outputs` is a warning too: the
node runs, but every returned variable is rejected as undeclared. Fill both in even when the tool reports success.

## Output variables

There is no fixed output; everything comes from `config.outputs`. Returning an **undeclared** key fails outright
(`the script returned an undeclared variable: X`), it is not silently dropped; a declared variable that is not returned stays empty.

`outputs.<name>.type` is a declaration, not a conversion: it seeds the zero value (`""` / `0` / `false` / `[]`) and documents
the shape on the canvas. The value the script returns is stored **as-is** — returning `42` for a `string` variable stores the
number `42`, and nothing validates or coerces it. (`assign` is the node that converts by type; `code` does not.)

When this step writes into an ancestor container (e.g. a `function`'s outputs) through `config.targets`, the keys belong in
`targets`, not in `outputs` — that is a complete declaration, and `validate_flow` does not ask for `config.outputs` as well.
Never declare the same name in both sets (`declared in both outputs and targets`).

## Outgoing edges

An ordinary node: continues along **its first outgoing edge** when done.

## Common errors

- `unexpected return type: X` — the script returned something that is not an object (a number, a string, a boolean, an
  array); return `{ name = value }` instead. Returning nothing is not this error: that succeeds, see the table above.
- `script not found` — the `code` sub-object exists but `script` is not a string, or it is empty / whitespace only.
- `the script returned an undeclared variable: X` — a returned key was not declared in `outputs` / `targets` (a `locals`
  declaration does not count: this node keeps none).
- `variable declared in both outputs and targets` — a variable name may appear in only one of the three.
- `run-context variables (env/argument/builtin sources) are read-only and cannot be assignment targets` — only ancestor container
  variables and flow variables are writable; writing a flow variable does not trigger output bindings above it (bindings apply
  only to `source_type: node`).
- `the platform has not enabled this capability for the tenant` — script execution is disabled platform-wide; retrying is
  useless, ask an administrator.
- A sandbox worker is unreachable → `connection` (retryable); a language the platform does not support → `config`.

Source: `service/flow/executors/code.go`, `script_exec.go`
