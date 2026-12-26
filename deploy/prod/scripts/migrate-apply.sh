#!/bin/sh
# Applies the platform SQL in directory order (numeric filename prefixes encode dependency order) and
# records what ran in platform.schema_migrations. Shared by the prod `migrate` job and the PoC
# entrypoint (SQL_DIR overrides the directory).
#
#   migrate-apply.sh            # apply every pending script (already-applied files are skipped)
#   migrate-apply.sh --check    # do not apply: list pending scripts, fail on checksum drift
#
# Rules:
#   * a script already recorded with the same sha256 is skipped;
#   * a script recorded with a different sha256 is an error (never edit an applied migration);
#   * each script + its schema_migrations row run in one transaction under a PostgreSQL advisory
#     xact lock, so a failure leaves neither half-applied DDL nor a false record;
#   * the first run on an existing database executes every script once (platform scripts are
#     idempotent by design); from then on only new files run.
set -eu

SQL_DIR=${SQL_DIR:-/sql}
PGDATABASE=${PGDATABASE:-flame}
mode=apply
case "${1:-}" in
    --check|--status) mode=check ;;
esac

psql_quiet() {
    psql -q -v ON_ERROR_STOP=1 -d "$PGDATABASE" "$@"
}

# Bootstrap the platform schema and the migration ledger.
psql_quiet -c 'CREATE SCHEMA IF NOT EXISTS platform'
psql_quiet -c 'CREATE TABLE IF NOT EXISTS platform.schema_migrations (
    filename    text PRIMARY KEY,
    checksum    text NOT NULL,
    applied_at  timestamptz NOT NULL DEFAULT now(),
    duration_ms integer NOT NULL DEFAULT 0
)'

if [ ! -d "$SQL_DIR" ]; then
    echo "migrate: SQL directory not found: $SQL_DIR" >&2
    exit 1
fi

# Sorted directory listing is the execution order (LC_ALL=C keeps the numeric prefixes stable).
files=$(LC_ALL=C ls "$SQL_DIR"/*.sql 2>/dev/null || true)
if [ -z "$files" ]; then
    echo "migrate: no .sql files in $SQL_DIR" >&2
    exit 1
fi

drift=0
pending=0
applied=0
for path in $files; do
    f=$(basename "$path")
    sum=$(sha256sum "$path" | awk '{print $1}')
    recorded=$(psql -tA -v ON_ERROR_STOP=1 -d "$PGDATABASE" \
        -c "SELECT checksum FROM platform.schema_migrations WHERE filename = '$f'" || true)
    recorded=$(printf '%s' "$recorded" | tr -d '\r\n')
    if [ -n "$recorded" ]; then
        if [ "$recorded" != "$sum" ]; then
            echo "migrate: CHECKSUM DRIFT  $f (recorded ${recorded%????????????????????????????????}, file $sum)" >&2
            drift=$((drift + 1))
        else
            applied=$((applied + 1))
        fi
        continue
    fi
    pending=$((pending + 1))
    if [ "$mode" = check ]; then
        echo "  pending  $f"
        continue
    fi
    printf '  apply    %s\n' "$f"
    start=$(date +%s)
    # One transaction, one session: advisory xact lock -> script -> ledger row.
    psql -q -v ON_ERROR_STOP=1 -d "$PGDATABASE" --single-transaction \
        -c "SELECT pg_advisory_xact_lock(76340301)" \
        -f "$path" \
        -c "INSERT INTO platform.schema_migrations (filename, checksum, duration_ms)
            VALUES ('$f', '$sum', 0) ON CONFLICT (filename) DO NOTHING"
    end=$(date +%s)
    ms=$(( (end - start) * 1000 ))
    psql_quiet -c "UPDATE platform.schema_migrations SET duration_ms = $ms, applied_at = now() WHERE filename = '$f'"
done

if [ "$drift" -gt 0 ]; then
    echo "migrate: $drift applied migration(s) differ from their recorded checksum - restore the file or add a new migration" >&2
    exit 1
fi
if [ "$mode" = check ]; then
    echo "migrate: $applied applied, $pending pending, no checksum drift"
    exit 0
fi
echo "migrate: done ($pending applied, $applied already up to date)"
