package repository

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	_ "github.com/lib/pq"

	"flame/nexus/shared/auth"
	"flame/nexus/shared/db"
	"flame/nexus/shared/models"
)

// The list query carries the target's own state (target_status / target_released) so the tool catalog can mark a local
// endpoint whose workflow cannot run, without a second query per run.
//
// This file exists because that is SQL: the SELECT, the LEFT JOINs and the scan order only fail at runtime, and a
// mismatched column list is invisible to every unit test that uses a fake repository.
//
// Skipped unless FLAME_TEST_DSN is set, e.g.
//
//	FLAME_TEST_DSN='postgres://postgres:pg@localhost:5432/postgres?sslmode=disable' go test ./shared/repository/svcendpoints
//
// It applies the shipped tenant template into a throwaway schema and drops it again; no existing tenant is touched.
func TestEndpointListCarriesTargetState(t *testing.T) {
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

	schema := fmt.Sprintf("t_endpoint_%d", time.Now().UnixNano()%1_000_000)
	if _, err := conn.ExecContext(ctx, `CREATE SCHEMA `+schema); err != nil {
		t.Fatalf("failed to create the probe schema: %v", err)
	}
	defer func() { _, _ = conn.ExecContext(context.Background(), `DROP SCHEMA `+schema+` CASCADE`) }()

	// The shipped template, not a hand-written subset: a renamed column in schema.sql must break this test too.
	schemaSQL, err := os.ReadFile(filepath.Join("..", "..", "..", "platform", "provision", "template", "schema.sql"))
	if err != nil {
		t.Fatalf("failed to read the tenant template: %v", err)
	}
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

	const (
		flowOK          = "11111111-1111-1111-1111-111111111111"
		flowDeprecated  = "22222222-2222-2222-2222-222222222222"
		flowDraft       = "33333333-3333-3333-3333-333333333333"
		agentOK         = "44444444-4444-4444-4444-444444444444"
		agentDeprecated = "55555555-5555-5555-5555-555555555555"
	)
	if _, err := conn.ExecContext(ctx, `INSERT INTO `+schema+`.flows (id, name, diagram, description, status)
		VALUES ($1, 'flow-ok', '{"nodes":[]}'::jsonb, 'probe', 1),
		       ($2, 'flow-deprecated', '{"nodes":[]}'::jsonb, 'probe', 3),
		       ($3, 'flow-draft', '{"nodes":[]}'::jsonb, 'probe', 1)`,
		flowOK, flowDeprecated, flowDraft); err != nil {
		t.Fatalf("failed to insert the probe flows: %v", err)
	}
	// Two flows have a released version, the draft one does not: that is exactly the "cannot run" state the catalog has
	// to report, and it cannot be derived from flows.status.
	if _, err := conn.ExecContext(ctx, `INSERT INTO `+schema+`.flow_versions (flow_id, version, name, is_current)
		VALUES ($1, 1, 'flow-ok', true), ($2, 1, 'flow-deprecated', true)`, flowOK, flowDeprecated); err != nil {
		t.Fatalf("failed to insert the probe versions: %v", err)
	}
	// Two agents: the deprecated one is the case the editor must not offer as an endpoint target, and it can only be
	// recognised through the same COALESCE on the join (agents and workflows share one status scale).
	if _, err := conn.ExecContext(ctx, `INSERT INTO `+schema+`.agents (id, name, status)
		VALUES ($1, 'agent-ok', 1), ($2, 'agent-deprecated', 3)`, agentOK, agentDeprecated); err != nil {
		t.Fatalf("failed to insert the probe agents: %v", err)
	}
	if _, err := conn.ExecContext(ctx, `INSERT INTO `+schema+`.svc_endpoints
		(id, name, description, target_id, target_type, protocol, exposed, input_schema)
		VALUES ('aaaaaaaa-0000-0000-0000-000000000001', 'flow-ok', 'probe', $1, 'flow', 'rpc', false, '{}'::jsonb),
		       ('aaaaaaaa-0000-0000-0000-000000000002', 'flow-deprecated', 'probe', $2, 'flow', 'rpc', false, '{}'::jsonb),
		       ('aaaaaaaa-0000-0000-0000-000000000003', 'flow-draft', 'probe', $3, 'flow', 'rpc', false, '{}'::jsonb),
		       ('aaaaaaaa-0000-0000-0000-000000000004', 'agent-ok', 'probe', $4, 'agent', 'rpc', true, '{}'::jsonb),
		       ('aaaaaaaa-0000-0000-0000-000000000005', 'agent-deprecated', 'probe', $5, 'agent', 'rpc', false, '{}'::jsonb)`,
		flowOK, flowDeprecated, flowDraft, agentOK, agentDeprecated); err != nil {
		t.Fatalf("failed to insert the probe endpoints: %v", err)
	}

	repo := NewRepository()
	ai := &auth.AuthInfo{Schema: schema}

	// The local-endpoint catalogue path (tool catalog): protocol rpc + target flow only.
	eps, err := repo.ListAll(ai, &ListSvcEndpointsRequest{Protocol: "rpc", TargetType: "flow"})
	if err != nil {
		t.Fatalf("ListAll = %v", err)
	}
	if len(eps) != 3 {
		t.Fatalf("local endpoints = %d, want 3", len(eps))
	}
	want := map[string]struct {
		status   int
		released bool
		exposed  bool
	}{
		"flow-ok":         {models.StatusNormal, true, false},
		"flow-deprecated": {models.StatusDeprecated, true, false},
		"flow-draft":      {models.StatusNormal, false, false},
	}
	for _, ep := range eps {
		w, ok := want[ep.Name]
		if !ok {
			t.Fatalf("unexpected endpoint %q", ep.Name)
		}
		if ep.TargetStatus != w.status {
			t.Errorf("%s: TargetStatus = %d, want %d", ep.Name, ep.TargetStatus, w.status)
		}
		if ep.TargetReleased != w.released {
			t.Errorf("%s: TargetReleased = %v, want %v", ep.Name, ep.TargetReleased, w.released)
		}
		if bool(ep.Exposed) != w.exposed {
			t.Errorf("%s: Exposed = %v, want %v", ep.Name, ep.Exposed, w.exposed)
		}
		if string(ep.TargetName) != ep.Name {
			t.Errorf("%s: TargetName = %q, want the joined name", ep.Name, ep.TargetName)
		}
	}

	// The paged list shares the same SELECT and scan; an agent endpoint has no release requirement.
	paged, _, err := repo.List(ai, &ListSvcEndpointsRequest{Protocol: "rpc", Page: 1, Limit: 10})
	if err != nil {
		t.Fatalf("List = %v", err)
	}
	if len(paged) != 5 {
		t.Fatalf("all rpc endpoints = %d, want 5", len(paged))
	}
	for _, ep := range paged {
		if ep.TargetType != "agent" {
			continue
		}
		// Agent targets have no release requirement; the deprecated one must still surface its status, because the flow
		// editor reads it to stop offering that endpoint.
		if !ep.TargetReleased {
			t.Errorf("%s: TargetReleased = false, an agent target has no release requirement", ep.Name)
		}
		wantStatus := models.StatusNormal
		if ep.Name == "agent-deprecated" {
			wantStatus = models.StatusDeprecated
		}
		if ep.TargetStatus != wantStatus {
			t.Errorf("%s: TargetStatus = %d, want %d", ep.Name, ep.TargetStatus, wantStatus)
		}
	}

	// The list page filters by the target's state, and the pager's total comes from the same WHERE: two probes have a
	// deprecated target (one flow, one agent), so filtering in the browser after the page would report a wrong count.
	deprecatedEps, deprecatedTotal, err := repo.List(ai, &ListSvcEndpointsRequest{
		TargetStatus: models.StatusDeprecated, Page: 1, Limit: 10,
	})
	if err != nil {
		t.Fatalf("List(target_status=deprecated) = %v", err)
	}
	if len(deprecatedEps) != 2 || deprecatedTotal != 2 {
		t.Fatalf("deprecated target endpoints = %d (total %d), want 2", len(deprecatedEps), deprecatedTotal)
	}
	for _, ep := range deprecatedEps {
		if ep.TargetStatus != models.StatusDeprecated {
			t.Errorf("%s: TargetStatus = %d, the filter returned a live target", ep.Name, ep.TargetStatus)
		}
	}
	// A live target is the complementary filter; the draft flow is live even though it cannot run, because the filter
	// reads the entity's state and not its release.
	liveEps, liveTotal, err := repo.List(ai, &ListSvcEndpointsRequest{
		TargetStatus: models.StatusNormal, Page: 1, Limit: 10,
	})
	if err != nil {
		t.Fatalf("List(target_status=normal) = %v", err)
	}
	if len(liveEps) != 3 || liveTotal != 3 {
		t.Fatalf("live target endpoints = %d (total %d), want 3", len(liveEps), liveTotal)
	}
}
