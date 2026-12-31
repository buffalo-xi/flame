package agent

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"flame/nexus/service/agent/tools"
	"flame/nexus/service/mcp/mcpspec"
	"flame/nexus/shared/config"
	"flame/nexus/shared/db"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type connDrill struct {
	conn           *sql.DB
	platformSchema string
	tenantSchema   string
}

func setupConnectionDrill(t *testing.T) *connDrill {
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
	platformSchema := fmt.Sprintf("t_connp_%d", time.Now().UnixNano()%1_000_000)
	tenantSchema := fmt.Sprintf("t_connt_%d", (time.Now().UnixNano()/7)%1_000_000)
	exec := func(stmt string) {
		t.Helper()
		if _, err := conn.Exec(stmt); err != nil {
			t.Fatalf("setup failed: %v", err)
		}
	}
	exec(`CREATE SCHEMA ` + platformSchema)
	exec(`CREATE SCHEMA ` + tenantSchema)
	t.Cleanup(func() {
		_, _ = conn.Exec(`DROP SCHEMA ` + platformSchema + ` CASCADE`)
		_, _ = conn.Exec(`DROP SCHEMA ` + tenantSchema + ` CASCADE`)
		conn.Close()
	})
	baseDDL, err := os.ReadFile("../../platform/sql/001_platform.sql")
	if err != nil {
		t.Fatalf("read platform baseline: %v", err)
	}
	base := bytes.ReplaceAll(baseDDL, []byte("platform."), []byte(platformSchema+"."))
	base = bytes.Replace(base, []byte("CREATE SCHEMA IF NOT EXISTS platform;"), nil, 1)
	if _, err := conn.Exec(string(base)); err != nil {
		t.Fatalf("apply platform baseline: %v", err)
	}
	tx, err := conn.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(`SELECT set_config('search_path', $1, true)`, tenantSchema); err != nil {
		_ = tx.Rollback()
		t.Fatal(err)
	}
	schemaSQL, err := os.ReadFile("../../platform/provision/template/schema.sql")
	if err != nil {
		_ = tx.Rollback()
		t.Fatal(err)
	}
	if _, err := tx.Exec(string(schemaSQL)); err != nil {
		_ = tx.Rollback()
		t.Fatalf("apply template schema: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("commit template: %v", err)
	}
	prevCfg, prevDB := config.Cfg, db.DB
	config.Cfg = &config.Config{
		Database: config.DatabaseConfig{PlatformSchema: platformSchema},
		JWT:      config.JWTConfig{SecretKey: "connection-test-secret"},
	}
	db.DB = conn
	t.Cleanup(func() { config.Cfg, db.DB = prevCfg, prevDB })
	return &connDrill{conn: conn, platformSchema: platformSchema, tenantSchema: tenantSchema}
}

func newTestMCPServer(t *testing.T) string {
	t.Helper()
	srv := mcp.NewServer(&mcp.Implementation{Name: "conn-test", Version: "1"}, &mcp.ServerOptions{
		SupportedProtocolVersions: []string{mcpspec.ProtocolVersion},
	})
	srv.AddTool(&mcp.Tool{
		Name:        "echo",
		Description: "echo back",
		InputSchema: json.RawMessage(`{"type":"object","properties":{"text":{"type":"string"}}}`),
	}, func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "ok"}}}, nil
	})
	h := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return srv },
		&mcp.StreamableHTTPOptions{Stateless: true})
	ts := httptest.NewServer(h)
	t.Cleanup(ts.Close)
	return ts.URL
}

