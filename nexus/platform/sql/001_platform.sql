-- ============================================================================
-- Platform schema baseline (fresh databases only)
--
-- This single script is the final platform schema: earlier incremental migrations
-- were folded into it for the major release. Databases created by previous
-- versions are not upgraded in place; recreate them from this baseline.
--
-- Applied in filename order by deploy/prod/scripts/migrate-apply.sh and
-- scripts/verify-sql.ps1; recorded in platform.schema_migrations with its sha256.
-- ============================================================================

--
-- PostgreSQL database dump
--


-- Dumped from database version 18.6
-- Dumped by pg_dump version 18.6

SET statement_timeout = 0;
SET lock_timeout = 0;
SET idle_in_transaction_session_timeout = 0;
SET transaction_timeout = 0;
SET client_encoding = 'UTF8';
SET standard_conforming_strings = on;
SELECT pg_catalog.set_config('search_path', '', false);
SET check_function_bodies = false;
SET xmloption = content;
SET client_min_messages = warning;
SET row_security = off;

--
-- Name: platform; Type: SCHEMA; Schema: -; Owner: -
--

CREATE SCHEMA IF NOT EXISTS platform;


SET default_tablespace = '';

SET default_table_access_method = heap;

--
-- Name: agent_configs; Type: TABLE; Schema: platform; Owner: -
--

CREATE TABLE platform.agent_configs (
    tenant_id character varying(32) NOT NULL,
    max_iterations integer,
    max_call_depth integer,
    max_tools integer,
    max_output_bytes integer,
    max_run_records integer,
    max_session_records integer,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT agent_configs_positive CHECK ((((max_iterations IS NULL) OR (max_iterations >= 1)) AND ((max_call_depth IS NULL) OR (max_call_depth >= 1)) AND ((max_tools IS NULL) OR (max_tools >= 1)) AND ((max_output_bytes IS NULL) OR (max_output_bytes >= 1)) AND ((max_run_records IS NULL) OR (max_run_records >= 1)) AND ((max_session_records IS NULL) OR (max_session_records >= 1))))
);


--
-- Name: TABLE agent_configs; Type: COMMENT; Schema: platform; Owner: -
--

