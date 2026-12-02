# How to read the Tools screen

Three tabs, three independent counts: **the tool catalog excludes plugins and custom tools**, so only the
three numbers added together make up the whole.

## The four sections of the catalog

| Section | What it is | What you can do |
|---|---|---|
| Tool groups | Sets you build yourself | Create / edit / delete; members are single tools or natural groups, never nested |
| Built-in tools | Shipped with the code, read-only | Details, see who uses it |
| Remote connections | MCP / RPC we call out to | Refresh the list, check availability, see references |
| Local flows | This tenant's rpc endpoints | Whether it is exposed or internal, jump to the endpoints screen |

## This screen does not grant anything

Granting happens in **Agents → Settings → Tool configuration**: the "Tool grant" sidebar has three
sections (required / usable / denied), and changes only take effect once you save the configuration.

The tools screen answers "what do we have and can it be used", not "which agent may use it".

## There are six reasons a tool is unavailable

Platform has not opened the capability, platform disabled it, the plugin is not enabled, the connection
is not enabled, the tenant does not allow it, or the target cannot run. The tool is still listed, greyed
out; "Details" shows which one applies.

"Target cannot run" only occurs on local workflow endpoints, and only means a **deprecated** workflow: no
entry point can call it (not even a debug run), while the endpoint row survives — switch the workflow back
to normal in the workflow list. The agent grant panel drops it and states the reason instead of handing a dead
tool to the model.

"Never released" is **not** this reason: a draft run (the debug chat, the supervisor) reads the draft and
calls it fine, so it only carries a blue "draft runs only" mark, with the explanation in Details. A production
run drops the tool and states the reason — release a version before going live.

Endpoint exposure is **not** one of them: that switch only governs callers from outside the tenant. An agent
of this tenant calls a workflow endpoint (`local__<name>`) either way — an internal-only endpoint can be
granted to an agent. On screen, "exposed / internal only" and "available / unavailable" are two separate
marks; neither stands in for the other.

**Platform policy wins**: tenant-side grants, and even the "unrestricted tools" switch, cannot override a
platform capability that was never opened or was disabled.

"Tenant does not allow it" is a different layer: this tenant switched that class of write operations off
under **Settings → Agent permissions** (for example "allow releasing versions"), so the tools cannot be
granted and are not bound at run time either. Only a person can turn the switch back on; no tool changes
it.

## The plugins tab

The switch in the corner only submits enabled / disabled; it does not touch configuration. The
implementation is picked in the "Configuration" sidebar:

- **Main implementation**: the model only sees this one.
- **Fallback chain**: retried in order when the main one fails. Configuration errors (a missing key, for
  example) do not fall back.
- "Try once" runs the current configuration for real.

When the platform disabled it, the switch is greyed out and a yellow bar says whether it is a global
disable or one for this tenant.

## The custom tools tab

The implementation is a **script** (python / js / lua / sh), not HTTP. The order is: create → save (the
`tools/<name>/` directory is only created on save) → edit the code in the directory editor → try it →
release a version.

Note: "try" only runs **saved** code, so the button is greyed out while the form or a file has unsaved
changes; "allow network access" additionally needs the egress capability opened by the platform.

On the keyboard: ESC in the directory editor leaves for the tool list, and while the configuration sidebar
is open ESC closes the sidebar first; either way, unsaved configuration or files are confirmed first.

## Do not mix up the two directions

- **Remote connections**: we call out and use someone else's tools.
- **Local flows**: we expose our own rpc endpoints to others; the exposure switch lives on the endpoints
  screen, not here.
