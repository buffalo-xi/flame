# 业务错误码规范

中文 | [English](error-codes.md)

前端要支持中英双语，后端的用户可见文案就不能再是「一句话」。本文定义 `error + params` 的形状，以及新增一个码要改哪里。

## 信封

`tools/xhttp/http.go` 只会写出下面三种形状之一，结果一律由 HTTP 状态码承载：

```json
{ "data": null, "trace": "host/path" }
{ "error": "endpoint.not_exposed", "params": { "name": "poet" }, "data": null, "trace": "host/path" }
{ "reason": "unauthorized", "message": "…" }
```

- 三行依次是：成功（`200`）、业务失败（`400`，配额满时为 `507`）、传输层失败（`401 / 403 / 404 / 409 / 5xx`）。
  状态码就是结论，所以代理日志、APM 规则或 `curl -f` 不必解析 body 就能看出成败 —— 这是旧的「恒 200」信封做不到的；
- 业务失败由 `error` 标记：两段式业务码，由前端翻译。**整数 `code` 字段已经不存在** —— 它只是把状态码又说了一遍，
  而让一个事实有两张身份证（HTTP 200 里塞 `507`）正是旧信封歧义的来源；
- `msg` 是给日志和 `curl` 的**英文诊断**，永远不是用户可见文案：只有实例带 `XHTTP_DIAGNOSTICS=1` 运行时才会发出，
  且没有任何前端路径渲染它。用户读到的永远是 `error` + 语言包；语言包里没有条目的码（前端比后端旧，或码是运行时拼的）
  显示通用失败文案；
- 传输层失败由 `reason` 标记，单段枚举（`unauthorized` / `forbidden` / `conflict` …），刻意不叫 `error`：
  一个字段名承载两套语法，正是这次换掉的那种歧义。这类响应目前只带 `message`，前端原样显示（翻译 `message` 是非目标，
  见 `error-envelope-rework.md`）；
- `params` 只放可展示的标量（名字、数量、上限），不放内网地址、SQL、堆栈；
- 后端发出的每个码在中英两份文案包（`desktop/src/locales/{en,zh-CN}/error.json`）都有条目，这一点一旦不成立，
  `scripts/check-locale.ps1 -Gate` 就会失败。

## 命名规则

`<域>.<动作或状态>`，全小写 + 点分隔，用词与 `nexus/docs/terminology.md` 对齐：

