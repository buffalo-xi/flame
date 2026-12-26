-- ============================================================================
-- Platform seed data (idempotent)
--
-- Default LLM provider presets and the system rows (tenant_id = '') of the three
-- limit tables. Extracted from the former 034/900 seed scripts for the baseline
-- release; safe to re-run because every insert is guarded by NOT EXISTS / ON CONFLICT.
-- ============================================================================

-- ============================================================================
-- Default LLM provider presets (platform.llm_provider_presets)
--
-- Why seed at all: this table is the source of the provider list the console offers when someone adds an LLM provider.
-- An empty table is not an error - it renders as "no presets" - so the gap was invisible until looked for, but it leaves
-- a fresh deployment with nothing to pick. These six are the providers the product is verified against; the icons are
-- served by nexus from nexus/static/llm/ (see the /static route), not by the desktop bundle.
--
-- Idempotent: a row is inserted only when no preset with that name exists, so an operator's edits survive a restart
-- (same rule as deploy/poc/postgres/90-admin.sql). The trade-off is symmetric: deleting one of these rows from the
-- console brings it back on the next boot - rename it instead of deleting it if it must stay gone.
--
-- Ids are fixed rather than generated so that re-running against a database that already has the rows is a no-op and
-- two environments end up with the same ids.
-- ============================================================================
INSERT INTO platform.llm_provider_presets (id, name, icon, description, protocol, url, is_popular, sort_order)
SELECT 'ee802aa9-5a15-45cb-ab69-bc743d01ed30', 'openai_compatible', '/static/llm/compatible.png', NULL,
       'openai', 'http://host:port/v1', true, 50
 WHERE NOT EXISTS (SELECT 1 FROM platform.llm_provider_presets WHERE name = 'openai_compatible');

INSERT INTO platform.llm_provider_presets (id, name, icon, description, protocol, url, is_popular, sort_order)
SELECT 'bd5f463e-698e-493c-81d3-47cb5443e2fc', 'ollama', '/static/llm/ollama.jpg', NULL,
       'openai', 'http://localhost:11434/v1', false, 50
 WHERE NOT EXISTS (SELECT 1 FROM platform.llm_provider_presets WHERE name = 'ollama');

INSERT INTO platform.llm_provider_presets (id, name, icon, description, protocol, url, is_popular, sort_order)
SELECT 'c9967aaa-68c3-42ce-9dcb-00c84be2e493', 'vertexai', '/static/llm/vertexai.jpg', NULL,
       'vertexai', 'https://us-central1-aiplatform.googleapis.com/v1', false, 80
 WHERE NOT EXISTS (SELECT 1 FROM platform.llm_provider_presets WHERE name = 'vertexai');

INSERT INTO platform.llm_provider_presets (id, name, icon, description, protocol, url, is_popular, sort_order)
SELECT 'c6fb39a6-7d24-4edc-88ca-922f7ddde254', 'googleai', '/static/llm/googleai.png', NULL,
       'googleai', 'https://generativelanguage.googleapis.com/v1beta', false, 85
 WHERE NOT EXISTS (SELECT 1 FROM platform.llm_provider_presets WHERE name = 'googleai');

INSERT INTO platform.llm_provider_presets (id, name, icon, description, protocol, url, is_popular, sort_order)
SELECT 'fb24e4be-9490-404e-9049-5da63a953439', 'anthropic', '/static/llm/anthropic.png', NULL,
       'anthropic', 'https://api.anthropic.com/v1', false, 90
 WHERE NOT EXISTS (SELECT 1 FROM platform.llm_provider_presets WHERE name = 'anthropic');

INSERT INTO platform.llm_provider_presets (id, name, icon, description, protocol, url, is_popular, sort_order)
SELECT 'add648ca-42b3-4757-99bd-f737825be6ca', 'openai', '/static/llm/openai.png', NULL,
       'openai', 'https://api.openai.com/v1', false, 100
 WHERE NOT EXISTS (SELECT 1 FROM platform.llm_provider_presets WHERE name = 'openai');

