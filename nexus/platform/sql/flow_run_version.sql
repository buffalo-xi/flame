-- ============================================================================
-- flow_run_records: add flow_version
--
-- Why: production entry points only run the is_current version, but the record carried no version number, so
-- "which version did this production run execute" could not be answered afterwards - and guessing from started_at
-- is wrong as soon as the version changes on the same day. An audit trail needs the number that was actually
-- executed, not the number that is live now.
--
-- NULL means the run executed no release at all (the editor's debugger, a trial run): both work on the draft, whose
-- content keeps moving. Existing rows stay NULL - the information was never captured and cannot be invented.
--
-- Idempotent: ADD COLUMN IF NOT EXISTS, and nothing is backfilled.
-- ============================================================================
DO $mig$
DECLARE
    s text;
BEGIN
    FOR s IN
        SELECT table_schema
          FROM information_schema.tables
         WHERE table_name = 'flow_run_records'
           AND table_schema NOT IN ('pg_catalog', 'information_schema', 'public', 'platform')
         ORDER BY table_schema
    LOOP
        EXECUTE format('ALTER TABLE %I.flow_run_records ADD COLUMN IF NOT EXISTS flow_version integer', s);
        RAISE NOTICE '%: flow_run_records.flow_version OK', s;
    END LOOP;
END $mig$;

-- Check: the column exists in every tenant schema, and the type is integer rather than text.
SELECT table_schema, column_name, data_type
  FROM information_schema.columns
 WHERE table_name = 'flow_run_records' AND column_name = 'flow_version'
 ORDER BY table_schema;
