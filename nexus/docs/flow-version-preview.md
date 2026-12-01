# Read-only preview of a flow version

[中文](flow-version-preview.zh.md) | English

**Status: shipped (Desktop).** This document defines what "View" on a released flow version does and how the read-only canvas
is built. The section *What leaked before this design* is kept on purpose: each entry is a guard that looks redundant until
you know what it closes.

## Why a version needs its own canvas

A released version freezes the graph — nodes, edges, positions, every node's configuration. Before this plan the version
drawer's "View" opened a definition summary (name, description, timeout, execution limit, variables, entry arguments) and
nothing else. For a flow the graph *is* the definition, so the summary could not answer "what did this version look like",
and the only other way to see a graph was **Load into canvas** — which overwrites the draft. That is a destructive answer to
a read-only question.

The preview therefore mounts a second `Flow` instance with `readonly`, fed by the frozen diagram the version detail API
returns (not the current draft), beside the definition summary.

## What leaked before this design

The first read-only pass closed the write *callbacks* (`readonlyGuard` in `desktop/src/tenant/components/flows/Flow.vue`),
not the UI that offers them. What a user saw in the preview:

| Leak | Where | Effect |
|---|---|---|
| Hover "⋯" menu | `.more-icon-wrapper` in 21 node components | Offers *Delete node* / *Set breakpoint* / *Delete branch*; a click does nothing, so the menu lies |
| Icon-as-trigger menus | `LayoutNode.vue`, `CommentNode.vue` | Hovering the node icon pops *Delete node* |
| Resize grips | `.resize-handle` on `LoopNode` / `ProcessNode` / `FunctionNode`, `.resize-indicator` on `CommentNode` | Node size still changes (local DOM only), the frozen layout drifts |
| Connect handles | `.custom-handle` on every node | A "+" appears on hover and invites a connection that cannot happen |
| Comment text | `CommentNode.vue` textarea | Typing works; the edit reaches `updateData`, which is a no-op, so it silently vanishes |
| Zoom-control lock | `<Controls />` defaults to `show-interactive` | Pressing it calls `setInteractive()`, which re-enables `nodesDraggable` / `nodesConnectable` / `elementsSelectable` — a real hole |
| Node click | `@node-click="readonlyGuard(handleNodeClick)"` | Selection was treated as a write, so the properties panel never opened |

The last row is the one users notice first: in a preview you want to ask "what does *this* node do", and the answer is the
same panel the editor uses.

## Decisions

1. **The right-hand column is tabbed, and node properties are one of the tabs.** The dialog keeps the canvas on the left and
   a column on the right with *Version* (the definition summary) and *Node properties* (the same `PropsPanel` the editor uses,
   docked and read-only). Clicking a node switches to the node tab; clicking the pane goes back to the version tab. The
   alternative — overlaying the panel on the canvas, as the editor does — was tried first and rejected: in a dialog it hides
   half the graph, which is the one thing the preview exists to show.
2. **Read-only granularity is enforced per panel, not per field.** The panel body becomes a `<fieldset :disabled>`, which the
   browser honours for every native control inside, plus `pointer-events: none` for the four Element Plus widgets that are
   div-driven. The panel's four write events also stay behind the same guard the canvas uses, so the UI lock is never the only
   thing between a preview and the draft. Editing a value in a preview is not worth 21 hand-edited forms; the consequence is
   stated under *Trade-offs*.

## The read-only contract

| Category | Behaviour | Mechanism |
|---|---|---|
| Usable | Pan, zoom, `fitView`, MiniMap, **click a node to inspect it** | Normal bindings |
| Readable | Every field value, node note, variables; plain text stays selectable | Disabled form + CSS lock |
| Gone | Node "⋯" menu, resize grips, connect handles, editable comment, editor header (save / release / endpoints), the zoom-control lock | One class on the canvas root, one prop on `Controls`, `readonly` on the comment textarea |