| 域 | 示例 | 说明 |
|---|---|---|
| `audit` | `audit.not_found`、`audit.purge_forbidden`、`audit.purge_retention`、`audit.retention_forever` | 管理审计流水条目查询；租户清理审计日志需平台授权；手动清理不得越过保留期，保留期为 0（永久保留）时禁止清理 |
| `auth` | `auth.invalid_credentials` | 登录失败（不与「用户不存在」区分） |
| `tenant` | `tenant.not_found`、`tenant.schema_taken` | `schema_taken` 对应 409 |
| `endpoint` | `endpoint.not_found`、`endpoint.not_exposed`、`endpoint.not_released` | 端点域用 expose/retract 用词；`not_released` = 目标没有正式发布过版本，管理接口拒绝对外开放（超级智能体除外：它始终按草稿运行） |
| `asset` | `asset.not_found`、`asset.not_available`、`asset.storage_unavailable`、`asset.build_conflict`（`params.build`、`data.existing`）、`asset.offer_claimed`、`asset.offer_invalid_target`（`params.target`、`params.user`）、`asset.offer_note_too_long`（`params.limit`）、`asset.offer_not_found`（`params.id`）、`asset.offer_unavailable`（`params.id`）、`asset.visibility_locked`（`params.id`） | `not_available` = 存在但未对本租户开放；`offer_*` = 一次性定向分享（已被领取、目标租户/用户无效、附言过长、分享不存在、已失效）；`visibility_locked` = 平台不能修改定向分享快照的可见范围 |
| `flow` | `flow.not_released`、`flow.deprecated`、`flow.node_limit_exceeded`（`params.count`、`params.limit`）、`flow.endpoint_exposed`（`params.names`）、`flow.last_version_undeletable`（`params.version`） | 与 `models.StatusDeprecated`「废弃」同词，界面也叫废弃。`node_limit_exceeded` = 图里的节点数超过租户配额（`flow_configs.max_node_count`），在保存与资产导入时校验。`endpoint_exposed` = 端点仍处于「对外开放」时拒绝删除（这是外部调用方可能正在用的入口）：请先「收回对外」；未对外开放的端点是流程的派生数据，随流程一起级联删除 |
| `agent` | `agent.call_depth_exceeded`、`agent.not_found` | |
| `skill` | `skill.not_found`、`skill.not_invocable`、`skill.invalid_command` | `not_invocable` = 技能存在但没开放为用户命令（`user_invocable` 未开）；`invalid_command` = `command_dispatch` 与 `command_tool` 不配套（只接受空值与 `tool`，选 `tool` 必须填目标工具） |
| `tool` | `tool.not_found`、`tool.contract_readonly` | 自定义工具（`customtools`）；`contract_readonly` 覆盖 TOOL.json 的建 / 改 / 删 / 上传 |
| `version` | `version.not_found` | 版本域，与 release / rollback / apply 同域 |
| `llm` | `llm.model_not_found`、`llm.provider_not_found`、`llm.no_default_model`、`llm.default_model_not_enabled`、`llm.purge_not_allowed`、`llm.purge_range_invalid` | 后两个表示「这一轮跑不起来，因为租户没有可用的默认模型」；属于 `ConfigError`，见「高频路径先改」里的说明。`no_default_model` = 没有任何 `is_default` 的行；`default_model_not_enabled` = 默认行在、但没配置到网关（`gateway_id` 为空） |
| `user` | `user.not_found`、`user.invalid_role`、`user.invalid_status`、`user.password_too_long` | 平台用户 / 租户用户 |
| `session` | `session.not_found` | 会话本身；令牌失效是 `auth.session_expired` |
| `run` | `run.not_found` | 运行台账的记录 |
| `mcp` / `rpc` | `mcp.connection_not_found`、`rpc.connection_not_found`、`mcp.auth_type_required` / `rpc.auth_type_required`、`mcp.invalid_auth_type` / `rpc.invalid_auth_type` | 连接域，两个协议各用各的；`auth_type` 两个来自服务端配置接口 |
| `binding` | `binding.not_found`、`binding.invalid_auth_type`、`binding.external_subject_required`、`binding.invalid_target_type`、`binding.target_id_required` | 端点 / 工具的授权绑定 |
| `toolgrant` | `toolgrant.ref_not_found`、`toolgrant.item_not_found`、`toolgrant.invalid_ref`、`toolgrant.invalid_item`、`toolgrant.invalid_grant_kind`、`toolgrant.invalid_group_name`、`toolgrant.ref_required`、`toolgrant.name_required`、`toolgrant.group_in_use`（`params.count`） | ref / item 下没有任何可用工具；`invalid_*` 表示 ref 自身格式非法 |
| `plugin` | `plugin.not_found`、`plugin.not_enabled_for_tenant`、`plugin.invalid_selection` | 插件本体在磁盘上被发现，不是租户实体 |
| `globalvar` | `globalvar.not_found`、`globalvar.in_use` | `in_use` = 引用面扫不出来；`referenced` = 扫出来了且确实有引用（带 `params.count`） |
| `peer` | `peer.not_found`、`peer.unreachable` | 对端市场（`platform/handler/peers.go`）；`unreachable` = 连不上或令牌不对 |
| `capability` | `capability.dependency_missing` | 能力开闭的依赖准入（`params.deps` 是「 / 」连接的候选清单） |
| `quota` | `quota.session_storage_exceeded`、`quota.user_sessions_exceeded`、`quota.exceeded`、`quota.llm_tokens_exceeded`（`params.scope`、`params.used`、`params.limit`）、`quota.llm_rate_limited`（`params.scope`、`params.limit`） | 对应 507；前两个由 `quotaErrCode` 按 metric 选出，最后一个是兜底。`llm_*` 是 LLM 用量计量的准入错误（租户/用户级每日/每月 token 与每分钟调用上限；在智能体/工作流运行内产生，记为运行错误） |
| `sandbox` | `sandbox.not_ready` | |
| `agentconfig` | `agentconfig.invalid_value`、`agentconfig.exceeds_system_limit` | 智能体运行参数（`platform/handler/agentconfigs.go` 与 `admin/agentconfigs`），形状同 `quota.*`：`params.field` / `params.min` / `params.limit`；本表没有 `-1`，所以 `min` 恒为 1 |
| `common` | `common.invalid_params`、`common.internal` | |

文件类统一用 `<域>.file_not_found`（`agent.file_not_found` / `skill.file_not_found` / `tool.file_not_found`）：
同一句「文件不存在」在不同域下的处置引导不同，别合并成 `common.not_found`。

