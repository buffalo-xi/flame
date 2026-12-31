# 智能体 MCP/RPC 连接工具

模型侧的使用说明是内置受保护技能 `connection-authoring`
（`nexus/platform/provision/template/files/skills/connection-authoring/SKILL.md`）。

中文 | [English](agent-connections.md)

超 Agent 可以查看本租户的 MCP/RPC 连接，并在租户允许时创建 streamable_http 连接。更新、删除、启停、stdio、
OAuth 等其余管理能力仍保留在控制台的连接设置里。

## 只读工具

- `list_connections`（可选 `kind`: `mcp` / `rpc`，`name` 过滤）：返回白名单摘要——类型、id、名称、显示名、描述、
  传输方式、是否启用、脱敏后的 URL（去掉查询串与 userinfo）、工具数量和最近更新时间。绝不返回 `auth`、`env`、
  `command`、`args`、`work_dir`。
- `list_connection_tools`（`kind`、`connection` 名称或 id、可选 `refresh`）：返回已发现的工具名称、描述和
  `input_schema`（超过 4 KiB 的 schema 会标记截断）；`refresh=true` 时先向远端重新发现工具列表。

两个工具属于普通内建分组 `connection-read`（`builtin:connection-read`）：任何智能体或技能都可以单独授予，只读，不受租户开关限制。

## 受控创建

`create_mcp_connection` 与 `create_rpc_connection` 属于仅超级智能体可用的分组 `connection-admin`
（`builtin:connection-admin`），参数如下： `name`（仅 ASCII 字母数字）、`display_name`、`description`、
`url`，以及可选的一组凭据 `token` + 可选 `header_name`。不传 `token` 表示无认证；传了 `token` 时，
`header_name` 留空/为 `Authorization` 会发送 `Authorization: Bearer <token>`，其他合法头名（如 `X-API-Key`）
则把 token 直接放进该请求头。约束：

- 租户开关 `agents_manage_connections`（设置 → 智能体权限，默认开启，读取失败按拒绝处理）；
- 只支持 streamable_http：拒绝 `command`、`args`、`env`、`work_dir`、`transport=stdio` 以及明文凭据；
- 仅允许公网 `http`/`https` URL：不允许 URL 内嵌凭据、不允许指向本租户自身 service 端点，且拒绝
  loopback / 私网 / link-local / CGNAT / metadata 地址（DNS 解析后由 `shared/netguard` 检查）；
- 凭据根据 `header_name` 存为 `{"type":"bearer","token":...}`（头为空或 `Authorization`）或
  `{"type":"api_key","headers":{<header_name>:<token>}}`；在运行 trace 与审计中会被脱敏，工具结果不回显明文。

创建时连接先以禁用状态落库，执行工具发现，只有发现成功才置为启用；发现失败返回警告并保持禁用
（`is_active=false`），管理员可在控制台修正。每次创建写入审计记录 `connection.create`，快照已脱敏。

## 相关文件

- 工具：`nexus/service/agent/tools/connection.go`
- 实现：`nexus/service/agent/connections.go`
- 校验：`nexus/shared/connections`（名称/自指）与 `nexus/shared/netguard`（出站 URL / SSRF）
- 权限：`nexus/shared/tenantpolicy`，列 `platform.tenant_settings.agents_manage_connections`
  （`nexus/platform/sql/001_platform.sql`）
