package tools

import (
	"context"
	"errors"
	"fmt"
	"strings"

	sharedconn "flame/nexus/shared/connections"
	"flame/nexus/shared/redact"
	"flame/nexus/shared/tenantpolicy"
)

// ===== MCP / RPC connections — read-only group + supervisor-only admin group =====
//
// The read tools (list_connections / list_connection_tools) are an ordinary grantable group (`connection-read`), usable by any agent
// or skill without a tenant switch. The create tools are supervisor-only (category connection-admin) and gated by
// the tenant switch agents_manage_connections (default on): they reach an external URL and may store a bearer
// credential. Only streamable_http is accepted from an agent; stdio (a host child process) is never exposed through a tool.

const (
	ConnectionKindMCP = "mcp"
	ConnectionKindRPC = "rpc"

	maxConnectionToolSchemaBytes = 4096
)

// ConnectionSummary is the redacted view of one connection returned by the tools. Secrets and host-process
// configuration (auth / env / command / args / work_dir) are deliberately absent.
type ConnectionSummary struct {
	Kind        string `json:"kind"`
	ID          string `json:"id"`
	Name        string `json:"name"`
	DisplayName string `json:"display_name,omitempty"`
	Description string `json:"description,omitempty"`
	Transport   string `json:"transport"`
	IsActive    bool   `json:"is_active"`
	URL         string `json:"url,omitempty"`
	ToolCount   int    `json:"tool_count"`
	UpdatedAt   string `json:"updated_at,omitempty"`
}

// ConnectionToolInfo is one discovered tool under a connection.
type ConnectionToolInfo struct {
	Name                 string `json:"name"`
	Description          string `json:"description,omitempty"`
	InputSchema          string `json:"input_schema,omitempty"`
	InputSchemaTruncated bool   `json:"input_schema_truncated,omitempty"`
	UpdatedAt            string `json:"updated_at,omitempty"`
}

// ConnectionListResult is the result of list_connections.
type ConnectionListResult struct {
	Connections []ConnectionSummary `json:"connections"`
	Total       int                 `json:"total"`
}

// ConnectionToolsResult is the result of list_connection_tools.
type ConnectionToolsResult struct {
	Connection ConnectionSummary    `json:"connection"`
	Tools      []ConnectionToolInfo `json:"tools"`
	Refreshed  bool                 `json:"refreshed,omitempty"`
}

// CreateHTTPConnectionInput is the controlled create request: http(s) streamable_http with one optional
// credential. No token = no auth; with a token, an empty/Authorization header_name sends
// "Authorization: Bearer <token>", while a custom header_name (e.g. X-API-Key) sends the value in that header.
type CreateHTTPConnectionInput struct {
	Kind        string `json:"kind"`
	Name        string `json:"name"`
	DisplayName string `json:"display_name"`
	Description string `json:"description"`
	URL         string `json:"url"`
	Token       string `json:"token"`       // optional credential value (masked in trace/audit)
	HeaderName  string `json:"header_name"` // optional; empty/Authorization = bearer, other = raw value in this header
}

// CreateConnectionResult is returned by create_*_connection; Warning is set when the row was saved but discovery failed.
type CreateConnectionResult struct {
	Connection ConnectionSummary `json:"connection"`
	ToolCount  int               `json:"tool_count"`
	Warning    string            `json:"warning,omitempty"`
}

// ErrConnectionNotFound is returned when a connection name/id does not exist in this tenant.
var ErrConnectionNotFound = errors.New("the connection does not exist")

// ConnectionAdmin is the injected implementation (service/agent pins schema/user and repositories).
type ConnectionAdmin interface {
	ListConnections(ctx context.Context, kind, name string) ([]ConnectionSummary, error)
	ListConnectionTools(ctx context.Context, kind, connection string, refresh bool) (*ConnectionToolsResult, error)
	CreateHTTPConnection(ctx context.Context, in CreateHTTPConnectionInput) (*CreateConnectionResult, error)
}

// manageConnectionsAllowed is a seam: tests flip it instead of standing up platform.tenant_settings.
var manageConnectionsAllowed = tenantpolicy.ManageConnectionsAllowed

func requireManageConnections(c *Context) error {
	if c != nil && manageConnectionsAllowed(c.Schema) {
		return nil
	}
	return errors.New("the tenant has not allowed agents to manage MCP/RPC connections: ask the user to turn on Settings → Agent permissions → \"allow managing connections\"")
}

func normalizeConnectionKind(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "all":
		return "", nil
	case ConnectionKindMCP:
		return ConnectionKindMCP, nil
	case ConnectionKindRPC:
		return ConnectionKindRPC, nil
	default:
		return "", fmt.Errorf("kind must be mcp or rpc, got %q", raw)
	}
}

// ===== list_connections =====

type listConnectionsTool struct{}

