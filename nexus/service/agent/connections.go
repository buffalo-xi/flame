package agent

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"flame/nexus/service/agent/tools"
	mcpclient "flame/nexus/service/mcp/client"
	rpcclient "flame/nexus/service/rpc/client"
	"flame/nexus/shared/audit"
	"flame/nexus/shared/auth"
	sharedconn "flame/nexus/shared/connections"
	"flame/nexus/shared/models"
	"flame/nexus/shared/netguard"
	mcprepo "flame/nexus/shared/repository/mcpconnections"
	rpcrepo "flame/nexus/shared/repository/rpcconnections"
	"flame/tools/xsql"

	"github.com/google/uuid"
)

// connectionAdmin implements tools.ConnectionAdmin for one tenant and user. It reuses the admin repositories,
// the shared validation rules and the MCP/RPC tool discovery clients.
type connectionAdmin struct {
	schema  string
	userID  string
	mcpRepo mcprepo.Repository
	rpcRepo rpcrepo.Repository
}

var _ tools.ConnectionAdmin = (*connectionAdmin)(nil)

// NewConnectionAdmin builds the manager injected into tools.Context.
func NewConnectionAdmin(schema, userID string) tools.ConnectionAdmin {
	return &connectionAdmin{
		schema:  schema,
		userID:  userID,
		mcpRepo: mcprepo.NewRepository(),
		rpcRepo: rpcrepo.NewRepository(),
	}
}

func (m *connectionAdmin) auth() *auth.AuthInfo {
	return &auth.AuthInfo{ID: m.userID, Schema: m.schema}
}

// validateConnectionURL is a seam: tests inject a validator that allows httptest's loopback server.
var validateConnectionURL = netguard.ValidateOutboundURL

const connectionListPageSize = 100

