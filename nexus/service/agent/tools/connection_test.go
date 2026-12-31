package tools

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

type stubConnectionAdmin struct {
	connections []ConnectionSummary
	tools       *ConnectionToolsResult
	lastList    struct{ kind, name string }
	lastTools   struct {
		kind, conn string
		refresh    bool
	}
	lastCreate CreateHTTPConnectionInput
	created    *CreateConnectionResult
	err        error
}

func (s *stubConnectionAdmin) ListConnections(_ context.Context, kind, name string) ([]ConnectionSummary, error) {
	s.lastList.kind, s.lastList.name = kind, name
	return s.connections, s.err
}

func (s *stubConnectionAdmin) ListConnectionTools(_ context.Context, kind, connection string, refresh bool) (*ConnectionToolsResult, error) {
	s.lastTools.kind, s.lastTools.conn, s.lastTools.refresh = kind, connection, refresh
	return s.tools, s.err
}

func (s *stubConnectionAdmin) CreateHTTPConnection(_ context.Context, in CreateHTTPConnectionInput) (*CreateConnectionResult, error) {
	s.lastCreate = in
	if s.err != nil {
		return nil, s.err
	}
	if s.created != nil {
		return s.created, nil
	}
	return &CreateConnectionResult{Connection: ConnectionSummary{
		Kind: in.Kind, Name: in.Name, DisplayName: in.DisplayName, Transport: "streamable_http", IsActive: true,
	}}, nil
}

func TestListConnectionsAndToolsAreRedacted(t *testing.T) {
	admin := &stubConnectionAdmin{
		connections: []ConnectionSummary{{
			Kind: ConnectionKindMCP, ID: "id-1", Name: "fs", DisplayName: "FS", Transport: "streamable_http",
			IsActive: true, URL: "https://example.com/mcp", ToolCount: 2,
		}},
		tools: &ConnectionToolsResult{
			Connection: ConnectionSummary{Kind: ConnectionKindMCP, ID: "id-1", Name: "fs", Transport: "streamable_http", IsActive: true},
			Tools: []ConnectionToolInfo{{
				Name: "read_file", Description: "read a file",
				InputSchema: `{"type":"object","properties":{"path":{"type":"string"}}}`,
			}, {
				Name: "big", InputSchema: `{"type":"object","description":"` + strings.Repeat("x", maxConnectionToolSchemaBytes+50) + `"}`,
			}},
		},
	}
	c := &Context{Schema: "t0", ConnectionAdmin: admin}

	out, err := (&listConnectionsTool{}).Execute(context.Background(), c, map[string]any{"kind": "MCP", "name": "fs"})
	if err != nil {
		t.Fatalf("list_connections: %v", err)
	}
	if admin.lastList.kind != ConnectionKindMCP || admin.lastList.name != "fs" {
		t.Fatalf("filters not forwarded: %+v", admin.lastList)
	}
	res := out.(*ConnectionListResult)
	if res.Total != 1 || res.Connections[0].Name != "fs" {
		t.Fatalf("unexpected list result: %+v", res)
	}
	raw, _ := json.Marshal(res)
	for _, forbidden := range []string{`"auth"`, `"token"`, `"env"`, `"command"`, `"args"`, `"work_dir"`, `"password"`} {
		if strings.Contains(string(raw), forbidden) {
			t.Errorf("list result leaks %s: %s", forbidden, raw)
		}
	}

	out, err = (&listConnectionToolsTool{}).Execute(context.Background(), c, map[string]any{"kind": "mcp", "connection": "fs", "refresh": true})
	if err != nil {
		t.Fatalf("list_connection_tools: %v", err)
	}
	if !admin.lastTools.refresh || admin.lastTools.conn != "fs" {
		t.Fatalf("refresh/connection not forwarded: %+v", admin.lastTools)
	}
	tr := out.(*ConnectionToolsResult)
	if len(tr.Tools) != 2 || tr.Tools[0].Name != "read_file" {
		t.Fatalf("unexpected tools: %+v", tr.Tools)
	}
	if !tr.Tools[1].InputSchemaTruncated {
		t.Fatal("oversized input schema was not truncated")
	}
	if len(tr.Tools[1].InputSchema) > maxConnectionToolSchemaBytes+len("…") {
		t.Fatalf("schema still too large: %d", len(tr.Tools[1].InputSchema))
	}
}