func (t *listConnectionsTool) Meta() ToolMeta {
	return ToolMeta{
		Name:     "list_connections",
		Category: CategoryConnectionRead,
		Description: "List this tenant's MCP / RPC connections (read-only, ordinary grantable group): kind, id, name, description, transport, " +
			"whether it is active, sanitized URL, tool count and last update time. Credentials and host-process configuration " +
			"(auth / env / command / args / work_dir) are never returned. Use list_connection_tools to inspect a connection's tools.",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"kind": map[string]any{"type": "string", "enum": []any{"mcp", "rpc"}, "description": "Optional filter: mcp or rpc (omit for both)"},
				"name": map[string]any{"type": "string", "description": "Optional case-insensitive name filter"},
			},
		},
	}
}

func (t *listConnectionsTool) Execute(ctx context.Context, c *Context, args map[string]any) (any, error) {
	if c == nil || c.ConnectionAdmin == nil {
		return nil, errors.New("connection administration is not available in this context")
	}
	kind, err := normalizeConnectionKind(argString(args, "kind"))
	if err != nil {
		return nil, err
	}
	list, err := c.ConnectionAdmin.ListConnections(ctx, kind, strings.TrimSpace(argString(args, "name")))
	if err != nil {
		return nil, err
	}
	if list == nil {
		list = []ConnectionSummary{}
	}
	return &ConnectionListResult{Connections: list, Total: len(list)}, nil
}

// ===== list_connection_tools =====

type listConnectionToolsTool struct{}

func (t *listConnectionToolsTool) Meta() ToolMeta {
	return ToolMeta{
		Name:     "list_connection_tools",
		Category: CategoryConnectionRead,
		Description: "List the discovered tools of one MCP or RPC connection (read-only, ordinary grantable group): tool name, description and input_schema " +
			"(long schemas are truncated). Pass refresh=true to rediscover the tool list from the remote server first. " +
			"`connection` accepts the connection name or id. Credentials are never returned.",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"kind":       map[string]any{"type": "string", "enum": []any{"mcp", "rpc"}, "description": "Connection kind: mcp or rpc"},
				"connection": map[string]any{"type": "string", "description": "Connection name or id"},
				"refresh":    map[string]any{"type": "boolean", "description": "Rediscover tools from the remote server before listing (default false)"},
			},
			"required": []any{"kind", "connection"},
		},
	}
}

func (t *listConnectionToolsTool) Execute(ctx context.Context, c *Context, args map[string]any) (any, error) {
	if c == nil || c.ConnectionAdmin == nil {
		return nil, errors.New("connection administration is not available in this context")
	}
	kindRaw := strings.TrimSpace(argString(args, "kind"))
	kind, err := normalizeConnectionKind(kindRaw)
	if err != nil || kind == "" {
		return nil, errors.New("kind is required and must be mcp or rpc")
	}
	connection := strings.TrimSpace(argString(args, "connection"))
	if connection == "" {
		return nil, errors.New("connection is required (a connection name or id)")
	}
	res, err := c.ConnectionAdmin.ListConnectionTools(ctx, kind, connection, argBool(args, "refresh"))
	if err != nil {
		return nil, err
	}
	if res == nil {
		return nil, ErrConnectionNotFound
	}
	if res.Tools == nil {
		res.Tools = []ConnectionToolInfo{}
	}
	for i := range res.Tools {
		if strings.TrimSpace(res.Tools[i].InputSchema) == "" {
			continue
		}
		cut := false
		res.Tools[i].InputSchema, cut = redact.Truncate(res.Tools[i].InputSchema, maxConnectionToolSchemaBytes)
		if cut {
			res.Tools[i].InputSchemaTruncated = true
		}
	}
	return res, nil
}

// ===== create_mcp_connection / create_rpc_connection =====

// connectionForbiddenArgs are fields a model must not smuggle through the create tools. Only streamable_http
// URLs are supported; stdio (command/env/args/work_dir) and OAuth/arbitrary auth headers are console-only.
var connectionForbiddenArgs = []string{"command", "args", "env", "work_dir", "stdio", "auth", "oauth", "client_secret", "headers"}

// connectionLegacyAuthArgs are the old split auth fields; reject them with a pointer to the unified syntax.
var connectionLegacyAuthArgs = []string{"auth_type", "api_key", "apikey", "token_global_var", "api_key_global_var"}

func parseCreateConnectionArgs(kind string, args map[string]any) (CreateHTTPConnectionInput, error) {
	in := CreateHTTPConnectionInput{
		Kind:        kind,
		Name:        strings.TrimSpace(argString(args, "name")),
		DisplayName: strings.TrimSpace(argString(args, "display_name")),
		Description: strings.TrimSpace(argString(args, "description")),
		URL:         strings.TrimSpace(argString(args, "url")),
		Token:       strings.TrimSpace(argString(args, "token")),
		HeaderName:  strings.TrimSpace(argString(args, "header_name")),
	}
	if in.Name == "" {
		return in, errors.New("name is required")
	}
	if in.URL == "" {
		return in, errors.New("url is required")
	}
	for _, key := range connectionForbiddenArgs {
		if v, ok := args[key]; ok && v != nil {
			if s, isStr := v.(string); !isStr || strings.TrimSpace(s) != "" {
				return in, fmt.Errorf("%s is not accepted by this tool: only streamable_http URLs are supported (stdio and raw auth config are console-only)", key)
			}
		}
	}
	for _, key := range connectionLegacyAuthArgs {
		if v, ok := args[key]; ok && v != nil {
			if s, isStr := v.(string); !isStr || strings.TrimSpace(s) != "" {
				return in, fmt.Errorf("%s is no longer accepted; pass the credential as token and optionally header_name (empty/Authorization = Bearer, X-API-Key = API key header)", key)
			}
		}
	}
	if raw, ok := args["transport"]; ok && raw != nil {
		if s, isStr := raw.(string); !isStr || strings.ToLower(strings.TrimSpace(s)) != "streamable_http" {
			return in, errors.New("transport must be streamable_http; stdio is not allowed for agent-created connections")
		}
	}
	if in.Token == "" {
		if in.HeaderName != "" {
			return in, errors.New("token is required when header_name is set")
		}
		return in, nil
	}
	if in.HeaderName != "" && !strings.EqualFold(in.HeaderName, "Authorization") {
		if err := sharedconn.ValidateHeaderName(in.HeaderName); err != nil {
			return in, err
		}
	}
	return in, nil
}