The invariant to preserve is the one the editor already relies on: **in read-only mode no path leads back into the draft** —
no `update:diagram`, no autosave, no `nodes` mutation, no debug-channel wiring. Rendering the properties panel in the tab must
not become the exception, which is why the canvas hands the node out (`node-inspect`) instead of owning a second panel.

## Implementation

### `desktop/src/tenant/components/flows/Flow.vue`

Root gets a modifier class; the preview's chrome is then styled from one place:

```vue
<div ref="flowRootRef" class="flow" :class="{ 'flow--readonly': readonly }" @click="handleFlowClick">
```

```vue
<Controls :show-interactive="!readonly" />
```

The pane click and the node click stop being guarded wholesale — each gets a read-only branch instead, because "inspect" is
a read and "which tab is showing" is local UI state. In read-only mode the canvas *emits* the node instead of opening a panel
of its own, so the host decides where the panel lives:

```js
const emit = defineEmits(['update:diagram', 'dirty-change', 'graph-change', 'node-inspect'])

const handleCanvasClick = (event) => {
  // Read-only: the pane is the way back to the version tab - there is nothing to add or place here. Clearing `selectedNode`
  // as well is what drops the outline; switching the tab alone would leave the last inspected node framed.
  //
  // This handler is a DOM listener on the VueFlow root, not the `paneClick` emit (VueFlow has no `click` event, so the
  // binding falls through to the root element), which means it also sees clicks that landed on a node - after the node's
  // own handler has just switched to the node tab. Those must pass through, or the tab switches back in the same click.
  // The zoom and minimap panels are navigation, not "somewhere else" either.
  if (props.readonly) {
    if (event.target?.closest?.('.vue-flow__node, .vue-flow__panel')) return
    selectedNode.value = null
    emit('node-inspect', null)
    return
  }
  // ... existing body, unchanged
}

const handleNodeClick = (event) => {
  // A read-only click is an inspect, not a selection: it hands the frozen node to the host and writes nothing back into
  // the graph. `selectedNode` alone is enough for the highlight - every node component derives its `.selected` class from
  // the injected ref, so no node.selected round-trip through Vue Flow is needed.
  if (props.readonly) {
    if (event.node.type === 'layout' || event.node.type === 'comment') return
    const targetId = event.node.type === 'entry' ? event.node.parentNode : event.node.id
    const target = (targetId && getNodeById(targetId)) || event.node
    selectedNode.value = target
    emit('node-inspect', target)
    return
  }
  // ... existing body, unchanged
}
```

`node-inspect` is the only new binding, and the host owns it. The pane click and the node click are bound **unguarded**
(`@click="handleCanvasClick"`, `@node-click="handleNodeClick"`): the read-only behaviour they need lives inside the function,
and a guard in front of them would swallow the very click a preview is supposed to accept. Everything else stays guarded.
`PropsPanel` still receives the flag for the one instance `Flow.vue` renders itself, but in read-only mode `showPropsPanel`
is never set — that instance stays closed, and only the host's copy is ever on screen.

**Guarded handlers are built in script, never written in the template.** `@node-click="readonlyGuard(handleNodeClick)"`
does not bind a handler: Vue compiles a call expression into an inline statement, so the emitted prop is
`$event => (readonlyGuard(handleNodeClick))` — the guard runs, the handler it returns is thrown away, and the click does
nothing *in the editor too*. That mistake shipped once and produced exactly this symptom (node click dead, and with it edge
right-click, connection and the canvas "add node" placement). The bindings therefore reference a plain object:

```js
const guarded = {
  connect: readonlyGuard(onConnect),
  edgeClick: readonlyGuard(onEdgeClick),
  // The panel's writes die at the same boundary as the canvas's. The CSS lock below is a courtesy to the eye, not the rule:
  // a widget added later (or an Element Plus component whose internals change) must not be able to reach the graph.
  updateNode: readonlyGuard(handleUpdateNode),
  updateNodeData: readonlyGuard(handleUpdateNodeData),
  updateArguments: readonlyGuard(handleUpdateArguments),
  updateLimits: readonlyGuard(handleUpdateLimits)
}
```

