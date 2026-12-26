# Run trace

[中文](run-trace.zh.md) | English

One call chain for a single run across tool calls, model calls and workflow nodes.

## Storage and assembly

- Tool calls of agent runs are persisted in each tenant's `run_trace_spans` table (`kind=tool`) around
  `tools.ExecuteTool` in `service/agent/agent_impl.go`, with bounded previews (`runtrace.PreviewMax = 4096` bytes)
  redacted through `shared/redact`.
- Flow node spans are read from `flow_node_records` (`kind=node`) and agent tool spans from `run_trace_spans`.
- LLM calls are merged from `platform.llm_usage_records` by `schema_name` + `run_id` (`kind=llm`), including model,
  status, error code, latency, tokens, usage source and cost.
- The run header comes from `agent_run_records` or `flow_run_records` (plus the entity name and flow version).

## API and UI

`GET /admin/running/trace?run_id=<uuid>` (tenant auth, schema from the session) returns
`{run:{kind,id,name,user_id,session_id,status,duration_ms,started_at,finished_at,total_tokens,prompt_tokens,completion_tokens,cost,...},
items:[{kind,name,call_id,status,started_at,ended_at,duration_ms,input,output,input_truncated,output_truncated,error_code,error_msg,meta}]}`
sorted by start time. An unknown run id returns `run.not_found`.

The desktop `RunTrace.vue` component is reachable from the flow/agent history detail panels, from an LLM usage
record detail ("View call chain") and from the run-id box on the Running tab.

## Tenant schema

`run_trace_spans` is part of the tenant template (`provision/template/schema.sql`); this major version creates
fresh tenants from the template and ships no tenant-schema upgrade script.
