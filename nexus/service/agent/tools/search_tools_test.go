package tools

import (
	"context"
	"strings"
	"testing"
)

// stubCatalog records what Execute forwards to the manager.
type stubCatalog struct {
	query, agentName, agentID string
}

func (s *stubCatalog) Search(_ context.Context, query, agentName, agentID string) (*ToolSearchResult, error) {
	s.query, s.agentName, s.agentID = query, agentName, agentID
	return &ToolSearchResult{Query: query}, nil
}

// Without a catalog manager injected the result must be an explicit error, not an empty result - an empty result would make the
// model believe "this tenant has nothing grantable", which misleads more than an error.
func TestSearchToolsWithoutCatalog(t *testing.T) {
	_, err := (&searchToolsTool{}).Execute(context.Background(), &Context{}, nil)
	if err == nil || !strings.Contains(err.Error(), "not available") {
		t.Fatalf("err = %v", err)
	}
}

// Without an agent argument the caller's own identity is used (including backfilling its own grant state).
func TestSearchToolsDefaultsToSelf(t *testing.T) {
	stub := &stubCatalog{}
	c := &Context{AgentName: "main", AgentID: "uuid-main", ToolCatalog: stub}

	res, err := (&searchToolsTool{}).Execute(context.Background(), c, map[string]any{"query": "fs"})
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if res == nil {
		t.Fatal("result is nil")
	}
	if stub.query != "fs" || stub.agentName != "main" || stub.agentID != "uuid-main" {
		t.Fatalf("forwarded = (%q, %q, %q)", stub.query, stub.agentName, stub.agentID)
	}
}

// search_tools is an ordinary read group; a non-supervisor may search its own catalog but not target another agent.
func TestSearchToolsIsReadOnlyAndTargetsSelf(t *testing.T) {
	tool, ok := Get("search_tools")
	if !ok {
		t.Fatal("search_tools is not registered")
	}
	if tool.Meta().Category != CategoryToolGrantRead || IsSupervisorOnlyTool("search_tools") {
		t.Fatalf("search_tools must be in ordinary read group %q", CategoryToolGrantRead)
	}
	stub := &stubCatalog{}
	c := &Context{
		AgentName: "poet", AgentID: "uuid-poet", IsSupervisor: false, ToolCatalog: stub,
		AllowedTools: map[string]bool{"search_tools": true},
	}
	if _, err := ExecuteTool(context.Background(), c, "search_tools", map[string]any{"query": "fs"}); err != nil {
		t.Fatalf("ordinary self search failed: %v", err)
	}
	if stub.agentName != "poet" {
		t.Fatalf("forwarded agent = %q, want own identity", stub.agentName)
	}
	stub.agentName = ""
	_, err := ExecuteTool(context.Background(), c, "search_tools", map[string]any{"agent": "main"})
	if err == nil || !strings.Contains(err.Error(), "supervisor") {
		t.Fatalf("targeting another agent must be supervisor-only, got %v", err)
	}
	if stub.agentName != "" {
		t.Fatalf("the manager must not be called for a refused target, got %q", stub.agentName)
	}
}
