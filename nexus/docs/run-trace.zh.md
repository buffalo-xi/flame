# 运行 trace

中文 | [English](run-trace.md)

把一次运行里的工具调用、模型调用与流程节点合并为一条调用链。

## 存储与拼装

- 智能体运行的工具调用由 `service/agent/agent_impl.go` 在 `tools.ExecuteTool` 前后写入该租户的 `run_trace_spans` 表（`kind=tool`），
  输入输出预览经 `shared/redact` 脱敏并限制在 `runtrace.PreviewMax = 4096` 字节以内。
- 流程节点来自 `flow_node_records`（`kind=node`），智能体工具调用来自 `run_trace_spans`。
- 模型调用按 `schema_name` + `run_id` 从 `platform.llm_usage_records` 合并（`kind=llm`），包含模型、状态、错误码、耗时、token、
  用量来源与成本。
- 运行头信息来自 `agent_run_records` 或 `flow_run_records`（附带实体名称与流程版本）。

## 接口与界面

`GET /admin/running/trace?run_id=<uuid>`（租户鉴权，schema 取会话）返回
`{run:{...}, items:[{kind,name,call_id,status,started_at,ended_at,duration_ms,input,output,input_truncated,output_truncated,error_code,error_msg,meta}]}`，
按开始时间排序；未知 run_id 返回 `run.not_found`。

桌面端 `RunTrace.vue` 可从工作流/智能体历史详情面板、LLM 用量记录详情（「查看调用链」）以及「运行中」页签的 run_id 输入框打开。

## 租户 schema

`run_trace_spans` 属于租户模板（`provision/template/schema.sql`）；本大版本只支持从模板创建全新租户，不提供租户 schema 升级脚本。