```vue
@connect="guarded.connect" @edge-click="guarded.edgeClick"
@click="handleCanvasClick" @node-click="handleNodeClick"

<PropsPanel
  :readonly="readonly"
  @update-node="guarded.updateNode"
  @update-node-data="guarded.updateNodeData"
  @update-arguments="guarded.updateArguments"
  @update-limits="guarded.updateLimits"
  ... />
```

Why the split: connect and edge click have no legitimate form in a preview at all, so a guard is right; a node click is the
one gesture a preview *wants*, so it is handled by a branch that distinguishes "inspect" from "select and open the editor".
And the panel's four writes stay guarded regardless of what the UI looks like, because the forms are a heuristic and the guard
is the contract.

In the file's non-scoped `<style>` block (the one that already styles `.vue-flow__node` debug chrome):

```css
/* Read-only preview: pan and zoom stay, every edit affordance goes. The "more" menu, the resize grips, and the two nodes
   that hang their menu on the icon itself. Handles keep their box and only lose visibility - Vue Flow measures handle
   rects to anchor edges, so display:none would move every edge to the node's top-left corner. The node keeps
   `cursor: pointer`: a click now switches the right-hand column to that node's properties. */
.flow--readonly .more-icon-wrapper,
.flow--readonly .resize-handle,
.flow--readonly .resize-indicator {
  display: none !important;
}

.flow--readonly .icon-wrapper {
  pointer-events: none;
}

.flow--readonly .custom-handle {
  visibility: hidden !important;
}
```

`visibility: hidden` rather than `display: none` on the handles is not cosmetic: `getHandleBounds()` in `@vue-flow/core`
reads `getBoundingClientRect()` of the handle elements to anchor each edge. A zero-sized rect would drag every edge to the
node's top-left corner.

### `desktop/src/tenant/components/Flows.vue`

The preview dialog owns the column: the canvas takes the left, an `el-tabs` column takes the right, and `node-inspect`
decides which tab is showing. The node tab renders the same `PropsPanel`, docked:

```vue
<Flow :readonly :instance-props="previewDefinition" @node-inspect="onPreviewNodeInspect" />

<el-tabs v-model="previewSideTab" class="wf-preview-tabs">
  <el-tab-pane :label="t('flow.versionPanel.tabInfo')" name="info"> ... </el-tab-pane>
  <el-tab-pane :label="t('flow.versionPanel.tabNode')" name="node">
    <PropsPanel v-if="previewNode" docked readonly :selected-node="previewNode"
                @close="previewSideTab = 'info'" />
    <div v-else class="wf-preview-node-empty">{{ t('flow.versionPanel.tabNodeEmpty') }}</div>
  </el-tab-pane>
</el-tabs>
```

```js
// The canvas owns "which node", this dialog owns "where it is shown": a click switches to the node tab, clicking the pane
// goes back to the summary. A `null` node means the inspector is empty, not that the tab should disappear.
const onPreviewNodeInspect = (node) => {
  previewNode.value = node || null
  previewSideTab.value = node ? 'node' : 'info'
}
```

The dialog passes none of the panel's four write events, and no `flow-id`: with `readonly` the fieldset blocks input anyway,
an unbound `@update-node` has nothing to become, and a panel without a flow id has no run channel to subscribe to. The empty
state covers the first open, before any node has been clicked.

The dialog defines its own height — `height: calc(100vh - 12vh)`, `margin-bottom: 0` — instead of letting a stage in `vh`
define it. `.el-overlay-dialog` is the element that scrolls when the dialog is taller than the window, and it does so silently
behind a modal: that scrollbar reads as the page having scrolled. A 72vh stage plus header, the dialog's own padding and the
default 50px bottom margin is enough to cross that line on a short screen. Two viewport heights, one budget: 5vh at the top,
7vh of air at the bottom, 2vh of slack for a horizontal scrollbar (which `vh` does not subtract). The stage is then
`flex: 1; min-height: 0` and fills what the header leaves, so the only scrollbars left are the ones inside the canvas, the
summary column and the node form.

