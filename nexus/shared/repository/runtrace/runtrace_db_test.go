package runtrace

import (
	"database/sql"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"flame/nexus/shared/config"
	"flame/nexus/shared/db"

	"github.com/google/uuid"
)

func setupTraceDrill(t *testing.T) (*sql.DB, string) {
	t.Helper()
	dsn := os.Getenv("FLAME_TEST_DSN")
	if dsn == "" {
		t.Skip("FLAME_TEST_DSN is not set")
	}
	conn, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	if err := conn.Ping(); err != nil {
		conn.Close()
		t.Fatalf("reach database: %v", err)
	}
	schema := fmt.Sprintf("t_trace_%d", time.Now().UnixNano()%1_000_000)
	stmts := []string{
		`CREATE SCHEMA ` + schema,
		`CREATE TABLE ` + schema + `.agents (id uuid PRIMARY KEY, name text NOT NULL DEFAULT '')`,
		`CREATE TABLE ` + schema + `.flows (id uuid PRIMARY KEY, name text NOT NULL DEFAULT '')`,
		`CREATE TABLE ` + schema + `.agent_run_records (id uuid PRIMARY KEY, agent_id uuid, user_id uuid, session_id uuid,
			run_type text, status text, err_msg text, duration_ms bigint, started_at timestamptz, finished_at timestamptz)`,
		`CREATE TABLE ` + schema + `.flow_run_records (id uuid PRIMARY KEY, flow_id uuid, user_id uuid, session_id uuid,
			run_type text, status text, err_msg text, duration_ms bigint, started_at timestamptz, finished_at timestamptz,
			flow_version int)`,
		`CREATE TABLE ` + schema + `.flow_node_records (id uuid PRIMARY KEY, run_id uuid, node_id text, node_type text,
			process_id text, status text, input_vars jsonb, input_vars_truncated boolean, output_vars jsonb,
			output_vars_truncated boolean, err_code text, err_msg text, start_time timestamptz, end_time timestamptz,
			duration_ms bigint)`,
		`CREATE TABLE ` + schema + `.run_trace_spans (id uuid PRIMARY KEY, run_id uuid NOT NULL, seq serial,
			kind varchar(16) NOT NULL, name varchar(128) NOT NULL DEFAULT '', call_id varchar(64) NOT NULL DEFAULT '',
			status varchar(16) NOT NULL DEFAULT 'ok', started_at timestamptz, ended_at timestamptz,
			duration_ms bigint NOT NULL DEFAULT 0, input_preview text NOT NULL DEFAULT '', output_preview text NOT NULL DEFAULT '',
			input_truncated boolean NOT NULL DEFAULT false, output_truncated boolean NOT NULL DEFAULT false,
			error_code varchar(64) NOT NULL DEFAULT '', error_msg text NOT NULL DEFAULT '', meta jsonb NOT NULL DEFAULT '{}'::jsonb,
			created_at timestamptz NOT NULL DEFAULT now())`,
		`CREATE TABLE ` + schema + `.llm_usage_records (id uuid PRIMARY KEY, schema_name varchar(32) NOT NULL,
			run_id varchar(64) NOT NULL DEFAULT '', model_name text, node_id text, source text, status text, error_code text,
			latency_ms int NOT NULL DEFAULT 0, prompt_tokens int NOT NULL DEFAULT 0, completion_tokens int NOT NULL DEFAULT 0,
			total_tokens int NOT NULL DEFAULT 0, usage_source text, cost double precision, created_at timestamptz NOT NULL DEFAULT now())`,
	}
	for _, st := range stmts {
		if _, err := conn.Exec(st); err != nil {
			conn.Close()
			t.Fatalf("setup failed at %q: %v", st[:40], err)
		}
	}
	t.Cleanup(func() {
		_, _ = conn.Exec(`DROP SCHEMA ` + schema + ` CASCADE`)
		conn.Close()
	})
	prevCfg, prevDB := config.Cfg, db.DB
	config.Cfg = &config.Config{Database: config.DatabaseConfig{PlatformSchema: schema}}
	db.DB = conn
	t.Cleanup(func() { config.Cfg, db.DB = prevCfg, prevDB })
	return conn, schema
}

