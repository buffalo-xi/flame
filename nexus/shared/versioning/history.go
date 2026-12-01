package versioning

// The history a **tool result** shows: the header plus the two numbers the manifest collapses to.
//
// The skill and the custom-tool managers each carried this SELECT verbatim; the two copies differed only in their table
// name, which is the state in which one of them eventually loses a column and no compiler notices. This is the one home for
// the projection the model reads.
//
// The console's list endpoints deliberately keep their own, wider projection (they also return name / description / the
// tool contract): a model comparing two definitions does not need display fields, and a caller that does need them should
// not get a row type that is mostly zero values.

import (
	"fmt"
	"time"

	"flame/nexus/shared/db"
	"flame/tools/xsql"
)

// VersionRow is one row of a *_versions table as a history list reports it: no file bodies, no entity columns.
type VersionRow struct {
	Version       int
	Current       bool
	Note          string
	CreatedByName string
	CreatedAt     time.Time
	FilesCount    int
	TotalBytes    int64
}

// ListVersionRows reads one entity's version history, newest first.
//
// table and keyColumn are identifiers, never model input: callers pass the schema-qualified version table and its foreign
// key (skill_id / tool_id) from code that already resolved the entity; key is that entity's id.
func ListVersionRows(schema, table, keyColumn, key string) ([]VersionRow, error) {
	rows, err := db.DB.Query(`SELECT v.version, v.is_current, COALESCE(v.note,''), COALESCE(u.name,''), v.created_at,
			COALESCE(jsonb_array_length(v.files), 0),
			COALESCE((SELECT sum((e->>'size')::bigint) FROM jsonb_array_elements(v.files) e), 0)
		FROM `+table+` v
		LEFT JOIN `+schema+`.users u ON u.id = v.created_by
		WHERE v.`+keyColumn+` = $1
		ORDER BY v.version DESC`, key)
	if err != nil {
		return nil, fmt.Errorf("failed to read the version history: %w", err)
	}
	defer rows.Close()

	out := make([]VersionRow, 0)
	for rows.Next() {
		var (
			row       VersionRow
			createdAt xsql.Time
		)
		if err := rows.Scan(&row.Version, &row.Current, &row.Note, &row.CreatedByName, &createdAt,
			&row.FilesCount, &row.TotalBytes); err != nil {
			return nil, fmt.Errorf("failed to read the version history: %w", err)
		}
		if !createdAt.IsZero() {
			row.CreatedAt = time.Time(createdAt)
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to read the version history: %w", err)
	}
	return out, nil
}