COMMENT ON TABLE platform.agent_configs IS 'Agent run limits: tenant_id = '''' is the system row (also the hard ceiling), ''t0'' a tenant row; NULL = not set; -1 is rejected';


--
-- Name: COLUMN agent_configs.max_iterations; Type: COMMENT; Schema: platform; Owner: -
--

COMMENT ON COLUMN platform.agent_configs.max_iterations IS 'Rounds per run (loop guard, code fallback 40)';


--
-- Name: COLUMN agent_configs.max_call_depth; Type: COMMENT; Schema: platform; Owner: -
--

COMMENT ON COLUMN platform.agent_configs.max_call_depth IS 'Agent call depth (guards A -> B -> A recursion, code fallback 3)';


--
-- Name: COLUMN agent_configs.max_tools; Type: COMMENT; Schema: platform; Owner: -
--

COMMENT ON COLUMN platform.agent_configs.max_tools IS 'Bound tool cap (truncated with a warning past it, code fallback 200, the same as the seeded system row)';


--
-- Name: COLUMN agent_configs.max_output_bytes; Type: COMMENT; Schema: platform; Owner: -
--

COMMENT ON COLUMN platform.agent_configs.max_output_bytes IS 'Output byte cap for a single command (code fallback 65536)';


--
-- Name: COLUMN agent_configs.max_run_records; Type: COMMENT; Schema: platform; Owner: -
--

COMMENT ON COLUMN platform.agent_configs.max_run_records IS 'Agent run log rows kept per agent in agent_run_records (retention, code fallback 100); >= 1 only, no -1';


--
-- Name: COLUMN agent_configs.max_session_records; Type: COMMENT; Schema: platform; Owner: -
--

COMMENT ON COLUMN platform.agent_configs.max_session_records IS 'Session memory rows kept per session in session_records (retention, code fallback 50, the same shape as flow_configs.max_session_records); >= 1 only, no -1';


--
-- Name: audit_logs; Type: TABLE; Schema: platform; Owner: -
--

CREATE TABLE platform.audit_logs (
    id uuid NOT NULL,
    occurred_at timestamp with time zone DEFAULT now() NOT NULL,
    schema_name character varying(32) DEFAULT ''::character varying NOT NULL,
    actor_kind character varying(16) DEFAULT 'system'::character varying NOT NULL,
    actor_id uuid,
    actor_name character varying(64) DEFAULT ''::character varying NOT NULL,
    action character varying(96) NOT NULL,
    target_type character varying(32) DEFAULT ''::character varying NOT NULL,
    target_id character varying(128) DEFAULT ''::character varying NOT NULL,
    target_name character varying(128) DEFAULT ''::character varying NOT NULL,
    http_method character varying(8) DEFAULT ''::character varying NOT NULL,
    path character varying(255) DEFAULT ''::character varying NOT NULL,
    status character varying(16) DEFAULT 'ok'::character varying NOT NULL,
    error_code character varying(64) DEFAULT ''::character varying NOT NULL,
    before jsonb,
    after jsonb
);


--
-- Name: audit_purge_grants; Type: TABLE; Schema: platform; Owner: -
--

-- Per-tenant permission to purge its own audit rows. Default is DENY (no row = not allowed; only a platform admin can grant).
CREATE TABLE platform.audit_purge_grants (
    tenant_id character varying(32) NOT NULL,
    purge_allowed boolean DEFAULT false NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_by uuid
);


--
-- Name: audit_settings; Type: TABLE; Schema: platform; Owner: -
--

-- Single row id=1: retention_days = 0 means keep forever; a positive value lets the hourly worker delete entries older than it.
CREATE TABLE platform.audit_settings (
    id smallint DEFAULT 1 NOT NULL,
    retention_days integer DEFAULT 0 NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_by uuid,
    CONSTRAINT audit_settings_id_check CHECK ((id = 1)),
    CONSTRAINT audit_settings_retention_days_check CHECK ((retention_days >= 0))
);


--
-- Name: audit_tenant_settings; Type: TABLE; Schema: platform; Owner: -
--

-- Per-tenant audit retention override: NULL / no row = follow platform.audit_settings.retention_days (the default);
-- 0 = keep this tenant's audit rows forever; positive N = keep only N days for this tenant.
CREATE TABLE platform.audit_tenant_settings (
    tenant_id character varying(32) NOT NULL,
    retention_days integer,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_by uuid,
    CONSTRAINT audit_tenant_settings_retention_days_check CHECK (((retention_days IS NULL) OR (retention_days >= 0)))
);


--
-- Name: capability_gates; Type: TABLE; Schema: platform; Owner: -
--

CREATE TABLE platform.capability_gates (
    capability character varying(32) NOT NULL,
    blocked boolean DEFAULT false NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT capability_gates_key_check CHECK (((capability)::text = ANY ((ARRAY['sandbox.exec'::character varying, 'sandbox.shell'::character varying, 'sandbox.code'::character varying, 'sandbox.script'::character varying, 'sandbox.browser'::character varying, 'net.egress'::character varying])::text[])))
);


--
-- Name: flow_configs; Type: TABLE; Schema: platform; Owner: -
--

CREATE TABLE platform.flow_configs (
    tenant_id character varying(32) NOT NULL,
    max_timeout integer,
    max_recursion_depth integer,
    max_node_count integer,
    max_exec_count integer,
    max_loop_times integer,
    max_run_records integer,
    max_session_records integer,
    max_concurrency integer,
    updated_at timestamp with time zone DEFAULT now() NOT NULL
);


--
-- Name: listing_policies; Type: TABLE; Schema: platform; Owner: -
--

CREATE TABLE platform.listing_policies (
    schema_name character varying(32) NOT NULL,
    require_review boolean NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_by uuid
);


--
-- Name: listing_settings; Type: TABLE; Schema: platform; Owner: -
--

CREATE TABLE platform.listing_settings (
    id smallint DEFAULT 1 NOT NULL,
    require_review boolean DEFAULT false NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_by uuid,
    CONSTRAINT listing_settings_id_check CHECK ((id = 1))
);


--
-- Name: llm_provider_presets; Type: TABLE; Schema: platform; Owner: -
--

CREATE TABLE platform.llm_provider_presets (
    id uuid NOT NULL,
    name character varying(64) NOT NULL,
    icon text,
    description text,
    protocol character varying(32) NOT NULL,
    url text NOT NULL,
    is_popular boolean DEFAULT false NOT NULL,
    sort_order integer DEFAULT 0 NOT NULL,
    extra_params jsonb DEFAULT '{}'::jsonb NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL
);


--
-- Name: llm_usage_daily; Type: TABLE; Schema: platform; Owner: -
--

CREATE TABLE platform.llm_usage_daily (
    schema_name character varying(32) NOT NULL,
    day date NOT NULL,
    user_id uuid NOT NULL,
    agent_id uuid NOT NULL,
    flow_id uuid NOT NULL,
    model_id uuid NOT NULL,
    calls integer DEFAULT 0 NOT NULL,
    error_calls integer DEFAULT 0 NOT NULL,
    prompt_tokens bigint DEFAULT 0 NOT NULL,
    completion_tokens bigint DEFAULT 0 NOT NULL,
    total_tokens bigint DEFAULT 0 NOT NULL,
    cost numeric(18,6)
);


--
-- Name: llm_usage_records; Type: TABLE; Schema: platform; Owner: -
--

CREATE TABLE platform.llm_usage_records (
    id uuid NOT NULL,
    schema_name character varying(32) NOT NULL,
    user_id uuid,
    user_name character varying(64) DEFAULT ''::character varying NOT NULL,
    initiator_kind character varying(16) DEFAULT 'system'::character varying NOT NULL,
    source character varying(16) DEFAULT 'agent'::character varying NOT NULL,
    run_id character varying(64) DEFAULT ''::character varying NOT NULL,
    session_id character varying(64) DEFAULT ''::character varying NOT NULL,
    agent_id uuid,
    agent_name character varying(64) DEFAULT ''::character varying NOT NULL,
    flow_id uuid,
    flow_name character varying(64) DEFAULT ''::character varying NOT NULL,
    node_id character varying(64) DEFAULT ''::character varying NOT NULL,
    model_id uuid,
    model_name character varying(128) DEFAULT ''::character varying NOT NULL,
    provider_id uuid,
    status character varying(16) DEFAULT 'ok'::character varying NOT NULL,
    error_code character varying(64) DEFAULT ''::character varying NOT NULL,
    prompt_tokens integer DEFAULT 0 NOT NULL,
    completion_tokens integer DEFAULT 0 NOT NULL,
    total_tokens integer DEFAULT 0 NOT NULL,
    usage_source character varying(16) DEFAULT 'provider'::character varying NOT NULL,
    latency_ms integer DEFAULT 0 NOT NULL,
    cost numeric(18,6),
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT llm_usage_records_initiator_check CHECK (((initiator_kind)::text = ANY ((ARRAY['user'::character varying, 'service'::character varying, 'system'::character varying])::text[]))),
    CONSTRAINT llm_usage_records_source_check CHECK (((source)::text = ANY ((ARRAY['agent'::character varying, 'flow_llm'::character varying, 'flow_intent'::character varying, 'test'::character varying])::text[]))),
    CONSTRAINT llm_usage_records_status_check CHECK (((status)::text = ANY ((ARRAY['ok'::character varying, 'error'::character varying, 'cancelled'::character varying])::text[]))),
    CONSTRAINT llm_usage_records_usage_source_check CHECK (((usage_source)::text = ANY ((ARRAY['provider'::character varying, 'estimated'::character varying, 'missing'::character varying])::text[])))
);


--
-- Name: llm_usage_settings; Type: TABLE; Schema: platform; Owner: -
--

CREATE TABLE platform.llm_usage_settings (
    id smallint DEFAULT 1 NOT NULL,
    raw_retention_days integer DEFAULT 90 NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_by uuid,
    CONSTRAINT llm_usage_settings_id_check CHECK ((id = 1)),
    CONSTRAINT llm_usage_settings_raw_retention_days_check CHECK ((raw_retention_days >= 1))
);


--
-- Name: llm_usage_tenant_grants; Type: TABLE; Schema: platform; Owner: -
--

CREATE TABLE platform.llm_usage_tenant_grants (
    tenant_id character varying(32) NOT NULL,
    purge_allowed boolean DEFAULT true NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_by uuid
);


--
-- Name: market_settings; Type: TABLE; Schema: platform; Owner: -
--

CREATE TABLE platform.market_settings (
    id smallint DEFAULT 1 NOT NULL,
    open boolean DEFAULT false NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_by uuid,
    CONSTRAINT market_settings_id_check CHECK ((id = 1))
);


--
-- Name: market_tokens; Type: TABLE; Schema: platform; Owner: -
--

CREATE TABLE platform.market_tokens (
    id uuid NOT NULL,
    name character varying(64) NOT NULL,
    token_hash character varying(64) NOT NULL,
    enabled boolean DEFAULT true NOT NULL,
    created_by uuid,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    last_used_at timestamp with time zone
);


--
-- Name: peer_servers; Type: TABLE; Schema: platform; Owner: -
--

CREATE TABLE platform.peer_servers (
    id uuid NOT NULL,
    name character varying(64) NOT NULL,
    base_url character varying(255) NOT NULL,
    token text DEFAULT ''::text NOT NULL,
    auto_approve boolean DEFAULT false NOT NULL,
    enabled boolean DEFAULT true NOT NULL,
    last_sync_at timestamp with time zone,
    last_error text DEFAULT ''::text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    visible_to character varying(16) DEFAULT 'all'::character varying NOT NULL,
    tenant_schemas jsonb DEFAULT '[]'::jsonb NOT NULL,
    install_policy character varying(16) DEFAULT 'review'::character varying NOT NULL,
    CONSTRAINT peer_servers_name_check CHECK (((name)::text ~ '^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$'::text)),
    CONSTRAINT peer_servers_url_check CHECK (((base_url)::text ~ '^https?://'::text))
);


--
-- Name: plugin_gates; Type: TABLE; Schema: platform; Owner: -
--

CREATE TABLE platform.plugin_gates (
    kind character varying(16) DEFAULT 'tools'::character varying NOT NULL,
    plugin_name character varying(64) NOT NULL,
    blocked boolean DEFAULT false NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL
);


--
-- Name: quota_configs; Type: TABLE; Schema: platform; Owner: -
--

CREATE TABLE platform.quota_configs (
    tenant_id text NOT NULL,
    max_agents integer,
    max_skills integer,
    max_flows integer,
    max_session_storage_bytes bigint,
    max_user_sessions integer,
    max_llm_tokens_daily bigint,
    max_llm_tokens_monthly bigint,
    max_llm_rpm integer
);


--
-- Name: shared_asset_installs; Type: TABLE; Schema: platform; Owner: -
--

CREATE TABLE platform.shared_asset_installs (
    asset_id uuid NOT NULL,
    schema_name character varying(32) NOT NULL,
    build integer NOT NULL,
    installed_name character varying(128) NOT NULL,
    installed_id uuid NOT NULL,
    installed_by uuid,
    installed_by_name character varying(64) DEFAULT ''::character varying NOT NULL,
    installed_at timestamp with time zone DEFAULT now() NOT NULL,
    digest character varying(64) DEFAULT ''::character varying NOT NULL
);


--
-- Name: COLUMN shared_asset_installs.build; Type: COMMENT; Schema: platform; Owner: -
--

COMMENT ON COLUMN platform.shared_asset_installs.build IS '安装时的那份快照序号';


--
-- Name: COLUMN shared_asset_installs.digest; Type: COMMENT; Schema: platform; Owner: -
--

COMMENT ON COLUMN platform.shared_asset_installs.digest IS '安装时那份资产包的内容指纹（见 assetpack.StampManifest）；老记录为空串';


--
-- Name: shared_asset_offers; Type: TABLE; Schema: platform; Owner: -
--

CREATE TABLE platform.shared_asset_offers (
    id uuid NOT NULL,
    asset_id uuid NOT NULL,
    build integer NOT NULL,
    source_schema character varying(32) NOT NULL,
    target_schema character varying(32) NOT NULL,
    note text DEFAULT ''::text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    read_at timestamp with time zone,
    claimed_at timestamp with time zone,
    claimed_by uuid,
    claimed_by_name character varying(64) DEFAULT ''::character varying NOT NULL,
    dismissed_at timestamp with time zone,
    dismissed_by uuid,
    dismissed_by_name character varying(64) DEFAULT ''::character varying NOT NULL,
    hidden_at timestamp with time zone,
    target_users jsonb DEFAULT '[]'::jsonb NOT NULL,
    CONSTRAINT shared_asset_offers_target_check CHECK (((target_schema)::text ~ '^[a-z][a-z0-9_]{1,31}$'::text))
);


--
-- Name: shared_asset_tenants; Type: TABLE; Schema: platform; Owner: -
--

CREATE TABLE platform.shared_asset_tenants (
    asset_id uuid NOT NULL,
    schema_name character varying(32) NOT NULL
);


--
-- Name: shared_assets; Type: TABLE; Schema: platform; Owner: -
--

CREATE TABLE platform.shared_assets (
    id uuid NOT NULL,
    kind character varying(16) NOT NULL,
    name character varying(128) NOT NULL,
    display_name character varying(128) DEFAULT ''::character varying NOT NULL,
    description text DEFAULT ''::text NOT NULL,
    source_schema character varying(32) NOT NULL,
    source_id uuid NOT NULL,
    build integer DEFAULT 1 NOT NULL,
    status character varying(16) DEFAULT 'draft'::character varying NOT NULL,
    visibility character varying(16) DEFAULT 'all'::character varying NOT NULL,
    manifest jsonb DEFAULT '{}'::jsonb NOT NULL,
    payload jsonb DEFAULT '{}'::jsonb NOT NULL,
    listed_by uuid,
    listed_by_name character varying(64) DEFAULT ''::character varying NOT NULL,
    reviewed_by uuid,
    reviewed_at timestamp with time zone,
    review_note text DEFAULT ''::text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    origin_server character varying(64) DEFAULT ''::character varying NOT NULL,
    origin_asset_id uuid,
    imported_at timestamp with time zone,
    imported_by uuid,
    CONSTRAINT shared_assets_kind_check CHECK (((kind)::text = ANY ((ARRAY['skill'::character varying, 'custom_tool'::character varying, 'agent'::character varying, 'workflow'::character varying])::text[]))),
    CONSTRAINT shared_assets_source_check CHECK (((source_schema)::text ~ '^[a-z][a-z0-9_]{1,31}$'::text)),
    CONSTRAINT shared_assets_status_check CHECK (((status)::text = ANY ((ARRAY['draft'::character varying, 'pending'::character varying, 'listed'::character varying, 'rejected'::character varying, 'delisted'::character varying])::text[]))),
    CONSTRAINT shared_assets_visibility_check CHECK (((visibility)::text = ANY ((ARRAY['all'::character varying, 'allowlist'::character varying])::text[])))
);


--
-- Name: TABLE shared_assets; Type: COMMENT; Schema: platform; Owner: -
--

COMMENT ON TABLE platform.shared_assets IS '跨租户分发的资产快照（一行 = 一个版本）';


--
-- Name: COLUMN shared_assets.build; Type: COMMENT; Schema: platform; Owner: -
--

COMMENT ON COLUMN platform.shared_assets.build IS '打包快照序号：每次上架 +1，对应 platform-assets/<id>/<build>/ 一份快照';


--
-- Name: COLUMN shared_assets.status; Type: COMMENT; Schema: platform; Owner: -
--

COMMENT ON COLUMN platform.shared_assets.status IS 'draft|pending|listed|rejected|delisted（草稿|待审核|已上架|已驳回|已下架）';


--
-- Name: COLUMN shared_assets.listed_by; Type: COMMENT; Schema: platform; Owner: -
--

COMMENT ON COLUMN platform.shared_assets.listed_by IS '上架人（{schema}.users.id，仅审计）';


--
-- Name: COLUMN shared_assets.listed_by_name; Type: COMMENT; Schema: platform; Owner: -
--

COMMENT ON COLUMN platform.shared_assets.listed_by_name IS '上架人展示名快照';


--
-- Name: tenant_capabilities; Type: TABLE; Schema: platform; Owner: -
--

CREATE TABLE platform.tenant_capabilities (
    tenant_id character varying(32) DEFAULT ''::character varying NOT NULL,
    capability character varying(32) NOT NULL,
    is_allowed boolean DEFAULT false NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT tenant_capabilities_key_check CHECK (((capability)::text = ANY ((ARRAY['sandbox.exec'::character varying, 'sandbox.shell'::character varying, 'sandbox.code'::character varying, 'sandbox.script'::character varying, 'sandbox.browser'::character varying, 'net.egress'::character varying])::text[]))),
    CONSTRAINT tenant_capabilities_tenant_not_empty CHECK (((tenant_id)::text <> ''::text))
);


--
-- Name: tenant_plugins; Type: TABLE; Schema: platform; Owner: -
--

CREATE TABLE platform.tenant_plugins (
    tenant_id character varying(32) NOT NULL,
    kind character varying(16) DEFAULT 'tools'::character varying NOT NULL,
    plugin_name character varying(64) NOT NULL,
    is_allowed boolean DEFAULT false NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT tenant_plugins_tenant_not_empty CHECK (((tenant_id)::text <> ''::text))
);


--
-- Name: tenant_settings; Type: TABLE; Schema: platform; Owner: -
--

CREATE TABLE platform.tenant_settings (
    tenant_id character varying(32) NOT NULL,
    agents_write_global_vars boolean DEFAULT true NOT NULL,
    agents_write_versions boolean DEFAULT true NOT NULL,
    agents_publish_versions boolean DEFAULT true NOT NULL,
    agents_write_endpoints boolean DEFAULT true NOT NULL,
    agents_expose_endpoints boolean DEFAULT true NOT NULL,
    agents_manage_connections boolean DEFAULT true NOT NULL,
    updated_by uuid,
    updated_at timestamp with time zone DEFAULT now() NOT NULL
);


--
-- Name: TABLE tenant_settings; Type: COMMENT; Schema: platform; Owner: -
--

COMMENT ON TABLE platform.tenant_settings IS 'Per-tenant policy switches (one boolean column per switch): missing row = the code default; see shared/tenantpolicy';


--
-- Name: COLUMN tenant_settings.agents_write_global_vars; Type: COMMENT; Schema: platform; Owner: -
--

COMMENT ON COLUMN platform.tenant_settings.agents_write_global_vars IS 'Agents may write global variables (update_global_var); a write is tenant-wide and immediate';


--
-- Name: COLUMN tenant_settings.agents_write_versions; Type: COMMENT; Schema: platform; Owner: -
--

COMMENT ON COLUMN platform.tenant_settings.agents_write_versions IS 'Agents may edit the draft side of versioning (apply into the draft, delete a historical version)';


--
-- Name: COLUMN tenant_settings.agents_publish_versions; Type: COMMENT; Schema: platform; Owner: -
--

COMMENT ON COLUMN platform.tenant_settings.agents_publish_versions IS 'Agents may move the production pointer (release / rollback / unrelease)';


--
-- Name: COLUMN tenant_settings.agents_write_endpoints; Type: COMMENT; Schema: platform; Owner: -
--

COMMENT ON COLUMN platform.tenant_settings.agents_write_endpoints IS 'Agents may create / delete an endpoint slot on an agent or a flow (a slot is unexposed until expose is used)';


--
-- Name: COLUMN tenant_settings.agents_expose_endpoints; Type: COMMENT; Schema: platform; Owner: -
--

COMMENT ON COLUMN platform.tenant_settings.agents_expose_endpoints IS 'Agents may expose / retract endpoints to callers outside the tenant';


--
-- Name: COLUMN tenant_settings.agents_manage_connections; Type: COMMENT; Schema: platform; Owner: -
--

COMMENT ON COLUMN platform.tenant_settings.agents_manage_connections IS 'Whether agents may create MCP/RPC connections (supervisor tools only, default on)';


--
-- Name: tenants; Type: TABLE; Schema: platform; Owner: -
--

CREATE TABLE platform.tenants (
    schema_name character varying(32) NOT NULL,
    display_name character varying(64) DEFAULT ''::character varying NOT NULL,
    status character varying(16) DEFAULT 'active'::character varying NOT NULL,
    plan character varying(32) DEFAULT ''::character varying NOT NULL,
    owner_user_id uuid,
    remark text,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    created_by uuid,
    CONSTRAINT tenants_schema_check CHECK (((schema_name)::text ~ '^[a-z][a-z0-9_]{1,31}$'::text)),
    CONSTRAINT tenants_status_check CHECK (((status)::text = ANY ((ARRAY['active'::character varying, 'suspended'::character varying, 'deleted'::character varying, 'pending'::character varying])::text[])))
);


--
-- Name: users; Type: TABLE; Schema: platform; Owner: -
--

CREATE TABLE platform.users (
    id uuid NOT NULL,
    name character varying(64) NOT NULL,
    display_name character varying(64) DEFAULT ''::character varying NOT NULL,
    password character varying(100) NOT NULL,
    role character varying(16) NOT NULL,
    status character varying(16) DEFAULT 'active'::character varying NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT users_role_check CHECK (((role)::text = ANY ((ARRAY['admin'::character varying, 'user'::character varying])::text[]))),
    CONSTRAINT users_status_check CHECK (((status)::text = ANY ((ARRAY['active'::character varying, 'disabled'::character varying, 'locked'::character varying])::text[])))
);


--
-- Name: agent_configs agent_configs_pkey; Type: CONSTRAINT; Schema: platform; Owner: -
--

ALTER TABLE ONLY platform.agent_configs
    ADD CONSTRAINT agent_configs_pkey PRIMARY KEY (tenant_id);


--
-- Name: audit_logs audit_logs_pkey; Type: CONSTRAINT; Schema: platform; Owner: -
--

ALTER TABLE ONLY platform.audit_logs
    ADD CONSTRAINT audit_logs_pkey PRIMARY KEY (id);


--
-- Name: audit_purge_grants audit_purge_grants_pkey; Type: CONSTRAINT; Schema: platform; Owner: -
--

ALTER TABLE ONLY platform.audit_purge_grants
    ADD CONSTRAINT audit_purge_grants_pkey PRIMARY KEY (tenant_id);


--
-- Name: audit_settings audit_settings_pkey; Type: CONSTRAINT; Schema: platform; Owner: -
--

ALTER TABLE ONLY platform.audit_settings
    ADD CONSTRAINT audit_settings_pkey PRIMARY KEY (id);


--
-- Name: audit_tenant_settings audit_tenant_settings_pkey; Type: CONSTRAINT; Schema: platform; Owner: -
--

ALTER TABLE ONLY platform.audit_tenant_settings
    ADD CONSTRAINT audit_tenant_settings_pkey PRIMARY KEY (tenant_id);


--
-- Name: capability_gates capability_gates_pkey; Type: CONSTRAINT; Schema: platform; Owner: -
--

ALTER TABLE ONLY platform.capability_gates
    ADD CONSTRAINT capability_gates_pkey PRIMARY KEY (capability);


--
-- Name: flow_configs flow_configs_pkey; Type: CONSTRAINT; Schema: platform; Owner: -
--

ALTER TABLE ONLY platform.flow_configs
    ADD CONSTRAINT flow_configs_pkey PRIMARY KEY (tenant_id);


--
-- Name: listing_policies listing_policies_pkey; Type: CONSTRAINT; Schema: platform; Owner: -
--

ALTER TABLE ONLY platform.listing_policies
    ADD CONSTRAINT listing_policies_pkey PRIMARY KEY (schema_name);


--
-- Name: listing_settings listing_settings_pkey; Type: CONSTRAINT; Schema: platform; Owner: -
--

ALTER TABLE ONLY platform.listing_settings
    ADD CONSTRAINT listing_settings_pkey PRIMARY KEY (id);


--
-- Name: llm_provider_presets llm_provider_presets_pkey; Type: CONSTRAINT; Schema: platform; Owner: -
--

ALTER TABLE ONLY platform.llm_provider_presets
    ADD CONSTRAINT llm_provider_presets_pkey PRIMARY KEY (id);


--
-- Name: llm_usage_daily llm_usage_daily_pkey; Type: CONSTRAINT; Schema: platform; Owner: -
--

ALTER TABLE ONLY platform.llm_usage_daily
    ADD CONSTRAINT llm_usage_daily_pkey PRIMARY KEY (schema_name, day, user_id, agent_id, flow_id, model_id);


--
-- Name: llm_usage_records llm_usage_records_pkey; Type: CONSTRAINT; Schema: platform; Owner: -
--

ALTER TABLE ONLY platform.llm_usage_records
    ADD CONSTRAINT llm_usage_records_pkey PRIMARY KEY (id);


--
-- Name: llm_usage_settings llm_usage_settings_pkey; Type: CONSTRAINT; Schema: platform; Owner: -
--

ALTER TABLE ONLY platform.llm_usage_settings
    ADD CONSTRAINT llm_usage_settings_pkey PRIMARY KEY (id);


--
-- Name: llm_usage_tenant_grants llm_usage_tenant_grants_pkey; Type: CONSTRAINT; Schema: platform; Owner: -
--

ALTER TABLE ONLY platform.llm_usage_tenant_grants
    ADD CONSTRAINT llm_usage_tenant_grants_pkey PRIMARY KEY (tenant_id);


--
-- Name: market_settings market_settings_pkey; Type: CONSTRAINT; Schema: platform; Owner: -
--

ALTER TABLE ONLY platform.market_settings
    ADD CONSTRAINT market_settings_pkey PRIMARY KEY (id);


--
-- Name: market_tokens market_tokens_name_key; Type: CONSTRAINT; Schema: platform; Owner: -
--

ALTER TABLE ONLY platform.market_tokens
    ADD CONSTRAINT market_tokens_name_key UNIQUE (name);


--
-- Name: market_tokens market_tokens_pkey; Type: CONSTRAINT; Schema: platform; Owner: -
--

ALTER TABLE ONLY platform.market_tokens
    ADD CONSTRAINT market_tokens_pkey PRIMARY KEY (id);


--
-- Name: market_tokens market_tokens_token_hash_key; Type: CONSTRAINT; Schema: platform; Owner: -
--

ALTER TABLE ONLY platform.market_tokens
    ADD CONSTRAINT market_tokens_token_hash_key UNIQUE (token_hash);


--
-- Name: peer_servers peer_servers_name_key; Type: CONSTRAINT; Schema: platform; Owner: -
--

ALTER TABLE ONLY platform.peer_servers
    ADD CONSTRAINT peer_servers_name_key UNIQUE (name);


--
-- Name: peer_servers peer_servers_pkey; Type: CONSTRAINT; Schema: platform; Owner: -
--

ALTER TABLE ONLY platform.peer_servers
    ADD CONSTRAINT peer_servers_pkey PRIMARY KEY (id);


--
-- Name: plugin_gates plugin_gates_pkey; Type: CONSTRAINT; Schema: platform; Owner: -
--

ALTER TABLE ONLY platform.plugin_gates
    ADD CONSTRAINT plugin_gates_pkey PRIMARY KEY (kind, plugin_name);


--
-- Name: quota_configs quota_configs_pkey; Type: CONSTRAINT; Schema: platform; Owner: -
--

ALTER TABLE ONLY platform.quota_configs
    ADD CONSTRAINT quota_configs_pkey PRIMARY KEY (tenant_id);


--
-- Name: shared_asset_installs shared_asset_installs_pkey; Type: CONSTRAINT; Schema: platform; Owner: -
--

ALTER TABLE ONLY platform.shared_asset_installs
    ADD CONSTRAINT shared_asset_installs_pkey PRIMARY KEY (asset_id, schema_name, installed_id);


--
-- Name: shared_asset_offers shared_asset_offers_pkey; Type: CONSTRAINT; Schema: platform; Owner: -
--

ALTER TABLE ONLY platform.shared_asset_offers
    ADD CONSTRAINT shared_asset_offers_pkey PRIMARY KEY (id);


--
-- Name: shared_asset_tenants shared_asset_tenants_pkey; Type: CONSTRAINT; Schema: platform; Owner: -
--

ALTER TABLE ONLY platform.shared_asset_tenants
    ADD CONSTRAINT shared_asset_tenants_pkey PRIMARY KEY (asset_id, schema_name);


--
-- Name: shared_assets shared_assets_pkey; Type: CONSTRAINT; Schema: platform; Owner: -
--

ALTER TABLE ONLY platform.shared_assets
    ADD CONSTRAINT shared_assets_pkey PRIMARY KEY (id);


--
-- Name: tenant_capabilities tenant_capabilities_pkey; Type: CONSTRAINT; Schema: platform; Owner: -
--

ALTER TABLE ONLY platform.tenant_capabilities
    ADD CONSTRAINT tenant_capabilities_pkey PRIMARY KEY (tenant_id, capability);


--
-- Name: tenant_plugins tenant_plugins_pkey; Type: CONSTRAINT; Schema: platform; Owner: -
--

ALTER TABLE ONLY platform.tenant_plugins
    ADD CONSTRAINT tenant_plugins_pkey PRIMARY KEY (tenant_id, kind, plugin_name);


--
-- Name: tenant_settings tenant_settings_pkey; Type: CONSTRAINT; Schema: platform; Owner: -
--

ALTER TABLE ONLY platform.tenant_settings
    ADD CONSTRAINT tenant_settings_pkey PRIMARY KEY (tenant_id);


--
-- Name: tenants tenants_pkey; Type: CONSTRAINT; Schema: platform; Owner: -
--

ALTER TABLE ONLY platform.tenants
    ADD CONSTRAINT tenants_pkey PRIMARY KEY (schema_name);


--
-- Name: users users_name_key; Type: CONSTRAINT; Schema: platform; Owner: -
--

ALTER TABLE ONLY platform.users
    ADD CONSTRAINT users_name_key UNIQUE (name);


--
-- Name: users users_pkey; Type: CONSTRAINT; Schema: platform; Owner: -
--

ALTER TABLE ONLY platform.users
    ADD CONSTRAINT users_pkey PRIMARY KEY (id);


--
-- Name: audit_logs_action_time_idx; Type: INDEX; Schema: platform; Owner: -
--

CREATE INDEX audit_logs_action_time_idx ON platform.audit_logs USING btree (action, occurred_at DESC);


--
-- Name: audit_logs_actor_time_idx; Type: INDEX; Schema: platform; Owner: -
--

CREATE INDEX audit_logs_actor_time_idx ON platform.audit_logs USING btree (actor_id, occurred_at DESC);


--
-- Name: audit_logs_occurred_idx; Type: INDEX; Schema: platform; Owner: -
--

CREATE INDEX audit_logs_occurred_idx ON platform.audit_logs USING btree (occurred_at);


--
-- Name: audit_logs_schema_time_idx; Type: INDEX; Schema: platform; Owner: -
--

CREATE INDEX audit_logs_schema_time_idx ON platform.audit_logs USING btree (schema_name, occurred_at DESC);


--
-- Name: listing_policies_review_idx; Type: INDEX; Schema: platform; Owner: -
--

CREATE INDEX listing_policies_review_idx ON platform.listing_policies USING btree (require_review);


--
-- Name: llm_provider_presets_order_idx; Type: INDEX; Schema: platform; Owner: -
--

CREATE INDEX llm_provider_presets_order_idx ON platform.llm_provider_presets USING btree (is_popular DESC, sort_order);


--
-- Name: llm_usage_daily_schema_day_idx; Type: INDEX; Schema: platform; Owner: -
--

CREATE INDEX llm_usage_daily_schema_day_idx ON platform.llm_usage_daily USING btree (schema_name, day DESC);


--
-- Name: llm_usage_records_run_idx; Type: INDEX; Schema: platform; Owner: -
--

CREATE INDEX llm_usage_records_run_idx ON platform.llm_usage_records USING btree (run_id);


--
-- Name: llm_usage_records_schema_agent_time_idx; Type: INDEX; Schema: platform; Owner: -
--

CREATE INDEX llm_usage_records_schema_agent_time_idx ON platform.llm_usage_records USING btree (schema_name, agent_id, created_at DESC);


--
-- Name: llm_usage_records_schema_flow_time_idx; Type: INDEX; Schema: platform; Owner: -
--

CREATE INDEX llm_usage_records_schema_flow_time_idx ON platform.llm_usage_records USING btree (schema_name, flow_id, created_at DESC);


--
-- Name: llm_usage_records_schema_time_idx; Type: INDEX; Schema: platform; Owner: -
--

CREATE INDEX llm_usage_records_schema_time_idx ON platform.llm_usage_records USING btree (schema_name, created_at DESC);


--
-- Name: llm_usage_records_schema_user_time_idx; Type: INDEX; Schema: platform; Owner: -
--

CREATE INDEX llm_usage_records_schema_user_time_idx ON platform.llm_usage_records USING btree (schema_name, user_id, created_at DESC);


--
-- Name: shared_asset_installs_tenant_idx; Type: INDEX; Schema: platform; Owner: -
--

CREATE INDEX shared_asset_installs_tenant_idx ON platform.shared_asset_installs USING btree (schema_name, installed_at DESC);


--
-- Name: shared_asset_offers_asset_idx; Type: INDEX; Schema: platform; Owner: -
--

CREATE INDEX shared_asset_offers_asset_idx ON platform.shared_asset_offers USING btree (asset_id, build);


--
-- Name: shared_asset_offers_target_idx; Type: INDEX; Schema: platform; Owner: -
--

CREATE INDEX shared_asset_offers_target_idx ON platform.shared_asset_offers USING btree (target_schema, created_at DESC);


--
-- Name: shared_assets_line_idx; Type: INDEX; Schema: platform; Owner: -
--

CREATE UNIQUE INDEX shared_assets_line_idx ON platform.shared_assets USING btree (origin_server, kind, source_schema, lower((name)::text));


--
-- Name: shared_assets_status_idx; Type: INDEX; Schema: platform; Owner: -
--

CREATE INDEX shared_assets_status_idx ON platform.shared_assets USING btree (status, kind);


--
-- Name: tenant_plugins_name_idx; Type: INDEX; Schema: platform; Owner: -
--

CREATE INDEX tenant_plugins_name_idx ON platform.tenant_plugins USING btree (plugin_name);


--
-- Name: tenants_owner_idx; Type: INDEX; Schema: platform; Owner: -
--

CREATE INDEX tenants_owner_idx ON platform.tenants USING btree (owner_user_id);


--
-- Name: tenants_status_idx; Type: INDEX; Schema: platform; Owner: -
--

CREATE INDEX tenants_status_idx ON platform.tenants USING btree (status);


--
-- Name: listing_policies listing_policies_schema_name_fkey; Type: FK CONSTRAINT; Schema: platform; Owner: -
--

ALTER TABLE ONLY platform.listing_policies
    ADD CONSTRAINT listing_policies_schema_name_fkey FOREIGN KEY (schema_name) REFERENCES platform.tenants(schema_name) ON DELETE CASCADE;


--
-- Name: listing_policies listing_policies_updated_by_fkey; Type: FK CONSTRAINT; Schema: platform; Owner: -
--

ALTER TABLE ONLY platform.listing_policies
    ADD CONSTRAINT listing_policies_updated_by_fkey FOREIGN KEY (updated_by) REFERENCES platform.users(id);


--
-- Name: listing_settings listing_settings_updated_by_fkey; Type: FK CONSTRAINT; Schema: platform; Owner: -
--

ALTER TABLE ONLY platform.listing_settings
    ADD CONSTRAINT listing_settings_updated_by_fkey FOREIGN KEY (updated_by) REFERENCES platform.users(id);


--
-- Name: market_settings market_settings_updated_by_fkey; Type: FK CONSTRAINT; Schema: platform; Owner: -
--

ALTER TABLE ONLY platform.market_settings
    ADD CONSTRAINT market_settings_updated_by_fkey FOREIGN KEY (updated_by) REFERENCES platform.users(id);


--
-- Name: market_tokens market_tokens_created_by_fkey; Type: FK CONSTRAINT; Schema: platform; Owner: -
--

ALTER TABLE ONLY platform.market_tokens
    ADD CONSTRAINT market_tokens_created_by_fkey FOREIGN KEY (created_by) REFERENCES platform.users(id);


--
-- Name: shared_asset_installs shared_asset_installs_asset_id_fkey; Type: FK CONSTRAINT; Schema: platform; Owner: -
--

ALTER TABLE ONLY platform.shared_asset_installs
    ADD CONSTRAINT shared_asset_installs_asset_id_fkey FOREIGN KEY (asset_id) REFERENCES platform.shared_assets(id) ON DELETE CASCADE;


--
-- Name: shared_asset_installs shared_asset_installs_schema_name_fkey; Type: FK CONSTRAINT; Schema: platform; Owner: -
--

ALTER TABLE ONLY platform.shared_asset_installs
    ADD CONSTRAINT shared_asset_installs_schema_name_fkey FOREIGN KEY (schema_name) REFERENCES platform.tenants(schema_name);


--
-- Name: shared_asset_offers shared_asset_offers_asset_id_fkey; Type: FK CONSTRAINT; Schema: platform; Owner: -
--

ALTER TABLE ONLY platform.shared_asset_offers
    ADD CONSTRAINT shared_asset_offers_asset_id_fkey FOREIGN KEY (asset_id) REFERENCES platform.shared_assets(id) ON DELETE CASCADE;


--
-- Name: shared_asset_tenants shared_asset_tenants_asset_id_fkey; Type: FK CONSTRAINT; Schema: platform; Owner: -
--

ALTER TABLE ONLY platform.shared_asset_tenants
    ADD CONSTRAINT shared_asset_tenants_asset_id_fkey FOREIGN KEY (asset_id) REFERENCES platform.shared_assets(id) ON DELETE CASCADE;


--
-- Name: shared_assets shared_assets_reviewed_by_fkey; Type: FK CONSTRAINT; Schema: platform; Owner: -
--

ALTER TABLE ONLY platform.shared_assets
    ADD CONSTRAINT shared_assets_reviewed_by_fkey FOREIGN KEY (reviewed_by) REFERENCES platform.users(id);


--
-- Name: tenants tenants_owner_user_id_fkey; Type: FK CONSTRAINT; Schema: platform; Owner: -
--

ALTER TABLE ONLY platform.tenants
    ADD CONSTRAINT tenants_owner_user_id_fkey FOREIGN KEY (owner_user_id) REFERENCES platform.users(id);


--
-- PostgreSQL database dump complete
--