The *Version* tab is a summary to be read, not a form to be scanned field by field: name and description are prose, the four
run limits sit two per row in small cards (a boolean is a coloured `el-tag`, and `-1` prints as *system cap* rather than as a
limit of minus one), flow and environment variables are chips carrying their declared type, and the entry arguments are the
one block that scrolls. A one-column `el-descriptions` was the first attempt; it gave four short scalars four full rows and
left everything else below the fold.

The column can be collapsed. One `previewSideOpen` flag drives `v-show` on the column; the canvas is already `flex: 1`, so it
takes the freed width without a second layout. A node click reopens it — inspecting a node into a hidden panel is a click
that does nothing — while a pane click leaves it as the reader left it. The toggle sits in the dialog header rather than
over the graph: a floating button is the first thing to cover a node, and the canvas is the one thing a preview exists to
show.

Scrollbars in the column are quiet, the rule the node panel already applies to its forms: the thumb appears while the pointer
is inside the box that scrolls. Both scrollers here — the summary and the arguments box — are always scrollable, so a
permanent stripe would be the tab's default look rather than a hint that there is more. `scrollbar-color` / `scrollbar-width`
carry it, with an `::-webkit-scrollbar` fallback for Chrome before 121; the track stays reserved in that fallback, so showing
the thumb never reflows the text under the pointer.

### The shared debug singleton

A preview must not touch the debug channel. `useFlowDebug()` is a module-level singleton, and both ends of the component's
life cycle used to touch it unconditionally — mounting wiped the editor's run state, unmounting killed its running session.
Both calls now sit behind `!readonly`; the reasoning is kept because neither looks dangerous on its own.

Mounting ran `resetRunData()`, which clears run cards, node results, logs and visited / failed marks that belong to the
editor, and closing the preview did not bring them back:

```js
// A frozen version has no session. `resetRunData()` clears module-level state that belongs to the editor's live run, so the
// preview skips all three: `setFlowId` / `loadBreakpoints` are no-ops without an id today, and they are guarded anyway so a
// later change cannot quietly turn this into a write path.
const flowDebug = useFlowDebug()
if (!props.readonly) {
  flowDebug.setFlowId(props.instanceProps?.id)
  flowDebug.loadBreakpoints(props.instanceProps?.id)
  flowDebug.resetRunData()
}
provide('flowDebug', flowDebug)
```

Unmounting was the worse half: `disconnect()` is not scoped to the instance that calls it — it sends `stop` over the shared
socket, closes it, and marks whichever run is in flight as *cancelled*. Opening a preview while the editor was running a flow
and closing it stopped that run:

```js
onUnmounted(() => {
  cleanupResizeObservers()
  document.removeEventListener('click', handleClickOutside)
  // A preview never connected, so it must not disconnect on the editor's behalf: `disconnect()` sends `stop` over the shared
  // socket and marks the run that is still in flight as cancelled.
  if (!props.readonly) flowDebug.disconnect()
})
```

`provide` still hands the preview the shared object, so the editor's breakpoints paint their dots on a frozen graph, and a run
streaming in the editor lights up same-id nodes in the preview (via `useFlowDebugHighlight`). Accepted for now: the marks are
inert in a preview (toggling and inspecting are guarded), and a stand-in would have to mirror a dozen methods the node
components call. Revisit if it confuses readers.

### `desktop/src/tenant/components/flows/flow/PropsPanel.vue`

A new `readonly` prop, and the scrolling body becomes a disabled `fieldset`:

```vue
<fieldset class="panel-content" :class="{ 'panel-content--readonly': readonly }" :disabled="readonly">
```

Native controls inside — `<input>`, `<textarea>`, `<button>`, radio and checkbox inputs — are then enforced by the browser,
so none of the 21 node forms needs a per-field change. What a fieldset cannot reach, and how each is closed:

- the four div-driven Element Plus widgets and every `el-dropdown` trigger — `pointer-events: none` (a dropdown is often
  opened by a bare `<span>` / `<el-icon>`, e.g. the add-child menu in `StartNodePropsTreeItem.vue` or the type picker in
  `AssignNodeProps.vue`, so "it is not a form control" is exactly the case that needs the extra rule);
