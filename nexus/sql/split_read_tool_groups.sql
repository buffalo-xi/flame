-- ============================================================================
-- Split read-only tools out of mixed supervisor-only management groups.
--
-- The built-in groups now separate inspection from writing:
--   *-read groups are ordinary, grantable to any agent or skill; the old
--   management refs keep only their write tools and stay supervisor-only.
--
-- Existing grants and skill dependencies on an old mixed group keep their read
-- access by getting a sibling row for the matching *-read ref (the original row
-- stays, so the write side is unchanged). Applies to agent_tool_grants (all
-- grant kinds), skill_tool_grants and tool_group_items.
--
-- builtin:connection was the earlier uncommitted name of the read-only group;
-- its rows are moved to builtin:connection-read and the old ref is removed.
--
-- Idempotent: safe to run repeatedly; ON CONFLICT DO NOTHING and DELETE of the
-- removed legacy ref.
-- ============================================================================

DO $$
DECLARE
    s text;
    m record;
BEGIN
    FOR s IN
        SELECT table_schema
          FROM information_schema.tables
         WHERE table_name = 'agent_tool_grants'
           AND table_schema NOT IN ('pg_catalog', 'information_schema', 'public', 'platform')
         ORDER BY table_schema
    LOOP
        FOR m IN SELECT * FROM (VALUES
            ('builtin:flow-admin',          'builtin:flow-read'),
            ('builtin:custom-tool',         'builtin:custom-tool-read'),
            ('builtin:tool-grant',          'builtin:tool-grant-read'),
            ('builtin:agent-endpoint',      'builtin:agent-endpoint-read'),
            ('builtin:flow-endpoint',       'builtin:flow-endpoint-read'),
            ('builtin:agent-version',       'builtin:agent-version-read'),
            ('builtin:skill-version',       'builtin:skill-version-read'),
            ('builtin:custom-tool-version', 'builtin:custom-tool-version-read'),
            ('builtin:flow-version',        'builtin:flow-version-read'),
            ('builtin:connection',          'builtin:connection-read')
        ) AS x(old_ref, read_ref)
        LOOP
            EXECUTE format($f$
                INSERT INTO %I.agent_tool_grants (agent_id, grant_kind, item_type, ref, updated_at)
                SELECT agent_id, grant_kind, item_type, $1, updated_at
                  FROM %I.agent_tool_grants
                 WHERE ref = $2
                ON CONFLICT DO NOTHING
            $f$, s, s) USING m.read_ref, m.old_ref;

            IF to_regclass(format('%I.skill_tool_grants', s)) IS NOT NULL THEN
                EXECUTE format($f$
                    INSERT INTO %I.skill_tool_grants (skill_id, item_type, ref)
                    SELECT skill_id, item_type, $1
                      FROM %I.skill_tool_grants
                     WHERE ref = $2
                    ON CONFLICT DO NOTHING
                $f$, s, s) USING m.read_ref, m.old_ref;
            END IF;

            IF to_regclass(format('%I.tool_group_items', s)) IS NOT NULL THEN
                EXECUTE format($f$
                    INSERT INTO %I.tool_group_items (group_id, item_type, ref)
                    SELECT group_id, item_type, $1
                      FROM %I.tool_group_items
                     WHERE ref = $2
                    ON CONFLICT DO NOTHING
                $f$, s, s) USING m.read_ref, m.old_ref;
            END IF;
        END LOOP;

        -- The old uncommitted read-group name no longer exists in the catalog.
        EXECUTE format('DELETE FROM %I.agent_tool_grants WHERE ref = $1', s) USING 'builtin:connection';
        IF to_regclass(format('%I.skill_tool_grants', s)) IS NOT NULL THEN
            EXECUTE format('DELETE FROM %I.skill_tool_grants WHERE ref = $1', s) USING 'builtin:connection';
        END IF;
        IF to_regclass(format('%I.tool_group_items', s)) IS NOT NULL THEN
            EXECUTE format('DELETE FROM %I.tool_group_items WHERE ref = $1', s) USING 'builtin:connection';
        END IF;
    END LOOP;
END $$;
