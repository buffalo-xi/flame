# 错误信封重修：选项、成本与分期

中文 | [English](error-envelope-rework.md)

这是一份决策文档，不是缺陷报告。当前信封是能用的：后端发出的每个码在两份语言包里都有条目，而且
`scripts/check-locale.ps1 -Gate` 现在会在这一点被破坏时报错。这里记录的问题更窄 —— 产品还在开放阶段，*现在把信封规范化
值不值，以及修到哪一层？*

简要结论：有两层值得做（码表、前端统一请求层），第三层（真实 HTTP 状态码）只有在请求层先做完的前提下才值得。只做第三层
会让代码库比现在更脏。

## 状态（2026-11-30）

业务信封携带真实状态码：`tools/xhttp` 的 `statusOf` 把结论（200 / 400 / 507）映射成 HTTP 状态，
**1453 个 `ErrCode` 调用点一个都没改** —— 到 P3 那个整数离开 body 时也没改。五个模块全部编译通过，RPC 契约测试仍然通过。

P1 同一天落地，覆盖整个应用：`desktop/src/net/client.js` 是唯一的请求层，租户子树 47 个文件、232 个调用点全部走它，
控制台也并了进来，所以 **client 之外一个 `await fetch(` 都不剩**。租户实例在 `tenant/config/api.js` 里创建
（`createClient({ getToken })`，刻意不传 `onUnauthorized`：工作台里的 401 只报错，不掉会话），`settings/http.js` 已删除；
`platform/api.js` 退化为同一 client 的配置：自己的基址、自己的令牌、`unwrap` 到 `data`，以及一个 `onUnauthorized` ——
清控制台会话并抛出控制台自己的「会话失效」文案（网关的 `message` 是英文短语，不能进本地化提示条）。资产包下载向 client
要原始响应，失败时用 client 的 `errorFrom` 造错，所以下载失败仍然说「下载失败」，而不是「无法解析的响应」。

有两处仍然自己读 body，且是有意的：`AssetMarket.vue` 的安装 / 导入要看失败信封里的 `data`（`can_overwrite`、
`suggested_name`），所以它取原始响应，再用 client 的 `readJson` 解析。

对下文分析的一处修正：L3 并不要求先把 49 个 `fetch` 点全部收口。陷阱比那窄 —— 只有「在读 body **之前**就判
`response.ok`」的站点会丢掉原因，这样的站点一共 15 处（`LlmTab`、`ServerAuthTab`、`Skills`）。client 取代的正是这 15
处；其余裸 fetch 站点本来就是静默失败，迁移没有改动它们的处理方式。

翻转还暴露了一个隐性缺陷，值得记下来：控制台的 `!resp.ok` 分支把错误的 `code` 硬编码成 0，而这个分支现在排在
`payload.code !== 200` 之前 —— 超配额失败会在传给调用方之前丢掉 507 身份，而调用方正是按它分支的。这个判定现在归
`errorFrom`（一处，管两种信封），而它保住的身份就是状态码 —— 507 本来就只需要活在状态码里。

L2 也已落地：`nexus/shared/errcodes` 是唯一清单，该包里的测试会在调用点使用未登记字面量时让构建失败 ——
像 `agent.not_foud` 这样的拼写错误再也不会静默上线。

P3 也交付了，而它是唯一改变「形状」而不是「管道」的一步：业务失败是真实状态码下的 `{error, params, data, trace}`
（整数 `code` 已删除），传输层失败是 `{reason, message}`（字段不再叫 `error`），`msg` 只有实例带
`XHTTP_DIAGNOSTICS=1` 时才发出。`formatError` 只处理业务码，查不到条目时给通用失败文案 —— 再也不回落到英文诊断。
另外三处连带变化：SSE 的 `RUN_ERROR` 帧用同一个字段名（`error`）；`Workbench.vue` 的配额分支改看 `err.status`；
`assetTransfer.js` 的 `content-type` 嗅探删掉了 —— 状态码是真的，没什么可猜的。

这份计划没有未完成项了。P3 的完成判据（「`formatError` 只处理业务码」）现在是代码的性质，不是愿望。

## 到底哪里有问题

以下是对旧信封的记述；每一条现在都已关闭（见「状态」）。留下来是因为后来的人需要的是「为什么是这个形状」，不是形状本身。

三个形状问题，不是一个。只有第一个算缺陷。