「可操作性」类编码（以 agent 为例，其它域同理）：`agent.deprecated`（废弃后不可改 / 删 / 发布 /
载入 / 切版本）、`agent.invalid_name`、`agent.invalid_status`、`agent.file_too_large`（`params.limit_mb`）、
`agent.skills_dir_readonly`、`agent.last_version_undeletable`（`params.version`）、`agent.rename_failed`。
工作区文件接口每类被拒操作一个编码，调用方不必读 `msg`：`agent.path_required`、`agent.invalid_path`
（`tools.SafePath` / `checkEntryPath` 的任一规则）、`agent.invalid_rename`、`agent.file_exists`（`params.path`）、
`agent.file_required`、`agent.invalid_file_name`、`agent.delete_failed`、`agent.upload_failed`、
`agent.upload_save_failed`、`agent.session_no_owner`、`agent.invalid_doc_refs`（`.md` 里引用了密钥型全局变量）。
技能文件接口在 `skill.*` 下有一组同名后缀：`skill.path_required`、`skill.invalid_path`、`skill.file_too_large`、
`skill.file_exists`、`skill.entry_undeletable`、`skill.delete_failed`、`skill.upload_failed`、
`skill.upload_save_failed`、`skill.invalid_doc_refs`，技能 CRUD 另加 `skill.protected`、`skill.name_taken`、
`skill.owner_agent_not_modifiable`、`skill.private_no_visibility`。
自定义工具的文件接口在 `tool.*` 下用同一组后缀：`tool.path_required`、`tool.invalid_path`、`tool.file_too_large`、
`tool.file_required`、`tool.invalid_file_name`、`tool.delete_failed`、`tool.upload_failed`、`tool.upload_save_failed`。
纯运维失败（`xx 失败: <err>`）不进新编码，统一 `common.internal`，原始错误留在 `msg` 里给日志和 curl。

禁止：

- 用 `publish` / `hide` 表示资产或端点（见术语文档）；
- 只写 `error.1`、`error.2` 这类无语义编号；
- 把变量拼进 `error`（`endpoint.not_exposed.poet` 是错的，名字进 `params`）；
- 把点号编码塞进 `SendErrorResponse` 的 `reason` —— 那是**传输层原因枚举**
  （`not_found` / `unauthorized` / `forbidden` / `conflict` …），两套信封不要混；
  这类响应（如租户开通抢占的 409、`mustOwnTenant` 的 403/404）暂时仍只有 `message`，前端原样显示
  （`reason` 还没做翻译，见 `error-envelope-rework.md`）。

## 脚本在调用点看不见的码

`scripts/check-locale.ps1` 是从文本里抽码的，所以它只认三种写法：

| 写法 | 位置 | 第几个实参 |
|---|---|---|
| `xhttp.ErrCode(c, "域.码", …)` | 各 handler（`ErrCodeData` / `ErrQuotaCode` 同一模式） | 第 2 个 |
| `writeRPCErrorCode(w, id, 协议码, "域.码", …)` | `service/rpc/server/server.go` | 第 4 个 —— 第 3 个是 JSON-RPC 码 |
| `ConfigError.Code` | `service/agent/config_error.go` | 结构体字面量 |

运行时才拼出来的码它永远看不见，新增这类码时要人工兜住：

- `quota.*` —— `quotaErrCode`（`admin/agents/files.go`）按 metric 选好码再交给 `ErrQuotaCode`，调用点上没有字面量可匹配；
- `writeRPCErrorCode(..., ce.Code, ...)` —— 码走变量（`agent.ConfigError` 的 `llm.*`）；
- `flow.check.code.*` 一族 —— 属于另一份 bundle（`flow.json`），由同一个脚本的第 8 节检查。

两条容易忘、忘了就会误判的推论：「从未发出」列表里的条目不一定真死（上面这些动态码就落在那里），而抽取清单里没有的码
也不等于不存在。

`-Gate` 现在对 bundle 判定四件事，每一件坏掉时都是静默的：发出的码在两个 locale 里都有条目；两份 bundle 携带同一批 key；
句子里的 `{占位符}` 被发出它的调用点填上（否则用户读到的是裸花括号）；上面那张域表写到的域在 `error.json` 里有对应小节。

## 注册表

`nexus/shared/errcodes` 把每个码存成一份有序清单，该包里的测试会遍历源码树，发现调用点用了清单里没有的字面量就失败。
它的价值不是文档，而是：拼错一个码（`agent.not_foud`）过去能编译、能上线，最后在界面上退化成英文 `msg`，
因为那个字符串和任何东西都没有关联。

所以新增一个码是两处修改，各由不同的构建步骤把关：

