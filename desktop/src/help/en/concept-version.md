# Save, release, switch production, load into draft, unrelease

Agents, skills, custom tools and flows all have versions. Five actions look alike; their scopes are not.

## What each action does

| Action | Touches the draft | Touches production | When to use it |
|---|---|---|---|
| Save | writes | no | Day-to-day editing; save as often as you like |
| Release | reads (must already be saved) | moves to the new version | You want production calls to use the new content |
| Switch production | **no** | moves to an older version | Something went wrong and it must be rolled back now |
| Load into draft ("load into canvas" for flows) | overwrites | **no** | Start over from an old version, or drop the draft back to what is live |
| Unrelease | no | **takes the current version off production** (history, endpoints and permissions untouched) | You want to take it down for a while, or you are about to delete the entity |

## Viewing a version is read-only

Every row in the version drawer has "View": for an agent / skill / custom tool it opens the file tree that version froze, and clicking a file shows its body; for a flow it opens the canvas that version froze, plus the definition summary (name, description, timeout, execution limit, variables, entry arguments). It does not leave you staring at an empty right-hand side: an agent opens `AGENT.md` from the root, a skill opens `SKILL.md` (falling back to the first `.md`), a custom tool opens `main.py` - or `TOOL.json` when there is no `main.py` - and a flow opens on the whole graph. Only when nothing matches does it stay empty and wait for a click. The whole preview is read-only - it does not touch the draft, production, or the history record.

A flow preview zooms, pans and shows what each node holds, but dragging, connecting, editing and deleting do nothing, and there is no autosave - it renders the frozen copy of that version, not the current draft.

Clicking a node switches the right-hand column to the "Node properties" tab, marked "Read-only" in the header: fields are greyed out, inputs cannot be typed into and dropdowns do not open, but the panel scrolls and explanatory text can be selected and copied. Nothing done here writes back to that version, and nothing writes back to the draft. The button next to the title hides the column when you want the graph alone; click it again, or click any node, to bring it back.

It is a different action from "Load into draft": use View to find out what the live version says, and Load only when you really want that old content back in the draft (it overwrites what you are editing).

## An entity with a released version cannot be deleted

Before an entity (agent / skill / custom tool / flow) can be deleted, nothing may be released: with v3 live the
delete is refused and the answer points at "unrelease". Unrelease only clears the live pointer — the draft and the
history stay, so you can release again later; after a delete the version history goes with the entity. Deprecating
does not block a delete: deprecation is already the stop step.

## Version numbers are never reused

Every release takes the highest number ever issued + 1, and a deleted number is not handed out again: delete v3 and the
next release is v4. So `v3` always names exactly one release, which is what makes it safe to quote in a release ticket, an
audit trail or a conversation.

The only version cannot be deleted, not even after an unrelease: an empty history leaves nothing to roll back to. Delete
the entity itself if the whole history should go.

## The draft and production are two different things

The draft is what you are editing; production is what real calls (MCP / RPC / endpoints / other flows)
actually run.

So "saved" does not mean "live": saving writes the draft, production still runs the previous version
until you release.

## The three states in the header

- **Unreleased**: never released, not callable from outside.
- **v3 · changed**: production runs v3 and the draft is newer — calls still hit v3.
- **v3**: the draft and production match.

The "unreleased" tag on the list card says the same thing: there is no formal version a caller can use.

## Grants and bindings do not travel with a version

A version carries the **definition** only. **Who may call it** (grants, skill bindings) is always the
current configuration, and rolling a version back does not roll them back — they stay what they were.

The exception: an agent's "unrestricted tools" and "skill discovery" switches are part of the
definition, so loading a draft version writes those back.

## Why "load into draft" is not a rollback

A rollback means "production changes now", and that is **switch production**. Loading into the draft only
changes your working copy — production is untouched, so using it as a rollback looks like it worked when
nothing happened.