func (m *connectionAdmin) ListConnections(ctx context.Context, kind, name string) ([]tools.ConnectionSummary, error) {
	out := make([]tools.ConnectionSummary, 0)
	switch kind {
	case tools.ConnectionKindMCP, "":
		list, total, err := m.listAllMCP(connListFilterName(name))
		if err != nil {
			return nil, err
		}
		for i := range list {
			s, err := m.mcpSummary(ctx, &list[i])
			if err != nil {
				return nil, err
			}
			out = append(out, s)
		}
		_ = total
		if kind == tools.ConnectionKindMCP {
			return out, nil
		}
	case tools.ConnectionKindRPC:
	default:
		return nil, fmt.Errorf("kind must be mcp or rpc, got %q", kind)
	}
	list, _, err := m.listAllRPC(name)
	if err != nil {
		return nil, err
	}
	for i := range list {
		s, err := m.rpcSummary(&list[i])
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, nil
}

// connListFilterName exists so the filter is passed in one place.
func connListFilterName(name string) string { return strings.TrimSpace(name) }

func (m *connectionAdmin) listAllMCP(name string) ([]models.McpConnection, int, error) {
	var all []models.McpConnection
	total := 0
	for page := 1; page <= 50; page++ {
		list, n, err := m.mcpRepo.List(m.auth(), &mcprepo.ListMcpConnectionsRequest{Name: name, Page: page, Limit: connectionListPageSize})
		if err != nil {
			return nil, 0, err
		}
		total = n
		all = append(all, list...)
		if len(list) < connectionListPageSize || len(all) >= n {
			break
		}
	}
	return all, total, nil
}

func (m *connectionAdmin) listAllRPC(name string) ([]models.RpcConnection, int, error) {
	var all []models.RpcConnection
	total := 0
	for page := 1; page <= 50; page++ {
		list, n, err := m.rpcRepo.List(m.auth(), &rpcrepo.ListRpcConnectionsRequest{Name: name, Page: page, Limit: connectionListPageSize})
		if err != nil {
			return nil, 0, err
		}
		total = n
		all = append(all, list...)
		if len(list) < connectionListPageSize || len(all) >= n {
			break
		}
	}
	return all, total, nil
}

func (m *connectionAdmin) ListConnectionTools(ctx context.Context, kind, connection string, refresh bool) (*tools.ConnectionToolsResult, error) {
	connection = strings.TrimSpace(connection)
	if connection == "" {
		return nil, errors.New("connection is required")
	}
	switch kind {
	case tools.ConnectionKindMCP:
		conn, err := m.findMCP(connection)
		if err != nil {
			return nil, err
		}
		if refresh {
			rctx, cancel := context.WithTimeout(ctx, 30*time.Second)
			err = mcpclient.RefreshToolsWithRepo(rctx, m.auth(), conn, m.mcpRepo)
			cancel()
			if err != nil {
				return nil, fmt.Errorf("tool discovery failed: %w", err)
			}
		}
		rows, err := m.mcpRepo.ListTools(m.auth(), conn.ID)
		if err != nil {
			return nil, err
		}
		infos := make([]tools.ConnectionToolInfo, 0, len(rows))
		for i := range rows {
			infos = append(infos, tools.ConnectionToolInfo{
				Name:        rows[i].Name,
				Description: rows[i].Description,
				InputSchema: schemaString(rows[i].InputSchema),
				UpdatedAt:   rows[i].UpdatedAt.String(),
			})
		}
		sum := mcpSummaryFromTools(conn, len(rows), latestToolTime(len(rows), func(i int) xsql.Time { return rows[i].UpdatedAt }, conn.UpdatedAt))
		return &tools.ConnectionToolsResult{Connection: sum, Tools: infos, Refreshed: refresh}, nil

	case tools.ConnectionKindRPC:
		conn, err := m.findRPC(connection)
		if err != nil {
			return nil, err
		}
		if refresh {
			rctx, cancel := context.WithTimeout(ctx, 30*time.Second)
			err = rpcclient.RefreshToolsWithRepo(rctx, m.auth(), conn, m.rpcRepo)
			cancel()
			if err != nil {
				return nil, fmt.Errorf("tool discovery failed: %w", err)
			}
		}
		rows, err := m.rpcRepo.ListTools(m.auth(), conn.ID)
		if err != nil {
			return nil, err
		}
		infos := make([]tools.ConnectionToolInfo, 0, len(rows))
		for i := range rows {
			infos = append(infos, tools.ConnectionToolInfo{
				Name:        rows[i].Name,
				Description: rows[i].Description,
				InputSchema: schemaString(rows[i].InputSchema),
				UpdatedAt:   rows[i].UpdatedAt.String(),
			})
		}
		sum := rpcSummaryFromTools(conn, len(rows), latestToolTime(len(rows), func(i int) xsql.Time { return rows[i].UpdatedAt }, conn.UpdatedAt))
		return &tools.ConnectionToolsResult{Connection: sum, Tools: infos, Refreshed: refresh}, nil

	default:
		return nil, fmt.Errorf("kind must be mcp or rpc, got %q", kind)
	}
}

func (m *connectionAdmin) CreateHTTPConnection(ctx context.Context, in tools.CreateHTTPConnectionInput) (*tools.CreateConnectionResult, error) {
	kind := strings.ToLower(strings.TrimSpace(in.Kind))
	if kind != tools.ConnectionKindMCP && kind != tools.ConnectionKindRPC {
		return nil, fmt.Errorf("kind must be mcp or rpc, got %q", in.Kind)
	}
	if err := sharedconn.ValidateName(strings.TrimSpace(in.Name)); err != nil {
		return nil, err
	}
	if err := validateConnectionURL(ctx, strings.TrimSpace(in.URL)); err != nil {
		return nil, fmt.Errorf("url rejected: %w", err)
	}
	if err := sharedconn.RejectSelfLink(m.schema, kind, strings.TrimSpace(in.URL)); err != nil {
		return nil, err
	}
	token := strings.TrimSpace(in.Token)
	header := strings.TrimSpace(in.HeaderName)
	authType := "none"
	var authJSON xsql.JSONB
	if token == "" {
		if header != "" {
			return nil, errors.New("token is required when header_name is set")
		}
		authJSON = xsql.JSONB{Data: json.RawMessage(`{"type":"none"}`)}
	} else if header == "" || strings.EqualFold(header, "Authorization") {
		authType = "bearer"
		b, _ := json.Marshal(map[string]string{"type": "bearer", "token": token})
		authJSON = xsql.JSONB{Data: json.RawMessage(b)}
	} else {
		if err := sharedconn.ValidateHeaderName(header); err != nil {
			return nil, err
		}
		authType = "api_key"
		b, _ := json.Marshal(map[string]any{"type": "api_key", "headers": map[string]string{header: token}})
		authJSON = xsql.JSONB{Data: json.RawMessage(b)}
	}
	display := strings.TrimSpace(in.DisplayName)
	if display == "" {
		display = strings.TrimSpace(in.Name)
	}

	var (
		id     string
		result *tools.CreateConnectionResult
		err    error
	)
	switch kind {
	case tools.ConnectionKindMCP:
		conn := &models.McpConnection{
			Name:        strings.TrimSpace(in.Name),
			DisplayName: display,
			Description: strings.TrimSpace(in.Description),
			URL:         strings.TrimSpace(in.URL),
			Transport:   "streamable_http",
			Auth:        authJSON,
			IsActive:    false,
		}
		id, err = m.mcpRepo.Create(m.auth(), conn)
		if err != nil {
			return nil, err
		}
		created, gerr := m.mcpRepo.GetByID(m.auth(), id)
		if gerr != nil {
			return nil, gerr
		}
		result, err = m.activateAfterDiscovery(ctx, kind, created)
	default:
		conn := &models.RpcConnection{
			Name:        strings.TrimSpace(in.Name),
			DisplayName: display,
			Description: strings.TrimSpace(in.Description),
			URL:         strings.TrimSpace(in.URL),
			Transport:   "streamable_http",
			Auth:        authJSON,
			IsActive:    false,
		}
		id, err = m.rpcRepo.Create(m.auth(), conn)
		if err != nil {
			return nil, err
		}
		created, gerr := m.rpcRepo.GetByID(m.auth(), id)
		if gerr != nil {
			return nil, gerr
		}
		result, err = m.activateAfterDiscovery(ctx, kind, created)
	}
	if err != nil {
		return nil, err
	}
	m.recordCreateAudit(kind, result, authType, header)
	return result, nil
}

// activateAfterDiscovery discovers tools for a newly created disabled connection, enables it only when discovery
// succeeds, and returns a redacted summary (plus a warning when discovery failed).
func (m *connectionAdmin) activateAfterDiscovery(ctx context.Context, kind string, conn any) (*tools.CreateConnectionResult, error) {
	rctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	switch kind {
	case tools.ConnectionKindMCP:
		c := conn.(*models.McpConnection)
		derr := mcpclient.RefreshToolsWithRepo(rctx, m.auth(), c, m.mcpRepo)
		if derr != nil {
			sum := mcpSummaryFromTools(c, 0, c.UpdatedAt)
			return &tools.CreateConnectionResult{Connection: sum, ToolCount: 0,
				Warning: "connection created but tool discovery failed; it remains disabled: " + derr.Error()}, nil
		}
		if err := m.mcpRepo.UpdateIsActive(m.auth(), c.ID, true); err != nil {
			return nil, err
		}
		c.IsActive = true
		rows, _ := m.mcpRepo.ListTools(m.auth(), c.ID)
		sum := mcpSummaryFromTools(c, len(rows), latestToolTime(len(rows), func(i int) xsql.Time { return rows[i].UpdatedAt }, c.UpdatedAt))
		return &tools.CreateConnectionResult{Connection: sum, ToolCount: len(rows)}, nil
	default:
		c := conn.(*models.RpcConnection)
		derr := rpcclient.RefreshToolsWithRepo(rctx, m.auth(), c, m.rpcRepo)
		if derr != nil {
			sum := rpcSummaryFromTools(c, 0, c.UpdatedAt)
			return &tools.CreateConnectionResult{Connection: sum, ToolCount: 0,
				Warning: "connection created but tool discovery failed; it remains disabled: " + derr.Error()}, nil
		}
		if err := m.rpcRepo.UpdateIsActive(m.auth(), c.ID, true); err != nil {
			return nil, err
		}
		c.IsActive = true
		rows, _ := m.rpcRepo.ListTools(m.auth(), c.ID)
		sum := rpcSummaryFromTools(c, len(rows), latestToolTime(len(rows), func(i int) xsql.Time { return rows[i].UpdatedAt }, c.UpdatedAt))
		return &tools.CreateConnectionResult{Connection: sum, ToolCount: len(rows)}, nil
	}
}

func (m *connectionAdmin) recordCreateAudit(kind string, res *tools.CreateConnectionResult, authType, headerName string) {
	if res == nil {
		return
	}
	after := map[string]any{
		"kind": kind, "id": res.Connection.ID, "name": res.Connection.Name,
		"transport": res.Connection.Transport, "url": res.Connection.URL,
		"is_active": res.Connection.IsActive, "tool_count": res.ToolCount, "auth_type": authType,
	}
	if authType == "api_key" {
		after["header_name"] = headerName
	}
	if res.Warning != "" {
		after["warning"] = res.Warning
	}
	entry := &audit.Entry{
		Schema: m.schema, ActorKind: audit.ActorTenant, ActorID: m.userID,
		Action: "connection.create", TargetType: "connection", TargetID: res.Connection.ID,
		TargetName: res.Connection.Name, Status: "ok", After: after,
	}
	if err := audit.Insert(entry); err != nil {
		log.Printf("[connection] failed to write audit entry for %s: %v", res.Connection.Name, err)
	}
}

func (m *connectionAdmin) findMCP(connection string) (*models.McpConnection, error) {
	if _, err := uuid.Parse(connection); err == nil {
		conn, gerr := m.mcpRepo.GetByID(m.auth(), connection)
		if gerr == nil && conn != nil {
			return conn, nil
		}
		if gerr != nil && !errors.Is(gerr, sql.ErrNoRows) {
			return nil, gerr
		}
	}
	list, _, err := m.mcpRepo.List(m.auth(), &mcprepo.ListMcpConnectionsRequest{Name: connection, Page: 1, Limit: 100})
	if err != nil {
		return nil, err
	}
	for i := range list {
		if strings.EqualFold(list[i].Name, connection) || list[i].ID == connection {
			return &list[i], nil
		}
	}
	return nil, fmt.Errorf("%w: mcp connection %q", tools.ErrConnectionNotFound, connection)
}

func (m *connectionAdmin) findRPC(connection string) (*models.RpcConnection, error) {
	if _, err := uuid.Parse(connection); err == nil {
		conn, gerr := m.rpcRepo.GetByID(m.auth(), connection)
		if gerr == nil && conn != nil {
			return conn, nil
		}
		if gerr != nil && !errors.Is(gerr, sql.ErrNoRows) {
			return nil, gerr
		}
	}
	list, _, err := m.rpcRepo.List(m.auth(), &rpcrepo.ListRpcConnectionsRequest{Name: connection, Page: 1, Limit: 100})
	if err != nil {
		return nil, err
	}
	for i := range list {
		if strings.EqualFold(list[i].Name, connection) || list[i].ID == connection {
			return &list[i], nil
		}
	}
	return nil, fmt.Errorf("%w: rpc connection %q", tools.ErrConnectionNotFound, connection)
}

func (m *connectionAdmin) mcpSummary(_ context.Context, c *models.McpConnection) (tools.ConnectionSummary, error) {
	rows, err := m.mcpRepo.ListTools(m.auth(), c.ID)
	if err != nil {
		return tools.ConnectionSummary{}, err
	}
	return mcpSummaryFromTools(c, len(rows), latestToolTime(len(rows), func(i int) xsql.Time { return rows[i].UpdatedAt }, c.UpdatedAt)), nil
}

func (m *connectionAdmin) rpcSummary(c *models.RpcConnection) (tools.ConnectionSummary, error) {
	rows, err := m.rpcRepo.ListTools(m.auth(), c.ID)
	if err != nil {
		return tools.ConnectionSummary{}, err
	}
	return rpcSummaryFromTools(c, len(rows), latestToolTime(len(rows), func(i int) xsql.Time { return rows[i].UpdatedAt }, c.UpdatedAt)), nil
}

func mcpSummaryFromTools(c *models.McpConnection, count int, updated xsql.Time) tools.ConnectionSummary {
	return tools.ConnectionSummary{
		Kind: tools.ConnectionKindMCP, ID: c.ID, Name: c.Name, DisplayName: c.DisplayName,
		Description: c.Description, Transport: c.Transport, IsActive: c.IsActive,
		URL: netguard.SanitizeURL(c.URL), ToolCount: count, UpdatedAt: updated.String(),
	}
}

func rpcSummaryFromTools(c *models.RpcConnection, count int, updated xsql.Time) tools.ConnectionSummary {
	return tools.ConnectionSummary{
		Kind: tools.ConnectionKindRPC, ID: c.ID, Name: c.Name, DisplayName: c.DisplayName,
		Description: c.Description, Transport: c.Transport, IsActive: c.IsActive,
		URL: netguard.SanitizeURL(c.URL), ToolCount: count, UpdatedAt: updated.String(),
	}
}

func latestToolTime(n int, at func(i int) xsql.Time, fallback xsql.Time) xsql.Time {
	latest := fallback
	for i := 0; i < n; i++ {
		t := at(i)
		if time.Time(t).After(time.Time(latest)) {
			latest = t
		}
	}
	return latest
}

func schemaString(j xsql.JSONB) string {
	if j.Data == nil {
		return ""
	}
	switch v := j.Data.(type) {
	case json.RawMessage:
		return string(v)
	case []byte:
		return string(v)
	case string:
		return v
	default:
		b, err := json.Marshal(v)
		if err != nil {
			return ""
		}
		return string(b)
	}
}