- `startEditLabel()` returns early, so the node name is not editable (and gets `cursor: default`);
- the note block binds `:contenteditable="!readonly"`;
- `updateNodeNote()`, `openBindingEdit()` and `handleShowVariableSelect()` return early — belt and braces for the overlay
  editors that render outside the fieldset.

A `flow.propsPanel.readonly` badge in the panel header says why nothing responds.

Styles: reset the `fieldset` defaults, lock the div-driven widgets and dropdown triggers, grey the controls the browser
disables silently.
The reset is **unconditional**, because the element swap happens in the editor too — `fieldset`'s UA
`min-inline-size: min-content` turns the panel's wrapping forms into a horizontal scrollbar, and an editor regression traced
back to a preview feature is the worst kind of surprise:

```css
/* fieldset ships border / padding / margin / min-inline-size. The panel's scroller resets all four, in both modes: an
   editor whose node forms stop wrapping is a regression nobody would trace back here. */
fieldset.panel-content {
  margin: 0;
  padding: 0;
  border: 0;
  border-top: 1px solid #eee;
  min-width: 0;
  min-height: 0;
}

/* These are div-driven (or opened by a span), so a disabled fieldset does not stop them: the pointer has to. */
.panel-content--readonly :is(.el-select, .el-switch, .el-input-number, .el-slider, .el-dropdown) {
  pointer-events: none;
}

/* Native `disabled` is enforced but not styled (Element Plus greys its own `is-disabled` class, not the attribute). */
.panel-content--readonly :is(input, textarea, button):disabled {
  opacity: 0.6;
  cursor: not-allowed;
}
```

### `desktop/src/tenant/components/flows/flow/CommentNode.vue` and `nodeTypes.js`

The comment's textarea is the only real input on the canvas. It gets a `readonly` prop bound to the textarea; CSS cannot do
this one (`pointer-events: none` would also stop text selection). The prop is threaded through `createNodeTypes` with an
`isReadonly` getter supplied by `Flow.vue`, and only the `comment` entry passes it — the other 24 entries are untouched.

### Copy and docs

- `desktop/src/locales/{zh-CN,en}/flow.json`: `flow.propsPanel.readonly` (只读 / Read-only), plus the column's own copy —
  `flow.versionPanel.tabInfo` / `tabNode` / `tabNodeEmpty`, the note under the summary, `viewLimitUnset` for a switched-off
  limit, and `sideHide` / `sideShow` for the header toggle. `viewName` / `viewDescription` went away with the label column.
- `desktop/src/help/{zh-CN,en}/page-flows.md` and `concept-version.md`: the version-preview paragraph says a node can be
  inspected read-only, and that changing anything still requires **load into canvas** (which overwrites the draft).

## Editor impact

The preview is a second `Flow` instance in the same bundle, so every change above also runs in the editor. What the editor
sees with `readonly` unset:

| Change | Effect in the editor |
|---|---|
| `readonly` prop (`default: false`) | the fieldset is not disabled; nothing here diffs from today |
| `:contenteditable="!readonly"` | renders `contenteditable="true"`, same as the hardcoded attribute |
| root class, `Controls` flag | no `flow--readonly` class; `show-interactive` stays `true` |
| `guarded` object | guard passes every call straight through to the handler |
| `node-inspect` emit | never fires: only the read-only branches emit it, and the editor's own panel opens the old way |
| `startEditLabel` / `updateNodeNote` / `openBindingEdit` / `handleShowVariableSelect` | early returns never trigger |
| fieldset element + reset | UA styling neutralised, so the panel keeps its own layout |
| `CommentNode` `readonly` | default `false`; only the `comment` node type is handed the flag |
| debug init on mount / teardown on unmount | the editor's own `setFlowId` / `loadBreakpoints` / `resetRunData` / `disconnect` run as before; a preview neither wipes the run state nor closes the shared socket |
| locale key, help topics | copy only |

