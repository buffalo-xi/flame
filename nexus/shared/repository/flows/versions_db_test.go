package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	_ "github.com/lib/pq"

	"flame/nexus/shared/auth"
	"flame/nexus/shared/db"
)

// The version rules are SQL, so no pure-function test can see them: this one runs the shipped tenant template against a
// throwaway schema and then exercises the three invariants through the repository.
//
//  1. A number is never handed out twice: after v2 is pruned, the next release is v3 (the counter lives on the flow).
//  2. The history is never emptied while the flow stays: the last remaining version is refused even when nothing is
//     released, which is the state an unrelease leaves behind.
//  3. The current version is refused on its own terms, and "which version production runs / is the draft ahead"
//     comes from one query, so the console badge and the version tools cannot disagree.
//
// Skipped unless FLAME_TEST_DSN is set, e.g.
//
//	FLAME_TEST_DSN='postgres://postgres:pg@localhost:5432/postgres?sslmode=disable' go test ./shared/repository/flows
//
// The test only ever creates and drops its own schema, so pointing it at a development database is fine.
func TestFlowVersionInvariants(t *testing.T) {
	dsn := os.Getenv("FLAME_TEST_DSN")
	if dsn == "" {
		t.Skip("FLAME_TEST_DSN is not set")
	}
	conn, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatalf("failed to open the database: %v", err)
	}
	defer conn.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	schema := fmt.Sprintf("t_flowver_%d", time.Now().UnixNano()%1_000_000)
	if _, err := conn.ExecContext(ctx, `CREATE SCHEMA `+schema); err != nil {
		t.Fatalf("failed to create the probe schema: %v", err)
	}
	defer func() { _, _ = conn.ExecContext(context.Background(), `DROP SCHEMA `+schema+` CASCADE`) }()

	// The shipped template, not a hand-written subset: a column renamed in schema.sql must break this test too, which is
	// the whole point of running the real DDL instead of the six columns the queries happen to touch.
	schemaSQL, err := os.ReadFile(filepath.Join("..", "..", "..", "platform", "provision", "template", "schema.sql"))
	if err != nil {
		t.Fatalf("failed to read the tenant template: %v", err)
	}
	// Same mechanics as provision.CreateTenant: the template is written with unqualified names, so a transaction-scoped
	// search_path is what puts it in the probe schema instead of public. The repository itself never relies on
	// search_path - every query is schema-qualified - which is why only this step needs it.
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("failed to begin: %v", err)
	}
	if _, err := tx.ExecContext(ctx, `SELECT set_config('search_path', $1, true)`, schema); err != nil {
		t.Fatalf("failed to set search_path: %v", err)
	}
	if _, err := tx.ExecContext(ctx, string(schemaSQL)); err != nil {
		t.Fatalf("the tenant template failed to apply: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("failed to commit the template: %v", err)
	}

	prev := db.DB
	db.DB = conn
	t.Cleanup(func() { db.DB = prev })

	repo := NewRepository()
	ai := &auth.AuthInfo{Schema: schema}
	flowID := "11111111-1111-1111-1111-111111111111"
	if _, err := conn.ExecContext(ctx, `INSERT INTO `+schema+`.flows (id, name, diagram, description)
		VALUES ($1, 'probe', '{"nodes":[]}'::jsonb, 'probe')`, flowID); err != nil {
		t.Fatalf("failed to insert the probe flow: %v", err)
	}

	// Nothing released: current = 0 and "changed" is false - there is nothing to be changed from.
	if current, changed, err := repo.FlowVersionState(ai, flowID); err != nil || current != 0 || changed {
		t.Fatalf("state of a never-released flow = (%d, %v, %v), want (0, false, nil)", current, changed, err)
	}

	if v, err := repo.ReleaseFlowVersion(ai, flowID, "first"); err != nil || v.Version != 1 {
		t.Fatalf("first release = (%v, %v), want v1", v, err)
	}
	if current, changed, err := repo.FlowVersionState(ai, flowID); err != nil || current != 1 || changed {
		t.Fatalf("state right after v1 = (%d, %v, %v), want (1, false, nil)", current, changed, err)
	}

	// A saved edit that is not released: production stays on v1, and that is exactly what draft_changed has to say.
	if _, err := conn.ExecContext(ctx, `UPDATE `+schema+`.flows SET diagram = '{"nodes":[{"id":"1"}]}'::jsonb WHERE id = $1`, flowID); err != nil {
		t.Fatalf("failed to edit the draft: %v", err)
	}
	if current, changed, err := repo.FlowVersionState(ai, flowID); err != nil || current != 1 || !changed {
		t.Fatalf("state of a dirty draft = (%d, %v, %v), want (1, true, nil)", current, changed, err)
	}

	if v, err := repo.ReleaseFlowVersion(ai, flowID, "second"); err != nil || v.Version != 2 {
		t.Fatalf("second release = (%v, %v), want v2", v, err)
	}
	if _, _, err := repo.FlowVersionState(ai, flowID); err != nil {
		t.Fatalf("state after v2: %v", err)
	}

	// The current version refuses even though a second one exists.
	if err := repo.DeleteFlowVersion(ai, flowID, 2); !errors.Is(err, ErrCannotDeleteCurrentVersion) {
		t.Fatalf("delete current = %v, want ErrCannotDeleteCurrentVersion", err)
	}

	if _, err := repo.RollbackFlowVersion(ai, flowID, 1); err != nil {
		t.Fatalf("rollback to v1: %v", err)
	}
	if err := repo.DeleteFlowVersion(ai, flowID, 2); err != nil {
		t.Fatalf("delete a historical v2: %v", err)
	}

	// The heart of it: v2 is gone, and the next release must still be v3. With MAX(version)+1 this is v2 again, and the
	// same number would name two different contents a week apart.
	v, err := repo.ReleaseFlowVersion(ai, flowID, "third")
	if err != nil {
		t.Fatalf("release after pruning v2: %v", err)
	}
	if v.Version != 3 {
		t.Fatalf("release after pruning v2 = v%d, want v3 (a pruned number must not be reused)", v.Version)
	}

	var counter int
	if err := conn.QueryRowContext(ctx, `SELECT last_version FROM `+schema+`.flows WHERE id = $1`, flowID).Scan(&counter); err != nil {
		t.Fatalf("failed to read the counter: %v", err)
	}
	if counter != 3 {
		t.Errorf("flows.last_version = %d, want 3 (the high-water mark has to survive the delete)", counter)
	}

	// unrelease -> prune v3 -> the single remaining v1 is still protected. This is the state where the old guard (nested
	// inside is_current) let the whole history go.
	if _, err := repo.UnreleaseFlowVersion(ai, flowID); err != nil {
		t.Fatalf("unrelease: %v", err)
	}
	if err := repo.DeleteFlowVersion(ai, flowID, 3); err != nil {
		t.Fatalf("delete v3 after unrelease: %v", err)
	}
	var lastVersionErr *ErrLastVersion
	if err := repo.DeleteFlowVersion(ai, flowID, 1); !errors.As(err, &lastVersionErr) {
		t.Fatalf("delete the only version = %v, want *ErrLastVersion", err)
	}
	if lastVersionErr.Version != 1 {
		t.Errorf("ErrLastVersion.Version = %d, want 1", lastVersionErr.Version)
	}

	if current, changed, err := repo.FlowVersionState(ai, flowID); err != nil || current != 0 || changed {
		t.Fatalf("state after unrelease = (%d, %v, %v), want (0, false, nil)", current, changed, err)
	}
	list, err := repo.ListFlowVersions(ai, flowID)
	if err != nil {
		t.Fatalf("list after pruning: %v", err)
	}
	if len(list) != 1 || list[0].Version != 1 {
		t.Fatalf("history after pruning = %+v, want exactly v1", list)
	}
}
