# 工作流版本的只读预览

中文 | [English](flow-version-preview.md)

**状态：已落地（Desktop）。** 本文定义版本抽屉里「查看」看到什么，以及只读画布怎么搭。《改造前漏在哪》一节保留着：每一条都是一个看起来多余、直到你知道它挡住了什么才成立的守卫。

## 为什么版本需要一块自己的画布

发布出去的版本冻结的是整张图 —— 节点、连线、坐标、每个节点的配置。在这份方案之前，版本抽屉的「查看」只给定义摘要（名称、描述、超时、执行上限、变量、入口参数）。工作流的定义就是图本身，摘要回答不了「这一版长什么样」，而看图的另一条路是**载入画布** —— 那会覆盖草稿。用一个会覆盖草稿的动作回答一个只读问题，是不成立的。

所以预览会挂**第二个 `Flow` 实例**，带 `readonly`，数据来自版本详情接口返回的**冻结图数据**（不是当前草稿），放在定义摘要旁边。

## 改造前漏在哪

第一版只读关掉的是写入**回调**（`desktop/src/tenant/components/flows/Flow.vue` 里的 `readonlyGuard`），没有关掉提供这些入口的界面。预览里当时还能看到：

| 漏的地方 | 位置 | 后果 |
|---|---|---|
| 悬停「⋯」菜单 | 21 个节点组件里的 `.more-icon-wrapper` | 菜单写着「删除节点 / 设置断点 / 删除分支」，点了没反应 —— 菜单在说谎 |
| 图标即触发器 | `LayoutNode.vue`、`CommentNode.vue` | 悬停节点图标就弹「删除节点」 |
| 缩放把手 | `LoopNode` / `ProcessNode` / `FunctionNode` 的 `.resize-handle`、`CommentNode` 的 `.resize-indicator` | 仍然能改节点尺寸（只动本地 DOM），冻结的版式被拖歪 |
| 连接点 | 每个节点的 `.custom-handle` | 悬停冒出「＋」，邀请一次不可能发生的连线 |
| 评论文字 | `CommentNode.vue` 的 textarea | 能打字；`updateData` 是空操作，改动静默消失 |
| 缩放控件的锁 | `<Controls />` 默认 `show-interactive` | 按下去会调 `setInteractive()`，把 `nodesDraggable` / `nodesConnectable` / `elementsSelectable` 重新打开 —— 真正的洞 |
| 节点点击 | `@node-click="readonlyGuard(handleNodeClick)"` | 把「选中」当成写入拦掉了，属性面板永远打不开 |

最后一行是用户最先撞上的：在预览里想搞清楚「这个节点干什么」，答案就是编辑器那块属性面板。

## 两个已定决策

1. **右侧列是页签式的，节点属性只是其中一个页签。** 弹窗左边是画布，右边一列放「版本」（定义摘要）和「节点属性」（编辑器那块 `PropsPanel`，docked + 只读）两个页签。点节点切到节点页签，点空白回到版本页签。备选方案 —— 像编辑器那样把面板浮在画布上 —— 先试过，被否决：在弹窗里它会遮住半张图，而展示整张图正是预览存在的理由。
2. **只读按面板粒度管控，不按字段改**。面板正文改成一个 `<fieldset :disabled>` —— 里面每个原生控件由浏览器强制禁用 —— 再加四个 div 驱动的 Element Plus 部件的 `pointer-events: none`。面板的四个写入事件同样压在画布那道守卫后面，所以界面锁永远不是预览与草稿之间的唯一一道。为了预览里能改一个值去手改 21 份表单不值得；代价写在《代价》一节。

## 只读契约

| 类别 | 行为 | 手段 |
|---|---|---|
| 可用 | 平移、缩放、`fitView`、MiniMap、**点节点查看** | 正常绑定 |
| 可读 | 所有字段值、节点备注、变量；纯文本仍可选中 | 禁用表单 + CSS 锁定 |
| 消失 | 节点「⋯」菜单、缩放把手、连接点、可编辑的评论、编辑器头部（保存 / 发布 / 端点）、缩放控件里的锁 | 画布根上一个类 + `Controls` 一个属性 + 评论框的 `readonly` |