1. `nexus/shared/errcodes/errcodes.go` —— 按序插入；`go test ./shared/errcodes/` 会检查每个发出的字面量都已登记
   （并检查清单保持有序，这样 diff 可读）；
2. `desktop/src/locales/{en,zh-CN}/error.json` —— 两份语言包加同一个 key，否则 `scripts/check-locale.ps1 -Gate` 失败。

分工有必要写清楚，因为很容易「修错那一个」：注册表是清单本身，闸门的正则只是初次发现孤立字面量的手段。
注册了但运行时才产生的码（`quota.*`）没有字面量可找，对它只适用第 2 步。

## 迁移方式

分三步，可分批推进，每步都能独立上线：

1. **加字段**（已完成）：
   - `tools/xhttp`：`ErrCode(c, errCode, params, msg, trace)`，业务码固定 400，旧接口不动；
     另有 `ErrCodeData(...)` —— 同名冲突这类还要带 `data`（`suggested_name` / `can_overwrite`）的
     错误走它，别为了加编码把 `data` 丢掉；
   - `nexus/service/rpc/server`：`writeRPCErrorCode(...)`，业务编码落在 `error.data`。
2. **高频路径先改**：登录、租户、端点、配额、flow 运行 —— 这几条覆盖绝大多数用户可见报错。
   已完成试点：`endpoint.not_found` / `endpoint.not_exposed`（RPC 服务端）；
   登录路径已铺：`auth.invalid_credentials` / `auth.account_not_console` / `auth.account_locked` /
   `auth.account_disabled`（`shared/auth/login.go`、`platform/handler/login.go`），
   参数非法与内部故障分别用 `common.invalid_params` / `common.internal`；
   租户：`tenant.not_found`（`platform/handler` 下 9 处，`params.name` 带 schema）；
   配额：`quota.session_storage_exceeded` / `quota.user_sessions_exceeded`，
   507 统一从 `respondQuotaErr` 发出，用 `xhttp.ErrQuotaCode`（配额按 `metric` 分编码；
  `data` 带 `scope` / `metric` / `used` / `limit`，另有 `evicted` —— 预检已经删掉的文件，界面据此说明「什么消失了」）；
   flow 运行入口（RPC 服务端）：`flow.not_released`、`flow.deprecated`，
   走 `writeRPCErrorCode` 落在 `error.data.error`。MCP 服务端按本文末节不改造；
   flow 执行层（executors 的 `rpc_target`）与被调方内部错误仍只有文案（没有编码通道）；
  **因配置缺失而跑不起来的一轮**只在 agent 层归类一次（`agent.ConfigError`：
  `llm.no_default_model` / `llm.default_model_not_enabled`），各入口按自己的协议渲染 —— SSE 对话用带 `error` 的
  `RUN_ERROR` 帧；JSON-RPC 用 `-32002` 加 `error.data.error`；MCP 用 `isError` 结果带那句话（那边没有编码通道）；
  flow 节点记 `config`；`call_agent` 把带被调方名字的句子当工具结果返回。**一律不报** `common.internal` /
  `-32603` / `ErrCodeOther`：这是操作者要改配置，报「服务端故障」会把人支到错误的方向；
   端点 / 资产的 HTTP 侧（`admin/svcendpoints`、`platform/handler`）：`endpoint.not_found`、
   `asset.not_found`，参数非法与缺上下文归 `common.invalid_params` / `common.internal`；
   资源类 not found 已扫全库（`ErrJSON(c, "... not found")` 已零残留）：`agent.*`、`skill.*`、
   `version.*`、`flow.*`、`llm.*`、`user.*`、`session.*`、`run.*`、`mcp.*`、`rpc.*`、`binding.*`、
   `toolgrant.*`、`*.file_not_found`，以及 `Authentication info(mation) not found` 统一归
   `common.internal`（这一条占全部报错点的大头，属路由/装配疏漏，`msg` 保留原文便于排障）；
   `admin/agents` 的失败类文案（废弃 / 非法入参 / 过大 / 只读 / 唯一版本）已铺 31 处；
   `admin/llmmodels`、`admin/flows`、`admin/runs`、`admin/mcpconnections`、`admin/rpcconnections`、
   `admin/svcauthbindings` 已铺 18 处（`llm.model_*` / `flow.invalid_status` / `run.*` /
   `mcp|rpc.discovery_failed` / `binding.target_not_exposed`）；
   `admin/skills`(26)、`admin/plugins`(15)、`admin/globalvars`(11) 也已铺完；
   `admin/users`(32) 已铺：`user.invalid_name` / `user.name_taken` / `user.primary_readonly` /
   `user.cannot_modify_self` / `user.last_admin_undeletable` / `user.password_*`（必填 / 过短 /
   未变 / 不正确 / 服务用户不可设），配额用 `quota.invalid_value` / `quota.self_lockout` /
   `quota.exceeds_tenant_limit` / `quota.exceeds_system_limit`（`params.field` 带字段名）；
   新建撞到租户数量上限时用 `quota.agent_limit_reached` / `quota.skill_limit_reached` / `quota.flow_limit_reached`
   （`params.used` / `params.limit`）—— 以前这里报的是 `common.internal`，等于告诉管理员"你自己的配额是服务器故障"；
   智能体运行参数（`platform/handler/agentconfigs.go` 与 `admin/agentconfigs`）在用户填的值小于 1 或超过系统级时
   改答 `agentconfig.invalid_value` / `agentconfig.exceeds_system_limit`，字段名走 `params.field`，不再是
   `common.internal`；
   `admin/customtools`(54) 已铺：`tool.invalid_name` / `tool.name_taken` / `tool.not_found` /
   `tool.invalid_contract` / `tool.deprecated` / `tool.contract_readonly`（TOOL.json 四个写口同码）/
   `tool.entry_exists` / `tool.entry_readonly` / `tool.invalid_path` / `tool.file_too_large` /
   `tool.contract_write_failed` / `tool.entry_write_failed`（部分成功语义）/
   `tool.capability_denied` / `tool.last_version_undeletable`，沙箱门用 `sandbox.not_ready`；
  `admin/share`(52) 已铺：`asset.*`（`invalid_kind` / `ref_required` / `invalid_status` / `not_owner` /
  `name_conflict` / `invalid_package` / `package_too_large` / `package_too_new` / `kind_mismatch` /
  `record_write_failed` / `install_not_found` / `stale_build` / `peer_not_available`），
  同名冲突用 `xhttp.ErrCodeData` 保住 `data.suggested_name` / `can_overwrite`；
  `platform/handler`(101) 已铺：`tenant.*`（`owner_not_found` / `owner_invalid_role` / `invalid_status` /
  `must_suspend_first`）、`user.*`（平台账号，与租户侧同码）、`peer.*`、`plugin.*`、
  `capability.dependency_missing`、`llm.preset_*`、`asset.*`，配额沿用 `quota.*`。
  至此 `ErrJSON + 中文` 在 `nexus` 已零残留（`admin/agents/session_guard.go` 那处是英文常量透出，
  中文只出现在注释里），MCP 服务端按末节不改造。