func newTestRPCServer(t *testing.T) string {
	t.Helper()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID     any    `json:"id"`
			Method string `json:"method"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if req.Method == "tools/list" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0", "id": req.ID,
				"result": map[string]any{
					"serverVersion": 1,
					"tools": []map[string]any{{
						"name": "ping", "description": "rpc ping",
						"inputSchema": map[string]any{"type": "object"},
					}},
				},
			})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{}})
	}))
	t.Cleanup(ts.Close)
	return ts.URL
}

func TestConnectionAdminCreateDiscoverListAndAudit(t *testing.T) {
	drill := setupConnectionDrill(t)
	prevValidate := validateConnectionURL
	validateConnectionURL = func(context.Context, string) error { return nil }
	t.Cleanup(func() { validateConnectionURL = prevValidate })

	admin := NewConnectionAdmin(drill.tenantSchema, uuid.NewString())
	ctx := context.Background()

	mcpURL := newTestMCPServer(t)
	res, err := admin.CreateHTTPConnection(ctx, tools.CreateHTTPConnectionInput{
		Kind: tools.ConnectionKindMCP, Name: "mcpdemo", DisplayName: "MCP Demo",
		URL: mcpURL + "?token=urlsecret", Token: "super-secret-token",
	})
	if err != nil {
		t.Fatalf("create mcp: %v", err)
	}
	if res.Warning != "" || !res.Connection.IsActive || res.ToolCount != 1 {
		t.Fatalf("unexpected create result: %+v", res)
	}
	if strings.Contains(res.Connection.URL, "urlsecret") || strings.Contains(res.Connection.URL, "super-secret-token") {
		t.Fatalf("summary leaked URL query or token: %s", res.Connection.URL)
	}
	var storedAuth string
	if err := drill.conn.QueryRow(`SELECT auth::text FROM ` + drill.tenantSchema + `.mcp_connections WHERE name='mcpdemo'`).Scan(&storedAuth); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(storedAuth, "bearer") || !strings.Contains(storedAuth, "super-secret-token") {
		t.Fatalf("stored auth wrong: %s", storedAuth)
	}
	var auditAfter string
	if err := drill.conn.QueryRow(`SELECT COALESCE(after::text,'') FROM ` + drill.platformSchema + `.audit_logs WHERE action='connection.create' AND target_name='mcpdemo'`).Scan(&auditAfter); err != nil {
		t.Fatalf("audit entry missing: %v", err)
	}
	if strings.Contains(auditAfter, "super-secret-token") || strings.Contains(auditAfter, "urlsecret") {
		t.Fatalf("audit leaked secret: %s", auditAfter)
	}

	list, err := admin.ListConnections(ctx, "", "")
	if err != nil || len(list) != 1 || list[0].ToolCount != 1 || list[0].URL != mcpURL {
		t.Fatalf("list connections: %+v err=%v", list, err)
	}
	tr, err := admin.ListConnectionTools(ctx, tools.ConnectionKindMCP, "mcpdemo", false)
	if err != nil || len(tr.Tools) != 1 || tr.Tools[0].Name != "echo" || !strings.Contains(tr.Tools[0].InputSchema, "text") {
		t.Fatalf("list tools: %+v err=%v", tr, err)
	}
	raw, _ := json.Marshal(tr)
	if strings.Contains(string(raw), "super-secret-token") {
		t.Fatalf("tools result leaked token: %s", raw)
	}

	rpcURL := newTestRPCServer(t)
	rr, err := admin.CreateHTTPConnection(ctx, tools.CreateHTTPConnectionInput{
		Kind: tools.ConnectionKindRPC, Name: "rpcdemo", URL: rpcURL,
	})
	if err != nil || rr.Warning != "" || !rr.Connection.IsActive || rr.ToolCount != 1 {
		t.Fatalf("create rpc: %+v err=%v", rr, err)
	}
	if _, err := admin.ListConnectionTools(ctx, tools.ConnectionKindRPC, "rpcdemo", false); err != nil {
		t.Fatalf("list rpc tools: %v", err)
	}

	// API-key auth stores the secret in a custom header (type=none + headers map).
	apiRes, err := admin.CreateHTTPConnection(ctx, tools.CreateHTTPConnectionInput{
		Kind: tools.ConnectionKindRPC, Name: "rpckey", URL: rpcURL,
		Token: "super-secret-token", HeaderName: "X-API-Key",
	})
	if err != nil || apiRes.Warning != "" || !apiRes.Connection.IsActive {
		t.Fatalf("create rpc with api_key: %+v err=%v", apiRes, err)
	}
	var storedKeyAuth string
	if err := drill.conn.QueryRow(`SELECT auth::text FROM ` + drill.tenantSchema + `.rpc_connections WHERE name='rpckey'`).Scan(&storedKeyAuth); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(storedKeyAuth, `"type": "api_key"`) || !strings.Contains(storedKeyAuth, "X-API-Key") || !strings.Contains(storedKeyAuth, "super-secret-token") {
		t.Fatalf("stored api_key auth wrong: %s", storedKeyAuth)
	}
	rawKeyResult, _ := json.Marshal(apiRes)
	if strings.Contains(string(rawKeyResult), "super-secret-token") {
		t.Fatalf("api_key create result leaked token: %s", rawKeyResult)
	}

	// Direct api_key value is stored in the header map without a global variable.
	directRes, err := admin.CreateHTTPConnection(ctx, tools.CreateHTTPConnectionInput{
		Kind: tools.ConnectionKindRPC, Name: "rpcdirect", URL: rpcURL,
		Token: "direct-secret-key", HeaderName: "X-Custom-Key",
	})
	if err != nil || directRes.Warning != "" || !directRes.Connection.IsActive {
		t.Fatalf("create rpc with direct api_key: %+v err=%v", directRes, err)
	}
	var directAuth string
	if err := drill.conn.QueryRow(`SELECT auth::text FROM ` + drill.tenantSchema + `.rpc_connections WHERE name='rpcdirect'`).Scan(&directAuth); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(directAuth, "X-Custom-Key") || !strings.Contains(directAuth, "direct-secret-key") {
		t.Fatalf("stored direct api_key auth wrong: %s", directAuth)
	}
	rawDirectResult, _ := json.Marshal(directRes)
	if strings.Contains(string(rawDirectResult), "direct-secret-key") {
		t.Fatalf("direct api_key result leaked key: %s", rawDirectResult)
	}

	done := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "broken", http.StatusInternalServerError)
	}))
	t.Cleanup(done.Close)
	failRes, err := admin.CreateHTTPConnection(ctx, tools.CreateHTTPConnectionInput{
		Kind: tools.ConnectionKindMCP, Name: "broken", URL: done.URL,
	})
	if err != nil {
		t.Fatalf("discovery failure should return a warning, not an error: %v", err)
	}
	if failRes.Warning == "" || failRes.Connection.IsActive {
		t.Fatalf("failed discovery must keep the connection disabled with a warning: %+v", failRes)
	}

	validateConnectionURL = prevValidate
	if _, err := admin.CreateHTTPConnection(ctx, tools.CreateHTTPConnectionInput{
		Kind: tools.ConnectionKindMCP, Name: "ssrf", URL: mcpURL,
	}); err == nil || !strings.Contains(err.Error(), "url rejected") {
		t.Fatalf("loopback URL should be rejected by SSRF guard, got %v", err)
	}
	var n int
	if err := drill.conn.QueryRow(`SELECT count(*) FROM ` + drill.platformSchema + `.audit_logs WHERE action='connection.create'`).Scan(&n); err != nil || n != 5 {
		t.Fatalf("audit count = %d err=%v, want 5", n, err)
	}
}
