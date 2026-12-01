-- ============================================================================
-- Version numbers are never reused: add the high-water mark to every versioned entity
--
-- Why: releases used to take MAX(version) + 1, so deleting the highest version handed its number to the next
-- release. The same v3 could name two different contents a week apart, and an external record (a release ticket,
-- an audit trail) silently stopped matching - with no error anywhere. `last_version` is the high-water mark that
-- survives deletion, and the next release is last_version + 1.
--
-- Backfill: last_version = GREATEST(existing counter, highest version row), so a schema that already released v3
-- starts at 3 and its next release is v4. Nothing is ever lowered. Private skills are versioned as part of their
-- agent and keep 0.
--
-- Idempotent: ADD COLUMN IF NOT EXISTS, and the backfill only ever raises the counter.
-- ============================================================================
DO $mig$
DECLARE
    s text;
BEGIN
    FOR s IN
        SELECT table_schema
          FROM information_schema.tables
         WHERE table_name = 'flows'
           AND table_schema NOT IN ('pg_catalog', 'information_schema', 'public', 'platform')
         ORDER BY table_schema
    LOOP
        EXECUTE format('ALTER TABLE %I.flows ADD COLUMN IF NOT EXISTS last_version integer NOT NULL DEFAULT 0', s);
        EXECUTE format('ALTER TABLE %I.agents ADD COLUMN IF NOT EXISTS last_version integer NOT NULL DEFAULT 0', s);
        EXECUTE format('ALTER TABLE %I.skills ADD COLUMN IF NOT EXISTS last_version integer NOT NULL DEFAULT 0', s);
        EXECUTE format('ALTER TABLE %I.custom_tools ADD COLUMN IF NOT EXISTS last_version integer NOT NULL DEFAULT 0', s);

        EXECUTE format($sql$
            UPDATE %I.flows f
               SET last_version = GREATEST(f.last_version,
                   COALESCE((SELECT MAX(v.version) FROM %I.flow_versions v WHERE v.flow_id = f.id), 0))
        $sql$, s, s);
        EXECUTE format($sql$
            UPDATE %I.agents a
               SET last_version = GREATEST(a.last_version,
                   COALESCE((SELECT MAX(v.version) FROM %I.agent_versions v WHERE v.agent_id = a.id), 0))
        $sql$, s, s);
        EXECUTE format($sql$
            UPDATE %I.skills sk
               SET last_version = GREATEST(sk.last_version,
                   COALESCE((SELECT MAX(v.version) FROM %I.skill_versions v WHERE v.skill_id = sk.id), 0))
        $sql$, s, s);
        EXECUTE format($sql$
            UPDATE %I.custom_tools t
               SET last_version = GREATEST(t.last_version,
                   COALESCE((SELECT MAX(v.version) FROM %I.tool_versions v WHERE v.tool_id = t.id), 0))
        $sql$, s, s);

        RAISE NOTICE '%: last_version counters backfilled', s;
    END LOOP;
END $mig$;

-- Check: all four versioned tables in every tenant schema carry the counter.
SELECT t.table_schema, t.table_name, c.data_type, c.column_default
  FROM information_schema.tables t
  JOIN information_schema.columns c
    ON c.table_schema = t.table_schema AND c.table_name = t.table_name
 WHERE t.table_name IN ('flows', 'agents', 'skills', 'custom_tools')
   AND c.column_name = 'last_version'
   AND t.table_schema NOT IN ('pg_catalog', 'information_schema', 'public', 'platform')
 ORDER BY t.table_schema, t.table_name;