3. **前端渲染**（已完成）：语言包里维护 `error.*` 映射，统一走 `formatError(res)` —— 有条目就按码翻译并填 `params`，
   没有条目就显示 `common.failed`。组件从不渲染 `msg`（不带 `XHTTP_DIAGNOSTICS` 时它根本不发），所以后端铺一个码，
   前端只需要补一条语言包。

### 前端消费

```js
const text = te(`error.${res.error}`)
  ? t(`error.${res.error}`, res.params || {})
  : res.msg
```

`te()` 判断 key 是否存在，避免漏翻时显示 `error.xxx` 原文。

## 与 MCP / RPC 的关系

MCP / RPC 走 JSON-RPC，错误对象里要用**标准错误码**（`-32602` 等），业务编码放在 `data.error`：

```json
{ "jsonrpc": "2.0", "id": 1,
  "error": { "code": -32602, "message": "service endpoint does not exist: poet", "data": { "error": "endpoint.not_found", "params": { "name": "poet" } } } }
```

原因：外部客户端（Claude Desktop、第三方 MCP 宿主）只认 JSON-RPC 的错误码语义，
把业务编码塞进 `code` 会让它们误判为协议错误。

补充：**MCP 服务端不需要 `endpoint.*` 这两个编码**。它按 `protocol=mcp AND exposed=true`
加载端点，无权目标在注册阶段就被跳过，调用根本到不了 handler，因此不存在
「不存在 / 未开放」的运行期分支（见 `nexus/service/mcp/server/server.go`）。
MCP 的消费方是 LLM 宿主而非本项目的界面，`data.error` 对它价值很低，不必为它改造。

## 安全约束

对外入口的错误文案**不得泄漏存在性**：未授权与不存在必须用同一个 `error`（`endpoint.not_found`），
且 `params` 里只带调用方自己给的名字。这条与 `service/rpc/server/server.go` 现有的处理一致，迁移时不要破坏。

## 另见

`error-envelope-rework.md` —— 信封为什么长这样、规范化要付什么代价、以及避免「改一半」的分期安排。