func TestListConnectionToolsValidatesArgs(t *testing.T) {
	c := &Context{Schema: "t0", ConnectionAdmin: &stubConnectionAdmin{}}
	for _, args := range []map[string]any{
		{"kind": "mcp"},
		{"connection": "fs"},
		{"kind": "other", "connection": "fs"},
		{"kind": "", "connection": "fs"},
	} {
		if _, err := (&listConnectionToolsTool{}).Execute(context.Background(), c, args); err == nil {
			t.Errorf("args %v should be rejected", args)
		}
	}
	if _, err := (&listConnectionsTool{}).Execute(context.Background(), c, map[string]any{"kind": "bad"}); err == nil {
		t.Fatal("unknown kind should be rejected")
	}
	if _, err := (&listConnectionsTool{}).Execute(context.Background(), &Context{Schema: "t0"}, nil); err == nil {
		t.Fatal("missing ConnectionAdmin should be rejected")
	}
	if _, err := (&listConnectionToolsTool{}).Execute(context.Background(), c, map[string]any{"kind": "rpc", "connection": "missing"}); err != nil {
		// stub returns nil result and nil error; tool must map nil to ErrConnectionNotFound
	} else {
		t.Fatal("nil result should map to an error")
	}
}

func TestCreateConnectionRequiresTenantSwitch(t *testing.T) {
	prev := manageConnectionsAllowed
	defer func() { manageConnectionsAllowed = prev }()
	manageConnectionsAllowed = func(string) bool { return false }
	admin := &stubConnectionAdmin{}
	c := &Context{Schema: "t0", ConnectionAdmin: admin}
	_, err := (&createMCPConnectionTool{}).Execute(context.Background(), c, map[string]any{
		"name": "fs", "url": "https://example.com/mcp",
	})
	if err == nil || !strings.Contains(err.Error(), "allow managing connections") {
		t.Fatalf("switch off should refuse with a pointer to settings, got %v", err)
	}
	if admin.lastCreate.Name != "" {
		t.Fatal("manager must not be called when the switch is off")
	}
}