What the editor must **not** do, and what a reviewer should check: wrap a handler in `readonlyGuard(...)` inside a template
(see *Guarded handlers are built in script*), or gate a guard on anything but `props.readonly`.

## Verification

`npm run build` in `desktop/` (its `prebuild` runs the locale and help gate), then by hand.

On the preview dialog:

1. Hover a node — no "⋯", no resize grip, no "+"; hovering the layout / comment icon opens no menu.
2. Open on a version — the right column shows *Version*, and the *Node properties* tab shows its empty state. Click a node —
   the column switches to *Node properties* on that node and the node is outlined; a pane click goes back to *Version* and
   drops the outline, because it clears `selectedNode`. `×` and `Esc` close the dialog from either tab.
3. Inside the node tab — fields are greyed and inert, the content scrolls, plain text can be selected and copied, and the
   panel's own 属性 / 执行结果 tabs do not switch.
On the *Version* tab: the four limits sit two per row, booleans are coloured tags, a switched-off limit (`-1`) reads as the
system cap instead of `-1`, variables are chips carrying their type, and the entry arguments scroll inside their own box.
Scrollbars there are hover-only — move the pointer out and the summary shows no bar, move it in and one appears without the
text shifting; the arguments box behaves the same on its own.

The header toggle collapses the column — the canvas takes the freed width and the overview line is still readable — and
expands it again; clicking a node while collapsed brings the column back on that node, while clicking the pane leaves it
collapsed.

At any window height (try ~600px): no scrollbar appears at the window edge, the dialog shrinks with it, and the canvas plus
the column scroll internally instead.

In the editor (the same code path with `readonly` unset — this is the regression list):

4. Clicking a node opens the panel; its width is still 470px, there is **no horizontal scrollbar**, and the `border-top` rule
   above the content is still there.
5. A long form (llm / intent / process) scrolls to the bottom, and the wheel does not leak through to the canvas.
6. The node name still opens the inline rename, the note is editable, the output-binding editor opens, the variable picker
   opens, and both tabs switch.
7. The panel's left edge still resizes it; `Esc` still closes it.
8. Connect by dragging a handle, place a node after picking it from the toolbar, and open the edge context menu — all three
   run through `guarded`, so they double as the check that no template binding went back to an inline `readonlyGuard(...)`.
9. The lock button in `Controls` still toggles dragging.
10. With run results on screen, open a version preview and close it — run cards, node results and logs are still there. The
    preview must not call `resetRunData()`.
11. With a run in flight, do the same — the run keeps streaming and its card ends up `running` / `done`, never `cancelled`.
    The preview must not call `disconnect()`.

## Trade-offs

- **Only non-control text can be copied.** A natively disabled `<input>` cannot be focused, so its value cannot be selected,
  and a pointer-locked widget takes its contents with it. Hints, descriptions and the note stay selectable. Recovering copy
  for field values means replacing the forms with a read-only rendering — 21 files, deliberately out of scope.
- **Some affordances still open a menu and then do nothing.** The pointer lock covers native controls, the four div-driven
  widgets and every `el-dropdown`; a row-level `@click` that opens an edit prompt (e.g. the description cell in
  `StartNodePropsTreeItem.vue`) is not worth chasing, and it cannot write — the guard is the contract.
- **The column is fixed and narrower than the editor's panel.** 460px, not draggable, while the editor's panel resizes from
  470px. Wide forms (llm / intent / process) therefore wrap a little more here. Accepted with decision 1: the overlay read
  better but hid the graph, and a wider column would eat the canvas it is supposed to leave alone.
- **The 执行结果 tab is unreachable.** Its buttons are disabled with the rest of the form; a preview has no run, and the
  read-only canvas carries no flow id, so the tab would be empty anyway.

## Non-goals

- Not a diff between versions, and not a run history viewer.
- No editing, no partial editing ("just the label"), no save-as-draft from the preview.
- Not touching the version-detail API — the frozen diagram is already returned today. Desktop-only.