-- ============================================================================
-- Default system rows for the three limit tables (tenant_id = '')
--
-- Why seed at all: the code fallback is a safety net, not a configuration. A fresh deployment with no system row runs
-- every tenant on the built-in numbers and has no ceiling to tighten against - "the platform administrator can cap a
-- tenant" is true only on paper until somebody types the row in by hand. Seeding the system row makes the ceiling real
-- from the first boot and leaves the code fallback where it belongs: the answer to "the table is missing".
--
-- The system row is the **hard ceiling**, not the value a tenant gets: at runtime min(tenant value, system value)
-- applies, and a tenant inherits the system value only when its own row is unset. These numbers are therefore
-- deliberately larger than the code fallbacks (see shared/flowconfig, shared/agentconfig, shared/quota) - they say "how
-- far a tenant may go", not "what a tenant gets".
--
-- Idempotent and non-destructive: ON CONFLICT DO NOTHING writes a row only when the system row is missing entirely, so
-- an operator's edits - including a partially filled row - always win, and re-running this on every boot (see
-- deploy/poc/entrypoint.sh) is a no-op. The trade-off is the same as 034_llm_presets_seed.sql: deleting the system row from
-- the console brings it back on the next boot; clear individual columns instead if a value must stay unset.
--
-- One hole that DO NOTHING leaves open: a row that already existed when a column was added keeps NULL in that column
-- forever, because the row is no longer "missing". max_concurrency hit exactly that (the ALTER in 030_flow_configs.sql adds it
-- to an existing store), so the ceiling silently dropped to the code fallback of 16 instead of the 32 below. The
-- column-level UPDATE after the flow INSERT fills only that unset cell of the system row: a value an operator typed is
-- never overwritten, and tenant rows stay NULL so they keep inheriting.
--
-- Execution order is declared in two places, not inferred: scripts/verify-sql.ps1 lists this file last, and
-- deploy/poc/Dockerfile copies it as 25-limit_defaults.sql (after the scripts that create the three tables). The zz_
-- prefix only keeps it at the bottom of the directory listing, so nobody mistakes a seed for a schema file.
-- ============================================================================

-- Flow run limits.
--   max_timeout         30 min: longer runs belong to an async entry point, not to a bigger timeout
--   max_recursion_depth 100: the depth a recursive function needs (tree / directory walking is routinely 30-50 levels),
--                       not just the nesting an orchestrating call chain uses. It is not the runaway brake: a runaway
--                       recursion is stopped by max_exec_count and max_timeout, which is why this one can stay loose.
--                       Raising the system row is also the only way to give one tenant more: a tenant value is clamped
--                       to min(tenant, system), so a tenant row alone can never exceed this number.
--   max_loop_times      pinned to max_exec_count: every loop iteration records a node execution, so a larger loop
--                       ceiling could never be reached and would only look generous
--   max_concurrency     32: concurrent members one scope may run at once. It is a ceiling on a queue, not a refusal:
--                       beyond it the members wait for a slot, so a bad diagram degrades into "slower" instead of into
--                       sandbox / provider rate-limit failures. The code fallback is 16, and a new flow segment in the
--                       editor defaults to 8, so normal use never reaches the ceiling.
--   max_run_records     / max_session_records: 10x / 4x the code fallback, so the ceiling is usable but still bounded
INSERT INTO platform.flow_configs
    (tenant_id, max_timeout, max_recursion_depth, max_node_count, max_exec_count, max_loop_times,
     max_run_records, max_session_records, max_concurrency)
VALUES
    ('', 1800, 100, 500, 3000, 3000, 1000, 200, 32)
ON CONFLICT (tenant_id) DO NOTHING;

-- Backfill the one column that can be NULL on an upgraded store: see the header note. Tenant rows are left alone - NULL
-- there means "inherit the system row", which is the documented behaviour.
UPDATE platform.flow_configs
   SET max_concurrency = 32
 WHERE tenant_id = ''
   AND max_concurrency IS NULL;

-- Agent run limits.
--   max_output_bytes    262144 (256 KiB) matches maxSessionHistoryBytes, so one truncated record cannot swallow the
--                       whole conversation budget
--   max_tools           200: 20 resident + 72 on-demand = 92 must fit in one run, so the ceiling keeps headroom for the
--                       next groups (a cap below 92 truncates the group a skill was activated for). A schema-heavy set is
--                       still an explicit choice, not what an unconfigured tenant gets.
INSERT INTO platform.agent_configs
    (tenant_id, max_iterations, max_call_depth, max_tools, max_output_bytes, max_run_records, max_session_records)
VALUES
    ('', 120, 5, 200, 262144, 1000, 200)
ON CONFLICT (tenant_id) DO NOTHING;

-- Resource quotas.
--   max_session_storage_bytes 10737418240 = 10 GiB per session workspace (the code fallback is 1 GiB)
--   max_user_sessions         1000 sessions per user, counted per owner type (agent / flow each get one bucket)
INSERT INTO platform.quota_configs
    (tenant_id, max_agents, max_skills, max_flows, max_session_storage_bytes, max_user_sessions)
VALUES
    ('', 500, 1000, 1000, 10737418240, 1000)
ON CONFLICT (tenant_id) DO NOTHING;