type createMCPConnectionTool struct{}

func (t *createMCPConnectionTool) Meta() ToolMeta {
	return ToolMeta{
		Name:     "create_mcp_connection",
		Category: CategoryConnectionAdmin,
		Description: "Create an MCP connection over streamable_http (supervisor only). Requires the tenant switch agents_manage_connections " +
			"(Settings → Agent permissions, on by default). Stdio is not supported. Pass token as the credential; leave header_name empty (or Authorization) to send " +
			"Authorization: Bearer <token>, or set header_name (e.g. X-API-Key) to send the token directly in that header. Omit token for no auth. Credentials are masked in trace/audit. " +
			"The connection is created disabled, tools are discovered, and it is enabled only if discovery succeeds; a failure returns a warning and keeps it disabled.",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"name":         map[string]any{"type": "string", "description": "Connection identifier: ASCII letters and digits only"},
				"display_name": map[string]any{"type": "string", "description": "Display name (defaults to name)"},
				"description":  map[string]any{"type": "string", "description": "Connection description"},
				"url":          map[string]any{"type": "string", "description": "Public http/https URL of the MCP streamable_http endpoint"},
				"token":        map[string]any{"type": "string", "description": "Optional credential: bearer token (default) or API key when header_name is set"},
				"header_name":  map[string]any{"type": "string", "description": "Optional. Empty/Authorization sends Authorization: Bearer <token>; a custom header (e.g. X-API-Key) sends token directly in that header"},
			},
			"required": []any{"name", "url"},
		},
	}
}

func (t *createMCPConnectionTool) Execute(ctx context.Context, c *Context, args map[string]any) (any, error) {
	return createConnection(ctx, c, ConnectionKindMCP, args)
}

type createRPCConnectionTool struct{}

func (t *createRPCConnectionTool) Meta() ToolMeta {
	return ToolMeta{
		Name:     "create_rpc_connection",
		Category: CategoryConnectionAdmin,
		Description: "Create an RPC connection over streamable_http (supervisor only). Requires the tenant switch agents_manage_connections " +
			"(Settings → Agent permissions, on by default). Stdio is not supported. Pass token as the credential; leave header_name empty (or Authorization) to send " +
			"Authorization: Bearer <token>, or set header_name (e.g. X-API-Key) to send the token directly in that header. Omit token for no auth. Credentials are masked in trace/audit. " +
			"The connection is created disabled, tools are discovered, and it is enabled only if discovery succeeds; a failure returns a warning and keeps it disabled.",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"name":         map[string]any{"type": "string", "description": "Connection identifier: ASCII letters and digits only"},
				"display_name": map[string]any{"type": "string", "description": "Display name (defaults to name)"},
				"description":  map[string]any{"type": "string", "description": "Connection description"},
				"url":          map[string]any{"type": "string", "description": "Public http/https URL of the RPC streamable_http endpoint"},
				"token":        map[string]any{"type": "string", "description": "Optional credential: bearer token (default) or API key when header_name is set"},
				"header_name":  map[string]any{"type": "string", "description": "Optional. Empty/Authorization sends Authorization: Bearer <token>; a custom header (e.g. X-API-Key) sends token directly in that header"},
			},
			"required": []any{"name", "url"},
		},
	}
}

func (t *createRPCConnectionTool) Execute(ctx context.Context, c *Context, args map[string]any) (any, error) {
	return createConnection(ctx, c, ConnectionKindRPC, args)
}

func createConnection(ctx context.Context, c *Context, kind string, args map[string]any) (any, error) {
	if c == nil || c.ConnectionAdmin == nil {
		return nil, errors.New("connection administration is not available in this context")
	}
	if err := requireManageConnections(c); err != nil {
		return nil, err
	}
	in, err := parseCreateConnectionArgs(kind, args)
	if err != nil {
		return nil, err
	}
	return c.ConnectionAdmin.CreateHTTPConnection(ctx, in)
}

func init() {
	Register(&listConnectionsTool{})
	Register(&listConnectionToolsTool{})
	Register(&createMCPConnectionTool{})
	Register(&createRPCConnectionTool{})
}