func TestCreateConnectionArgsValidation(t *testing.T) {
	prev := manageConnectionsAllowed
	defer func() { manageConnectionsAllowed = prev }()
	manageConnectionsAllowed = func(string) bool { return true }
	admin := &stubConnectionAdmin{}
	c := &Context{Schema: "t0", ConnectionAdmin: admin}

	// No token = no auth; token alone = bearer (empty header_name); custom header_name = raw header value.
	if _, err := (&createMCPConnectionTool{}).Execute(context.Background(), c, map[string]any{
		"name": "noauth", "url": "https://example.com/mcp",
	}); err != nil || admin.lastCreate.Token != "" || admin.lastCreate.HeaderName != "" {
		t.Fatalf("no-token create failed: %v input=%+v", err, admin.lastCreate)
	}
	if _, err := (&createMCPConnectionTool{}).Execute(context.Background(), c, map[string]any{
		"name": "bearer", "url": "https://example.com/mcp", "token": "raw-bearer",
	}); err != nil || admin.lastCreate.Token != "raw-bearer" || admin.lastCreate.HeaderName != "" {
		t.Fatalf("token-only create failed: %v input=%+v", err, admin.lastCreate)
	}
	if _, err := (&createRPCConnectionTool{}).Execute(context.Background(), c, map[string]any{
		"name": "apikey", "url": "https://example.com/rpc", "token": "raw-key", "header_name": "X-API-Key",
	}); err != nil || admin.lastCreate.Token != "raw-key" || admin.lastCreate.HeaderName != "X-API-Key" {
		t.Fatalf("custom header create failed: %v input=%+v", err, admin.lastCreate)
	}
	// Authorization as header_name is accepted and behaves as bearer.
	if _, err := (&createRPCConnectionTool{}).Execute(context.Background(), c, map[string]any{
		"name": "authz", "url": "https://example.com/rpc", "token": "raw", "header_name": "Authorization",
	}); err != nil || !strings.EqualFold(admin.lastCreate.HeaderName, "Authorization") {
		t.Fatalf("Authorization header create failed: %v input=%+v", err, admin.lastCreate)
	}

	out, err := (&createMCPConnectionTool{}).Execute(context.Background(), c, map[string]any{
		"name": "fs", "url": "https://example.com/mcp", "token": "raw-bearer",
	})
	if err != nil {
		t.Fatalf("valid create failed: %v", err)
	}
	raw, _ := json.Marshal(out)
	for _, forbidden := range []string{`"token"`, `"auth"`, `"command"`, `"env"`, "raw-bearer"} {
		if strings.Contains(string(raw), forbidden) {
			t.Errorf("create result leaks %s: %s", forbidden, raw)
		}
	}

	bad := []map[string]any{
		{"name": "fs", "url": "https://example.com/mcp", "command": "npx foo"},
		{"name": "fs", "url": "https://example.com/mcp", "transport": "stdio"},
		{"name": "", "url": "https://example.com/mcp"},
		{"name": "fs", "url": ""},
		{"url": "https://example.com/mcp"},
		{"name": "fs", "url": "https://example.com/mcp", "header_name": "X-API-Key"},
		{"name": "fs", "url": "https://example.com/mcp", "token": "raw", "header_name": "Bad Header"},
		{"name": "fs", "url": "https://example.com/mcp", "auth_type": "bearer", "token": "raw"},
		{"name": "fs", "url": "https://example.com/mcp", "api_key": "raw"},
		{"name": "fs", "url": "https://example.com/mcp", "token_global_var": "K"},
		{"name": "fs", "url": "https://example.com/mcp", "api_key_global_var": "K"},
	}
	for _, args := range bad {
		if _, err := (&createRPCConnectionTool{}).Execute(context.Background(), c, args); err == nil {
			t.Errorf("args %v should be rejected", args)
		}
	}

	admin.err = errors.New("duplicate name")
	if _, err := (&createRPCConnectionTool{}).Execute(context.Background(), c, map[string]any{
		"name": "fs", "url": "https://example.com/rpc",
	}); err == nil {
		t.Fatal("manager error should propagate")
	}
}

func TestConnectionGroupsSplitReadAndAdmin(t *testing.T) {
	for _, name := range []string{"list_connections", "list_connection_tools"} {
		tool, ok := Get(name)
		if !ok {
			t.Fatalf("%s is not registered", name)
		}
		if tool.Meta().Category != CategoryConnectionRead {
			t.Errorf("%s category = %q, want %q", name, tool.Meta().Category, CategoryConnectionRead)
		}
		if IsSupervisorOnlyTool(name) {
			t.Errorf("%s must be an ordinary grantable read tool, not supervisor-only", name)
		}
	}
	for _, name := range []string{"create_mcp_connection", "create_rpc_connection"} {
		tool, ok := Get(name)
		if !ok {
			t.Fatalf("%s is not registered", name)
		}
		if tool.Meta().Category != CategoryConnectionAdmin {
			t.Errorf("%s category = %q, want %q", name, tool.Meta().Category, CategoryConnectionAdmin)
		}
		if !IsSupervisorOnlyTool(name) {
			t.Errorf("%s must remain supervisor-only", name)
		}
	}
}