### 1. `error` 一个字段名承载两套互不兼容的语法

| | 业务信封（`xhttp.ErrCode`） | 传输信封（`xhttp.SendErrorResponse`） |
|---|---|---|
| HTTP 状态 | 恒为 200 | 真实状态码（401 / 403 / 404 / 409 / 500 / 503） |
| body | `{code:400, error:"域.码", params, msg, trace}` | `{error:"unauthorized", message:"…"}` |
| `error` 含义 | 业务码，两段式 | 原因枚举，单段 |
| `params` | 有 | 没有 |

前端只有一个解析函数，对两种语法套同一个公式：

```js
const key = res.error ? `error.${res.error}` : ''
if (key && te(key)) return t(key, res.params || {})
return res.msg || res.message || ''
```

- 返修前：`error.unauthorized`、`error.conflict`、`error.not_found` 在两份语言包里都不是 key（25 个域里没有这样的顶层），
  所以 `te()` 恒为 false，传输层永远落到英文 `message` —— 那 8 处英文孤岛就是这么来的。
- 更糟的是：如果有人为了别的原因加了一个顶层 `error.not_found`，所有传输层 404 会在没人改任何调用点的情况下，从原来那句
  具体英文静默变成那句通用文案。所以这里的修法是改名，不是加 key。

RPC / MCP 那条路本来就是对的做法：协议码留在 `error.code`，业务码放 `error.data.error`。HTTP 这边为了省一个字段名把两者
合并了。

### 2. `msg` 同时是运维诊断和用户兜底

`msg` 按规范是给日志和 `curl` 看的英文，但它同时是 `formatError` 的最后兜底。一条通道没法只关一头，于是任何没有码的路径
都会把英文显示给用户。P3 关掉了：前端不再有任何路径读 `msg`，后端也只在 `XHTTP_DIAGNOSTICS` 下才发。

### 3. `code` 与 HTTP 状态重复，而 `507` 本身就是个状态码

`code` 只取 200 / 400 / 507，而响应已经是 HTTP 200 了。`507 Insufficient Storage` 塞进 HTTP 200 的 body，等于一个事实两张
身份证。而且它是承重墙 —— `Workbench.vue` 里有按 `err.code === 507` 的分支 —— 所以不能直接删：必须先让状态码承载结论
（P2），再在同一个提交里把分支改成 `err.status`、把字段删掉（P3）。

### 代价已经在付

- `desktop/src/tenant/utils/assetTransfer.js` 靠嗅探 `content-type` 区分「成功的 zip」和「失败的 JSON」，因为状态码帮不上
  忙：`if (!res.ok || contentType.includes('application/json'))`。P3 把这个嗅探删了。
- `desktop/src/tenant/components/settings/http.js` 就是为这件事而存在的，它自己的注释也写着「只看 `response.ok` 会漏判」。
  P1 把它删了：这个判断的两半现在归一个 client 所有。

## 规模

2026-11-30 实测：

| 事实 | 数字 |
|---|---|
| Go 侧 `ErrCode` 调用点 | 1453，跨 64 个文件 |
| 不重复的码 | 205 |
| `SendErrorResponse` 调用点 | 27（其中 18 个是 401） |
| 桌面源码里手写 `await fetch(` | 49 个文件 |
| 手写 `body.code !== 200` / `=== 507` | 约 134 处，34 个文件 |
| 统一请求层 | 没有 —— `platform/api.js` 只覆盖平台子树 |

最后一行决定一切：没有统一 client，就没有一个可以改协议的单点。

P1 之后同样的实测读数是：只剩一个 `fetch` —— 就在 `src/net/client.js` 里 —— 手写的 `code` 判断只剩两处，都在
`AssetMarket.vue`（安装 / 导入要看失败信封的 `data`）。其余一律问 client。

P3 之后：信封里一个 `code` 字段都不剩（结论由状态码承载），传输层字段是 `reason`，前端判断「这次是不是失败」只有一处
表达式（`isBizError`），在一个文件里。

## 三层

### L1 ✅ —— 只改 body 形状（`error` → `reason`、删 `code`）

单独做不值得，这一点仍然成立：删 `code` 要求前端先不再读它。它作为最后一步、作为 L3 的后果交付，而不是 L3 的替代。

### L2 ✅ —— 错误码类型化（Go 侧）

