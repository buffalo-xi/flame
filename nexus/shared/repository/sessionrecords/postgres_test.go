package sessionrecords

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"testing"
	"time"

	_ "github.com/lib/pq"

	"flame/nexus/shared/db"
	"flame/nexus/shared/models"
)

// A limited read keeps the most recent N records, not the first N, and a run-type filter keeps debugger rows out of a
// real call's history. Rows written before the run_type column existed (empty string here, NULL in production) fold into
// "call", so an upgrade does not hide the old production history.
//
// Skipped unless FLAME_TEST_DSN is set, e.g.
//
//	FLAME_TEST_DSN='postgres://postgres:pg@localhost:5432/postgres?sslmode=disable' go test ./shared/repository/sessionrecords
//
// The test only ever creates and drops its own schema, so pointing it at a development database is fine.
func TestListBySessionScopesRunTypes(t *testing.T) {
	dsn := os.Getenv("FLAME_TEST_DSN")
	if dsn == "" {
		t.Skip("FLAME_TEST_DSN is not set")
	}
	conn, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatalf("failed to open the database: %v", err)
	}
	defer conn.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	schema := fmt.Sprintf("t_session_probe_%d", time.Now().UnixNano()%1_000_000)
	if _, err := conn.ExecContext(ctx, `CREATE SCHEMA `+schema); err != nil {
		t.Fatalf("failed to create the probe schema: %v", err)
	}
	defer func() { _, _ = conn.ExecContext(context.Background(), `DROP SCHEMA `+schema+` CASCADE`) }()

	// Only the columns ListBySession reads: the real table carries the same set (see sessionRecordColumns).
	if _, err := conn.ExecContext(ctx, `
		CREATE TABLE `+schema+`.session_records (
			id uuid PRIMARY KEY,
			owner_type text, owner_id text, session_id text, run_id uuid,
			input jsonb, output text, run_type text, duration_ms bigint, status text, error text,
			created_at timestamptz NOT NULL
		)`); err != nil {
		t.Fatalf("failed to create the probe table: %v", err)
	}

	base := time.Now().UTC().Truncate(time.Second)
	runs := []struct {
		id      string
		runType string
	}{
		{"11111111-1111-1111-1111-111111111111", ""}, // predates the column, reads as "call"
		{"22222222-2222-2222-2222-222222222222", "call"},
		{"33333333-3333-3333-3333-333333333333", "call"},
		{"55555555-5555-5555-5555-555555555555", "debug"},
		{"66666666-6666-6666-6666-666666666666", "debug"},
	}
	for i, run := range runs {
		if _, err := conn.ExecContext(ctx, `INSERT INTO `+schema+`.session_records
			(id, owner_type, owner_id, session_id, run_id, input, output, run_type, duration_ms, status, error, created_at)
			VALUES ($1,'flow','f1','s1','44444444-4444-4444-4444-444444444444','{}',$2,$3,1,'ok','',$4)`,
			run.id, fmt.Sprintf("out-%d", i), run.runType, base.Add(time.Duration(i)*time.Minute)); err != nil {
			t.Fatalf("failed to insert record %d: %v", i, err)
		}
	}

	prev := db.DB
	db.DB = conn
	t.Cleanup(func() { db.DB = prev })
	repo := NewRepository()

	// Unfiltered, limited: the two most recent rows are the debugger ones, returned oldest first.
	all, err := repo.ListBySession(schema, models.SessionOwnerTypeFlow, "f1", "s1", 2, nil, nil)
	if err != nil {
		t.Fatalf("ListBySession(all) = %v", err)
	}
	if len(all) != 2 || all[0].ID != runs[3].id || all[1].ID != runs[4].id {
		t.Fatalf("all = %v, want the two debugger rows in oldest-first order", idsOf(all))
	}

	// A real call reads only real calls, and the legacy row (empty run_type) belongs to that history.
	calls, err := repo.ListBySession(schema, models.SessionOwnerTypeFlow, "f1", "s1", 0, nil, []string{"call"})
	if err != nil {
		t.Fatalf("ListBySession(call) = %v", err)
	}
	if len(calls) != 3 || calls[0].ID != runs[0].id || calls[1].ID != runs[1].id || calls[2].ID != runs[2].id {
		t.Fatalf("calls = %v, want the three call rows (legacy first)", idsOf(calls))
	}

	// The limit applies after the filter, so it keeps the newest call rows rather than the newest rows overall.
	tail, err := repo.ListBySession(schema, models.SessionOwnerTypeFlow, "f1", "s1", 2, nil, []string{"call"})
	if err != nil {
		t.Fatalf("ListBySession(call, limit) = %v", err)
	}
	if len(tail) != 2 || tail[0].ID != runs[1].id || tail[1].ID != runs[2].id {
		t.Fatalf("tail = %v, want the two newest call rows", idsOf(tail))
	}
}

func idsOf(records []models.SessionRecord) []string {
	out := make([]string, 0, len(records))
	for _, r := range records {
		out = append(out, r.ID)
	}
	return out
}