func TestToolSpanAndTraceMerge(t *testing.T) {
	conn, schema := setupTraceDrill(t)
	agentID, runID, userID, sessID := uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString()
	if _, err := conn.Exec(`INSERT INTO `+schema+`.agents (id, name) VALUES ($1, 'Helper')`, agentID); err != nil {
		t.Fatal(err)
	}
	start := time.Now().UTC().Add(-2 * time.Second)
	end := start.Add(1500 * time.Millisecond)
	if _, err := conn.Exec(`INSERT INTO `+schema+`.agent_run_records
		(id, agent_id, user_id, session_id, run_type, status, err_msg, duration_ms, started_at, finished_at)
		VALUES ($1,$2,$3,$4,'agent','ok','',2000,$5,$6)`, runID, agentID, userID, sessID, start, end); err != nil {
		t.Fatal(err)
	}
	if err := InsertToolSpan(schema, runID, "call-1", "http_get", "ok", start, end,
		map[string]any{"api_key": "secret", "query": "hello"}, map[string]any{"ok": true}, "", "", map[string]any{"agent": "Helper"}); err != nil {
		t.Fatalf("insert tool span: %v", err)
	}
	created := end.Add(100 * time.Millisecond)
	if _, err := conn.Exec(`INSERT INTO `+schema+`.llm_usage_records
		(id, schema_name, run_id, model_name, node_id, source, status, error_code, latency_ms, prompt_tokens, completion_tokens, total_tokens, usage_source, cost, created_at)
		VALUES ($1,$2,$3,'deepseek-chat','','agent','error','llm.timeout',400,100,20,120,'provider',0.0012,$4)`,
		uuid.NewString(), schema, runID, created); err != nil {
		t.Fatal(err)
	}

	tr, err := LoadTrace(schema, runID)
	if err != nil || tr == nil {
		t.Fatalf("LoadTrace: tr=%v err=%v", tr, err)
	}
	if tr.Run.Kind != "agent" || tr.Run.Name != "Helper" || tr.Run.ID != runID {
		t.Fatalf("unexpected run header: %+v", tr.Run)
	}
	if tr.Run.TotalTokens != 120 || tr.Run.PromptTokens != 100 || tr.Run.CompletionTokens != 20 || tr.Run.Cost == nil {
		t.Fatalf("token/cost totals wrong: %+v", tr.Run)
	}
	if len(tr.Items) != 2 || tr.Items[0].Kind != "tool" || tr.Items[1].Kind != "llm" {
		t.Fatalf("expected tool then llm span, got %+v", tr.Items)
	}
	if tr.Items[0].InputTruncated {
		t.Fatalf("small input should not be truncated")
	}
	if strings.Contains(tr.Items[0].Input, "secret") {
		t.Fatalf("secret leaked into tool span: %s", tr.Items[0].Input)
	}
	if tr.Items[1].Status != "error" || tr.Items[1].ErrorCode != "llm.timeout" || tr.Items[1].DurationMs != 400 {
		t.Fatalf("llm span fields wrong: %+v", tr.Items[1])
	}

	if unknown, err := LoadTrace(schema, uuid.NewString()); err != nil || unknown != nil {
		t.Fatalf("unknown run should be nil,nil: tr=%v err=%v", unknown, err)
	}
}

func TestFlowTraceIncludesNodesAndLLM(t *testing.T) {
	conn, schema := setupTraceDrill(t)
	flowID, runID, nodeRowID, userID, sessID := uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString()
	if _, err := conn.Exec(`INSERT INTO `+schema+`.flows (id, name) VALUES ($1, 'Pipeline')`, flowID); err != nil {
		t.Fatal(err)
	}
	start := time.Now().UTC().Add(-5 * time.Second)
	end := start.Add(time.Second)
	if _, err := conn.Exec(`INSERT INTO `+schema+`.flow_run_records
		(id, flow_id, user_id, session_id, run_type, status, err_msg, duration_ms, started_at, finished_at, flow_version)
		VALUES ($1,$2,$3,$4,'flow','ok','',5000,$5,$6,3)`, runID, flowID, userID, sessID, start, end); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(`INSERT INTO `+schema+`.flow_node_records
		(id, run_id, node_id, node_type, process_id, status, input_vars, input_vars_truncated, output_vars, output_vars_truncated,
		 err_code, err_msg, start_time, end_time, duration_ms)
		VALUES ($1,$2,'start','start','p1','ok','{"token":"hide","n":1}'::jsonb,false,'{"out":2}'::jsonb,false,'','',$3,$4,1000)`,
		nodeRowID, runID, start, end); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(`INSERT INTO `+schema+`.llm_usage_records
		(id, schema_name, run_id, model_name, source, status, latency_ms, prompt_tokens, completion_tokens, total_tokens, created_at)
		VALUES ($1,$2,$3,'deepseek-chat','flow','ok',300,50,25,75,$4)`, uuid.NewString(), schema, runID, end); err != nil {
		t.Fatal(err)
	}
	tr, err := LoadTrace(schema, runID)
	if err != nil || tr == nil {
		t.Fatalf("LoadTrace: tr=%v err=%v", tr, err)
	}
	if tr.Run.Kind != "flow" || tr.Run.Version != 3 || tr.Run.Name != "Pipeline" {
		t.Fatalf("unexpected flow run: %+v", tr.Run)
	}
	if len(tr.Items) != 2 || tr.Items[0].Kind != "node" || tr.Items[1].Kind != "llm" {
		t.Fatalf("unexpected items: %+v", tr.Items)
	}
	if strings.Contains(tr.Items[0].Input, "hide") {
		t.Fatalf("node input token leaked: %s", tr.Items[0].Input)
	}
	if tr.Run.TotalTokens != 75 {
		t.Fatalf("flow tokens missing: %+v", tr.Run)
	}
}