单位风险下最干净的收益，而且零调用点改动：205 个码一张表，再加一个遍历源码、断言每个字面量都属于该表的测试。
它先于下面所有内容上线。

### L3 ✅ —— 真实 HTTP 状态码

最标准的终态，也是唯一算得上「重修」的一层。它有个硬前置：49 个 `fetch` 点必须先收进一个 client —— P1 已做完，控制台
也在内。跳过这一步，得到的是「后端新协议 + 前端旧假设」—— 比返修前更糟，因为那 134 处手工判断不会消失，只是各自多了一个
条件。

## 分期

| 阶段 | 内容 | 可独立上线 | 完成判据 |
|---|---|---|---|
| P0 ✅ | `desktop/src/net/client.js` —— 中性，会话由各子树注入 | 是，零风险 | 2026-11-30 已交付：新代码在用，存量一行没动 |
| P1 ✅ | 按子树迁移那 45 个 `fetch` 文件：settings → agents → skills → flows → capabilities → workbench，最后是控制台 | 是，每个子树一批 | 2026-11-30 已交付：租户侧 47 个文件 / 232 个调用点走 client，`settings/http.js` 删除，`platform/api.js` 退化为它的配置；client 之外不再有 `await fetch(` |
| P2 ✅ | 业务信封携带真实状态码（`tools/xhttp` 的 `statusOf`），body 不变 | 是 | 2026-11-30 已交付：五个模块编译通过，调用点零改动 |
| P3 ✅ | 删 `code`、传输层 `error` 改名 `reason`、`msg` 降级为仅诊断 | 是 | 2026-11-30 已交付：信封只带 `error`（业务）或 `reason`（传输），`msg` 只有 `XHTTP_DIAGNOSTICS=1` 才发，`formatError` 只处理业务码、查不到给 `common.failed` |

P1 是分水岭。做完它，剩下每一步都便宜；没做它，P2 是陷阱。

## 决策规则（实际走的那条）

- 前端还要写很多页面 → 先做 P0，让新页面把其余部分拖着走。每多一个没复制旧模式的页面，重修就便宜一分。**本方案走的就是这条。**
- 页面基本定型 → P1 是纯成本，只有一条理由撑得起来：开放阶段需要错误率可见性（网关日志、APM、`curl -f`、告警），
  而恒 200 的信封提供不了。
- 只在意那 8 处英文孤岛和字段撞名 → P1 和 L3 都不做，两个小改即可：加 `ErrCodeStatus`（保留状态码、携带码），并让
  `formatError` 只接受含 `.` 的值。

## 非目标

- 不去改那 18 个 401 调用点：控制台的 `onUnauthorized` 已经在本地化它们并清理会话，改它们的状态处理会弄坏登录跳转；
- 不翻译 `msg` / `message`：AGENTS.md 要求它们保持英文诊断文本；
- 不重命名业务码：重命名必须同时改符号、接口字段、数据库、语言包、文档和迁移脚本（见 `terminology.md`）；
- 不动 MCP / RPC 信封：它本来就是这份文档主张的形状。

## 本方案的起点

- `scripts/check-locale.ps1` 第 5b 段：发出的码在任一语言包里没有条目、某条 key 只有一边有、句子里的 `{占位符}` 没被调用点
  填上、文档写到的域在 `error.json` 里缺小节 —— 现在都会让 `-Gate` 失败；
- `error-codes.md` 列出了脚本在调用点看不见的码（`quota.*` 由 `quotaErrCode` 选、`ce.Code`、`flow.check.code.*`），
  所以「从未发出」不会被误读成「死条目」。

## 待定问题

- ~~前端还要写多少 —— 这决定先做 P0 还是先做 P1~~：已有答案 —— P0 先做，P1 当天跟上，此后写的新页面直接继承 client，
  而不是继承旧模式；
- ~~是否已有外部 HTTP 消费方在对端说着当前信封~~：产品内唯一的消费方是对端市场（`admin/share/remote.go`），它一直看
  `resp.StatusCode`，从不读 `body.code`，所以一行没改。它假定的是**对端已升级**：还在用 HTTP 200 回业务失败的实例，看起来像
  「目录为空」而不是报错。版本不一的站点必须一起升级，因为没有兼容层 —— 旧契约根本无法在不读 body 的前提下表达「超配额」；
- ~~4xx / 5xx 的区分到底有没有消费方~~：`curl -f`、代理日志和网关就在用；前端则专门用 507 走配额引导。
