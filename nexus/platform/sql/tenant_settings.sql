-- ============================================================================
-- platform.tenant_settings: per-tenant self-service policy switches
--
-- One row per tenant, one boolean column per switch. A missing row means "all defaults"; the defaults live in
-- shared/tenantpolicy and the columns carry the same value, so "never saved" and "saved with every switch on" are
-- the same state - which is exactly right.
--
-- Current switches (all default true; a tenant withdraws one deliberately):
--   agents_write_global_vars  agents may write {schema}.global_vars through update_global_var (reading is not gated;
--                             a write is tenant-wide and immediate - there is no release step to undo it)
--   agents_write_versions     draft side of versioning: apply a version into the draft, delete a historical version
--   agents_publish_versions   production side: release / rollback / unrelease
--   agents_write_endpoints    endpoint slots of an agent / flow: create one, delete one (a slot stays unexposed)
--   agents_expose_endpoints   the exposure switch: expose outside the tenant, retract back (retract shares the key so
--                             an agent can always undo the exposure it made)
--
-- Why columns and not a jsonb document: the set of switches is fixed in code, so the document's "carry unknown keys"
-- property had no reader, while its costs were real - a hand-edited non-boolean value made the reader fail closed, and
-- saving one switch was a read-modify-write of the whole document (two admins saving different switches lost one).
-- Columns are typed, default at insert, and update in one statement.
--
-- Why a table of its own rather than a column on agent_configs: that table is numeric safety valves with a system row
-- acting as a ceiling, and a tenant may only tighten it. A policy switch has the opposite default, so folding it in
-- would put two merge rules in one table. No system row: this is tenant-local policy, not a platform ceiling.
--
-- Why the platform schema and not the tenant's own: a tenant-schema table is only materialised by CreateTenant, so every
-- existing tenant would need a backfill and one missed tenant becomes a silently failing read; this table is created
-- once on boot for every tenant, present and future. The trade-off is that DROP SCHEMA does not take the row with it,
-- so provision.Remove deletes it explicitly (it is in the platform-table cleanup list there).
--
-- Idempotent: safe to re-run. deploy/poc/entrypoint.sh applies the platform SQL on every boot.
-- Reads are not cached: a security switch must take effect on the next tool call, not after a TTL.
-- ============================================================================
CREATE TABLE IF NOT EXISTS platform.tenant_settings (
    tenant_id                 varchar(32) PRIMARY KEY,   -- 't0' and so on; no system row
    agents_write_global_vars  boolean     NOT NULL DEFAULT true,
    agents_write_versions     boolean     NOT NULL DEFAULT true,
    agents_publish_versions   boolean     NOT NULL DEFAULT true,
    agents_write_endpoints    boolean     NOT NULL DEFAULT true,
    agents_expose_endpoints   boolean     NOT NULL DEFAULT true,
    updated_by                uuid        NULL,
    updated_at                timestamptz NOT NULL DEFAULT now()
);

-- Existing installations created this table as a single `settings` jsonb document. Add the columns and move the stored
-- values across **once**: the guard is "the column was not there yet", so a later boot never overwrites a value an
-- administrator saved after the migration (the old document is frozen and would otherwise win every boot).
--
-- A stored value that is not a JSON boolean keeps the column default. The old reader refused the action on a type
-- error, but the only way to get one is a hand edit; refusing every write for a tenant because of a stray string is the
-- worse failure, and the row is visible in this table either way.
DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM information_schema.columns
         WHERE table_schema = 'platform'
           AND table_name   = 'tenant_settings'
           AND column_name  = 'agents_write_versions'
    ) THEN
        ALTER TABLE platform.tenant_settings
            ADD COLUMN agents_write_global_vars boolean NOT NULL DEFAULT true,
            ADD COLUMN agents_write_versions    boolean NOT NULL DEFAULT true,
            ADD COLUMN agents_publish_versions  boolean NOT NULL DEFAULT true,
            ADD COLUMN agents_write_endpoints   boolean NOT NULL DEFAULT true,
            ADD COLUMN agents_expose_endpoints  boolean NOT NULL DEFAULT true;

        IF EXISTS (
            SELECT 1 FROM information_schema.columns
             WHERE table_schema = 'platform'
               AND table_name   = 'tenant_settings'
               AND column_name  = 'settings'
        ) THEN
            UPDATE platform.tenant_settings SET
                agents_write_global_vars = CASE WHEN jsonb_typeof(settings->'agents_write_global_vars') = 'boolean'
                    THEN (settings->>'agents_write_global_vars')::boolean ELSE agents_write_global_vars END,
                agents_write_versions = CASE WHEN jsonb_typeof(settings->'agents_write_versions') = 'boolean'
                    THEN (settings->>'agents_write_versions')::boolean ELSE agents_write_versions END,
                agents_publish_versions = CASE WHEN jsonb_typeof(settings->'agents_publish_versions') = 'boolean'
                    THEN (settings->>'agents_publish_versions')::boolean ELSE agents_publish_versions END,
                agents_write_endpoints = CASE WHEN jsonb_typeof(settings->'agents_write_endpoints') = 'boolean'
                    THEN (settings->>'agents_write_endpoints')::boolean ELSE agents_write_endpoints END,
                agents_expose_endpoints = CASE WHEN jsonb_typeof(settings->'agents_expose_endpoints') = 'boolean'
                    THEN (settings->>'agents_expose_endpoints')::boolean ELSE agents_expose_endpoints END
             WHERE settings IS NOT NULL AND settings <> '{}'::jsonb;
        END IF;
    END IF;
END $$;

-- `settings` is deliberately left in place for one release: a rollback to the previous build must still be able to
-- read it. Drop it in the next release with:
--   ALTER TABLE platform.tenant_settings DROP COLUMN IF EXISTS settings;

COMMENT ON TABLE platform.tenant_settings IS
    'Per-tenant policy switches (one boolean column per switch): missing row = the code default; see shared/tenantpolicy';
COMMENT ON COLUMN platform.tenant_settings.agents_write_global_vars IS 'Agents may write global variables (update_global_var); a write is tenant-wide and immediate';
COMMENT ON COLUMN platform.tenant_settings.agents_write_versions IS 'Agents may edit the draft side of versioning (apply into the draft, delete a historical version)';
COMMENT ON COLUMN platform.tenant_settings.agents_publish_versions IS 'Agents may move the production pointer (release / rollback / unrelease)';
COMMENT ON COLUMN platform.tenant_settings.agents_write_endpoints IS 'Agents may create / delete an endpoint slot on an agent or a flow (a slot is unexposed until expose is used)';
COMMENT ON COLUMN platform.tenant_settings.agents_expose_endpoints IS 'Agents may expose / retract endpoints to callers outside the tenant';
