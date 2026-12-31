-- ============================================================================
-- Backfill the connection-authoring built-in skill for existing tenants.
--
-- New tenants receive this skill, its tool dependency and main's binding from
-- platform/provision/template/seed.sql. Existing tenant schemas (including t0)
-- get the same rows from this idempotent script:
--   * skills row 'connection-authoring' (fixed UUID a0000000-...-000000000015)
--   * skill_tool_grants: builtin:connection-read + builtin:connection-admin (activated by use_skill)
--   * agent_skill_bindings: main -> connection-authoring
--   * agent_tool_grants: allow builtin:connection-read + builtin:connection-admin for every supervisor
--
-- Idempotent: safe to re-run; keyed by ON CONFLICT DO NOTHING and name lookup.
-- ============================================================================

DO $$
DECLARE s text;
BEGIN
    FOR s IN
        SELECT table_schema
          FROM information_schema.tables
         WHERE table_name = 'skills'
           AND table_schema NOT IN ('pg_catalog', 'information_schema', 'public', 'platform')
         ORDER BY table_schema
    LOOP
        EXECUTE format($f$
            INSERT INTO %I.skills
                (id, name, description, metadata, status, agent_id, restricted, user_invocable)
            VALUES
                ('a0000000-0000-4000-8000-000000000015', 'connection-authoring',
                 'Read before inspecting MCP / RPC connections or their tools, connecting the tenant to an external MCP / RPC server, or granting mcp:<connection> / rpc:<connection> tool refs: connection tool boundaries, the tenant switch, secret global variable credentials and discovery failure handling',
                 '{}'::jsonb, 1, NULL, true, false)
            ON CONFLICT DO NOTHING
        $f$, s);

        EXECUTE format($f$
            INSERT INTO %I.skill_tool_grants (skill_id, item_type, ref)
            SELECT id, 'group', u.ref
              FROM %I.skills
             CROSS JOIN unnest(ARRAY['builtin:connection-read', 'builtin:connection-admin']) AS u(ref)
             WHERE name = 'connection-authoring' AND agent_id IS NULL
            ON CONFLICT DO NOTHING
        $f$, s, s);

        EXECUTE format($f$
            INSERT INTO %I.agent_skill_bindings (agent_id, skill_id)
            SELECT a.id, sk.id
              FROM %I.agents a
             CROSS JOIN %I.skills sk
             WHERE a.name = 'main' AND sk.name = 'connection-authoring' AND sk.agent_id IS NULL
            ON CONFLICT DO NOTHING
        $f$, s, s, s);

        EXECUTE format($f$
            INSERT INTO %I.agent_tool_grants (agent_id, grant_kind, item_type, ref)
            SELECT a.id, 'allow', 'group', u.ref
              FROM %I.agents a
             CROSS JOIN unnest(ARRAY['builtin:connection-read', 'builtin:connection-admin']) AS u(ref)
             WHERE a.is_supervisor
            ON CONFLICT DO NOTHING
        $f$, s, s);
    END LOOP;
END $$;