要守住的不变量就是编辑器已经依赖的那条：**只读下没有任何一条路回到草稿** —— 不 `update:diagram`、不自动保存、不改 `nodes`、不接调试通道。在页签里渲染属性面板不能成为例外，所以画布把节点交出去（`node-inspect`），而不是自己再持有一块面板。

## 落地方式

### `desktop/src/tenant/components/flows/Flow.vue`

根节点加修饰类，预览的 chrome 就从一处统一定义：

```vue
<div ref="flowRootRef" class="flow" :class="{ 'flow--readonly': readonly }" @click="handleFlowClick">
```

```vue
<Controls :show-interactive="!readonly" />
```

画布点击与节点点击不再整体套 guard，而是各自分叉 —— 「查看」是读，「哪个页签在显示」是本地 UI 状态。只读下画布不自己开面板，而是把节点**抛出去**，由宿主决定面板放在哪：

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
  // ...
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
  // ... 原有实现不变
}
```

`node-inspect` 是唯一新增的绑定，归宿主所有。画布点击与节点点击**不套 guard**（`@click="handleCanvasClick"`、`@node-click="handleNodeClick"`）：它们需要的只读行为写在函数内部，前面加一道 guard 反而会把预览里唯一该接的那个点击吞掉。其余绑定继续套。`Flow.vue` 自己渲染的那块 `PropsPanel` 仍然收下这个标志，但只读下 `showPropsPanel` 永远不会被置真 —— 那一块始终是关着的，屏幕上只有宿主那一份。

**守卫必须在脚本里生成，不能写在模板里。** `@node-click="readonlyGuard(handleNodeClick)"` 绑不上处理器：Vue 把调用表达式编译成内联语句，最终传给组件的 prop 是 `$event => (readonlyGuard(handleNodeClick))` —— guard 执行了，它返回的处理器被丢掉，**编辑器里一样点不动**。这个坑已经踩过一次，症状就是节点点击失效（连带的还有连边、边右键、画布落点新增）。所以模板绑引用：

```js
const guarded = {
  connect: readonlyGuard(onConnect),
  edgeClick: readonlyGuard(onEdgeClick),
  // 属性面板的写入和画布写入死在同一道闸上。下面的 CSS 锁只是给人看的，不是规则：
  // 以后新加的控件，或者 Element Plus 内部结构一变，都不能成为回到图上的路。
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

为什么分开：连边和边点击在预览里压根不该有合法形态，套 guard 是对的；点节点恰恰是预览**想要**的那一个手势，所以交给函数内的分支去区分「查看」和「选中并打开编辑器」。面板的四个写入无论如何都套 guard —— 表单锁是启发式的，guard 才是契约。

文件末尾那段非 scoped `<style>`（已经在改 `.vue-flow__node` 调试样式的那块）加：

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

连接点用 `visibility: hidden` 而不是 `display: none` 不是审美问题：`@vue-flow/core` 的 `getHandleBounds()` 读 handle 元素的 `getBoundingClientRect()` 来锚定每条边，矩形归零会把所有边拽到节点左上角。

### `desktop/src/tenant/components/Flows.vue`

预览弹窗持有这一列：左边画布，右边一列 `el-tabs`，由 `node-inspect` 决定显示哪个页签。节点页签里渲染的是同一块 `PropsPanel`，docked：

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

弹窗一个写入事件都不接，也不传 `flow-id`：`readonly` 下 fieldset 本来就拦住了输入，没接的 `@update-node` 也就没有变成通路的可能，而没有 flow id 的面板压根没有运行通道可订阅。首次打开、还没点过节点时显示空状态。

高度由弹窗自己定义 —— `height: calc(100vh - 12vh)`、`margin-bottom: 0` —— 而不是让一块 `vh` 高度的舞台去定义它。弹窗比窗口高时，滚动的是 `.el-overlay-dialog`，而它是在遮罩后面悄悄滚的：那条滚动条看起来就像整页被滚动了。72vh 的舞台 + 头部 + 弹窗自身的 padding + 默认的 50px 下边距，在矮屏上足以越线。两个视口高度、一份预算：顶部 5vh、底部留白 7vh，外加 2vh 余量应付横向滚动条（`vh` 不会把它减掉）。舞台随之改成 `flex: 1; min-height: 0`，吃掉头部剩下的空间，于是剩下的滚动条只会在画布、摘要列和节点表单内部。

「版本信息」页签是要读的摘要，不是逐格扫的表单：名称和描述是两行正文；四个运行限额每行两个装在小卡片里（布尔值是带颜色的 `el-tag`，`-1` 显示成「按系统上限」而不是一个 -1 的限额）；流程变量与环境变量是带着类型的小标签；入口参数是唯一那块内部滚动的盒子。第一版用的是一列 `el-descriptions`，四个短标量占了四整行，其余全被挤到折叠线以下。

这一列可以收起：一个 `previewSideOpen` 管右列的 `v-show`，画布本来就是 `flex: 1`，收起来宽度自动归它，不用第二套布局。点节点会把它重新打开 —— 把一个节点「看」进一块藏起来的面板，等于点了没反应；点空白则保持你刚才的选择。开关放在弹窗头部而不是浮在图上：浮在画布上的按钮第一个要盖住的就是节点，而画布恰恰是预览存在的理由。

这一列的滚动条是「安静」的 —— 和节点面板对表单用的同一条规则：指针进了滚动区才出现滑块。这里的两个滚动区（摘要、入口参数）本来都可以一直滚，常驻一条灰杠会变成页签的默认长相，而不是「下面还有」的提示。靠 `scrollbar-color` / `scrollbar-width` 实现，并对 Chrome 121 以前用 `::-webkit-scrollbar` 兜底；兜底那条会给轨道常驻占位，所以滑块出现时不会把指针底下的文字挤动。

### 共享的调试单例

预览不能碰调试通道。`useFlowDebug()` 是模块级单例，而组件的生命周期两头过去都在无条件碰它 —— 挂载会清掉编辑器的运行状态，卸载会掐掉它正在跑的会话。这两处现在都在 `!props.readonly` 后面；理由保留，因为单看任何一个调用都不显得危险。

挂载时执行的是 `resetRunData()`，清的是编辑器的运行卡片、节点结果、日志、visited / failed 高亮，关掉预览也回不来：

```js
// 冻结的版本没有会话。`resetRunData()` 清的是编辑器那次运行的模块级状态，所以预览三件事都跳过：
// `setFlowId` / `loadBreakpoints` 今天在没有 id 时本来就是空跑，但仍然显式跳过，
// 免得以后某次改动把它变成一条写路径。
const flowDebug = useFlowDebug()
if (!props.readonly) {
  flowDebug.setFlowId(props.instanceProps?.id)
  flowDebug.loadBreakpoints(props.instanceProps?.id)
  flowDebug.resetRunData()
}
provide('flowDebug', flowDebug)
```

卸载那一半更糟：`disconnect()` 不区分是谁调用的 —— 它向共享的 WS 发 `stop`、关连接，并把正在跑的那次运行标成**已取消**。编辑器正在跑一条流程时，开一次预览再关掉，那次运行就会断：

```js
onUnmounted(() => {
  cleanupResizeObservers()
  document.removeEventListener('click', handleClickOutside)
  // 预览从未连接过，所以不该替编辑器把连接掐掉：`disconnect()` 会向共享 WS 发 stop，
  // 并把它正在跑的那次运行标成已取消。
  if (!props.readonly) flowDebug.disconnect()
})
```

`provide` 仍然把共享对象交给预览，于是编辑器里设的断点会在冻结的图上画红点，编辑器里正在跑的运行也会通过 `useFlowDebugHighlight` 点亮预览里同 id 的节点。这一版接受：这些标记在预览里点不动（切换断点、查看节点都已守卫），而做一个替身对象要镜像节点组件调用的一整打方法。真觉得费解再改。

### `desktop/src/tenant/components/flows/flow/PropsPanel.vue`

新增 `readonly` prop，滚动容器换成禁用的 `fieldset`：

```vue
<fieldset class="panel-content" :class="{ 'panel-content--readonly': readonly }" :disabled="readonly">
```

里面的 `<input>` / `<textarea>` / `<button>` / radio / checkbox 由浏览器强制禁用，21 份节点表单一个字段都不用改。fieldset 够不到的地方，逐个关掉：

- 四个 div 驱动的 Element Plus 部件，以及所有 `el-dropdown` 触发器 —— 用 `pointer-events: none`（下拉的触发器常常只是一个 `<span>` / `<el-icon>`，比如 `StartNodePropsTreeItem.vue` 的「添加子字段」、`AssignNodeProps.vue` 的类型选择器；“它不是表单控件”恰恰就是需要这条额外规则的那类情况）；
- `startEditLabel()` 直接返回，节点名不可编辑（并改成 `cursor: default`）；
- 备注块绑 `:contenteditable="!readonly"`；
- `updateNodeNote()`、`openBindingEdit()`、`handleShowVariableSelect()` 直接返回 —— 这些浮层编辑器渲染在 fieldset 之外，属于兜底。

面板头部加一个 `flow.propsPanel.readonly` 标记，说明为什么点不动。

样式上要复位 `fieldset` 的默认值、锁住 div 驱动的部件和下拉触发器、把浏览器静默禁用的控件调灰。复位**必须无条件**，因为换元素这件事编辑器也在吃：`fieldset` 的 UA 样式 `min-inline-size: min-content` 会把面板里本来会换行的宽表变成横向滚动条，而一个「预览功能带出来的编辑器回归」是最难被追到的：

```css
/* fieldset 自带 border / padding / margin / min-inline-size。面板的滚动容器四种都要复位，两种模式都复位：
   编辑器里节点表单突然不换行了，没人会顺着这条线找到这里。 */
fieldset.panel-content {
  margin: 0;
  padding: 0;
  border: 0;
  border-top: 1px solid #eee;
  min-width: 0;
  min-height: 0;
}

/* 这些是 div 驱动的（或由 span 打开的），禁用的 fieldset 拦不住，只能靠指针。 */
.panel-content--readonly :is(.el-select, .el-switch, .el-input-number, .el-slider, .el-dropdown) {
  pointer-events: none;
}

/* 原生 disabled 是强制的但没有样式（Element Plus 只给自己的 is-disabled 类上样式）。 */
.panel-content--readonly :is(input, textarea, button):disabled {
  opacity: 0.6;
  cursor: not-allowed;
}
```

### `desktop/src/tenant/components/flows/flow/CommentNode.vue` 与 `nodeTypes.js`

评论的 textarea 是画布上唯一真正的输入框，给它一个 `readonly` prop 绑到 textarea；这一处 CSS 办不到（`pointer-events: none` 会连文字都选不中）。prop 通过 `createNodeTypes` 传入，`Flow.vue` 提供 `isReadonly` getter，只有 `comment` 这一项传 —— 另外 24 项不动。

### 文案与文档

- `desktop/src/locales/{zh-CN,en}/flow.json`：`flow.propsPanel.readonly`（只读 / Read-only），以及这一列自己的文案 —— `flow.versionPanel.tabInfo` / `tabNode` / `tabNodeEmpty`、摘要底下那句说明、给「限额没打开」用的 `viewLimitUnset`，以及头部开关用的 `sideHide` / `sideShow`。`viewName` / `viewDescription` 随标签列一起去掉了。
- `desktop/src/help/{zh-CN,en}/page-flows.md`、`concept-version.md`：版本预览那段补一句「点节点可以只读查看它的属性」，并说明要改仍走**载入画布**（会覆盖草稿）。

## 对编辑器的影响

预览是同一个包里第二个 `Flow` 实例，上面的每一处改动在编辑器里都会执行。`readonly` 不传时，编辑器看到的是：

| 改动 | 编辑器里的效果 |
|---|---|
| `readonly` prop（`default: false`） | fieldset 不禁用，与本改动之前没有差别 |
| `:contenteditable="!readonly"` | 渲染成 `contenteditable="true"`，与原先硬编码一致 |
| 根类名、`Controls` 开关 | 没有 `flow--readonly` 类，`show-interactive` 仍为 `true` |
| `guarded` 对象 | guard 对每次调用直接放行 |
| `node-inspect` 事件 | 永不触发：只有只读分支会 emit 它，编辑器那块面板照旧自己打开 |
| `startEditLabel` / `updateNodeNote` / `openBindingEdit` / `handleShowVariableSelect` | 早返回永不触发 |
| fieldset 元素 + 复位 | UA 样式被抹平，面板保持自己的布局 |
| `CommentNode` 的 `readonly` | 默认 `false`，只有 `comment` 类型会拿到这个标志 |
| 挂载初始化 / 卸载清理 | 编辑器自己的 `setFlowId` / `loadBreakpoints` / `resetRunData` / `disconnect` 照旧执行；预览既不清运行数据，也不关共享连接 |
| 语言包键、帮助文档 | 纯文案 |

编辑器里**不能**出现的两件事（评审时看这两条就够）：模板里再写 `readonlyGuard(...)` 内联调用（见《守卫必须在脚本里生成》），以及 guard 的判据不是 `props.readonly`。

## 验证

在 `desktop/` 跑 `npm run build`（`prebuild` 会跑语言包与帮助文档门禁），再手动过一遍。

预览弹窗：

1. 悬停节点 —— 没有「⋯」、没有缩放把手、没有「＋」；悬停布局 / 注释节点的图标不出菜单。
2. 打开一个版本 —— 右列停在「版本」，切到「节点属性」页签看到空状态。点节点 —— 右列切到该节点的「节点属性」并给节点描边；点空白回到「版本」并连描边一起收掉（清了 `selectedNode`）。两个页签下 `×` / `Esc` 都能关掉弹窗。
3. 节点页签内 —— 字段灰掉且无响应，内容能滚动，纯文本能选中复制；它自己那对「属性 / 执行结果」页签点不动。

「版本信息」页签上：四个限额每行两个，布尔值是带颜色的标签，关掉的限额（`-1`）显示成「按系统上限」而不是 `-1`，变量是带类型的小标签，入口参数在自己的盒子里滚动。这里的滚动条只在指针进入时出现 —— 移出去摘要就没有杠，移进来才出现且文字不位移；入口参数盒子同理。

头部开关能把整列收起（画布吃掉让出来的宽度，抬头那行简介照旧可读），再点一次展开；收起状态下点节点会带着该节点把列打开，点空白则保持收起。

任意窗口高度下（把窗口压到 600px 左右试试）：窗口边缘不出现滚动条，弹窗跟着缩小，改成画布和右列各自内部滚动。

编辑器（同一条代码路径，只是 `readonly` 不传 —— 这是回归清单）：

4. 点节点能打开面板；宽度仍是 470px，**没有横向滚动条**，内容上方那条 `border-top` 还在。
5. 长表单（llm / intent / process）能滚到底，滚轮不会穿透到画布。
6. 节点名仍能点开改名，备注可编辑，绑定编辑器能打开，变量选择器能弹出，两个页签都能切。
7. 面板左边缘仍能拖宽，`Esc` 仍能关。
8. 拖 handle 连线、工具栏选节点后点画布落点、边右键菜单 —— 三条都走 `guarded`，同时验证没有哪处模板绑定退回成内联 `readonlyGuard(...)`。
9. `Controls` 里的锁按钮仍能切换拖拽。
10. 编辑器里留着运行结果时，打开一次版本预览再关掉 —— 运行卡片、节点结果、日志都还在。预览不能调 `resetRunData()`。
11. 编辑器里正跑着一条流程时做同样的事 —— 运行继续出帧，卡片最后是 `running` / `done`，绝不会变成 `cancelled`。预览不能调 `disconnect()`。

## 代价

- **只有非控件文字能复制。** 原生禁用的 `<input>` 不能聚焦，值选不中；被指针锁住的部件连内容一起锁。提示语、描述、备注仍可选。要让字段值也能复制，得把表单换成只读渲染 —— 21 个文件，明确不在这一版。
- **少数入口仍会弹出菜单然后什么都不做。** 指针锁覆盖原生控件、四个 div 部件和所有 `el-dropdown`；行级 `@click` 打开的编辑提示（比如 `StartNodePropsTreeItem.vue` 里描述那一格）不去逐个追，因为它写不进去 —— 契约在 guard，不在 CSS。
- **这一列是固定宽度，且比编辑器的面板窄。** 460px、不能拖，编辑器的面板是从 470px 起可拉伸的。宽表单（llm / intent / process）在这里换行会多一些。这是决策 1 接受的代价：浮层读起来更舒服，但遮住了图，而把列加宽就是在啃画布 —— 那正是它该让出来的地方。
- **「执行结果」页签点不开。** 它和其他按钮一起被禁用；预览里没有一次运行，只读画布也不带 flow id，那个页签本来就是空的。

## 非目标

- 不是版本之间的 diff，也不是运行历史查看器。
- 不做编辑，不做局部编辑（「只改个名字」），也不做从预览另存为草稿。
- 不碰版本详情接口 —— 冻结的图数据它今天就已经返回。这份方案只覆盖 Desktop。
