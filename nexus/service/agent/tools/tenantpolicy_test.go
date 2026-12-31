package tools

import (
	"testing"

	"flame/nexus/shared/tenantpolicy"
)

// The mapping is what makes `policy_off` reachable: a gated tool that resolves to "" still refuses at call time, but it
// disappears from the resolved set with no note to the model - the silent-drop failure this table prevents.
//
// The list is pinned rather than derived from the rule, so a new write tool has to be added here deliberately (the
// reverse direction below then keeps a stray match from appearing on its own).
func TestTenantPolicyOfCoversEverySwitchedTool(t *testing.T) {
	want := map[string]string{
		"update_global_var": tenantpolicy.AgentsWriteGlobalVars,

		"apply_agent_version":        tenantpolicy.AgentsWriteVersions,
		"delete_agent_version":       tenantpolicy.AgentsWriteVersions,
		"apply_skill_version":        tenantpolicy.AgentsWriteVersions,
		"delete_skill_version":       tenantpolicy.AgentsWriteVersions,
		"apply_custom_tool_version":  tenantpolicy.AgentsWriteVersions,
		"delete_custom_tool_version": tenantpolicy.AgentsWriteVersions,
		"apply_flow_version":         tenantpolicy.AgentsWriteVersions,
		"delete_flow_version":        tenantpolicy.AgentsWriteVersions,

		"release_agent_version":         tenantpolicy.AgentsPublishVersions,
		"rollback_agent_version":        tenantpolicy.AgentsPublishVersions,
		"unrelease_agent_version":       tenantpolicy.AgentsPublishVersions,
		"release_skill_version":         tenantpolicy.AgentsPublishVersions,
		"rollback_skill_version":        tenantpolicy.AgentsPublishVersions,
		"unrelease_skill_version":       tenantpolicy.AgentsPublishVersions,
		"release_custom_tool_version":   tenantpolicy.AgentsPublishVersions,
		"rollback_custom_tool_version":  tenantpolicy.AgentsPublishVersions,
		"unrelease_custom_tool_version": tenantpolicy.AgentsPublishVersions,
		"release_flow_version":          tenantpolicy.AgentsPublishVersions,
		"rollback_flow_version":         tenantpolicy.AgentsPublishVersions,
		"unrelease_flow_version":        tenantpolicy.AgentsPublishVersions,

		"create_agent_endpoint": tenantpolicy.AgentsWriteEndpoints,
		"delete_agent_endpoint": tenantpolicy.AgentsWriteEndpoints,
		"create_flow_endpoint":  tenantpolicy.AgentsWriteEndpoints,
		"delete_flow_endpoint":  tenantpolicy.AgentsWriteEndpoints,

		"expose_agent_endpoint":  tenantpolicy.AgentsExposeEndpoints,
		"retract_agent_endpoint": tenantpolicy.AgentsExposeEndpoints,
		"expose_flow_endpoint":   tenantpolicy.AgentsExposeEndpoints,
		"retract_flow_endpoint":  tenantpolicy.AgentsExposeEndpoints,

		"create_mcp_connection": tenantpolicy.AgentsManageConnections,
		"create_rpc_connection": tenantpolicy.AgentsManageConnections,
	}

	for name, key := range want {
		if got := TenantPolicyOf(name); got != key {
			t.Errorf("TenantPolicyOf(%q) = %q, want %q", name, got, key)
		}
	}

	// Reverse direction: only the pinned names are gated. Reads, authoring and execution are silent on purpose - a stray
	// match would drop a tool the tenant never voted on.
	for _, tool := range List() {
		name := tool.Meta().Name
		if _, pinned := want[name]; pinned {
			continue
		}
		if got := TenantPolicyOf(name); got != "" {
			t.Errorf("TenantPolicyOf(%q) = %q, want \"\" (add it to the table above if it really is a switched write)", name, got)
		}
	}
}

// Reads next to the writes must stay ungated: the index is what the other five need to name a version / endpoint at
// all, and gating it would leave the model unable to even see what it is not allowed to change.
func TestTenantPolicyOfLeavesReadsUngated(t *testing.T) {
	registry := make(map[string]bool)
	for _, tool := range List() {
		registry[tool.Meta().Name] = true
	}
	for _, name := range []string{
		"list_flow_versions", "read_flow_version", "list_agent_versions", "read_agent_version",
		"list_skill_versions", "read_skill_version", "list_custom_tool_versions", "read_custom_tool_version",
		"list_agent_endpoints", "list_flow_endpoints",
		"list_connections", "list_connection_tools",
		"list_global_vars", "read_global_var",
		"read_agent", "read_flow", "create_flow", "delete_agent", "read_file",
	} {
		if !registry[name] {
			t.Fatalf("%q is not a registered tool: the list has to name real tools, or it asserts nothing", name)
		}
		if got := TenantPolicyOf(name); got != "" {
			t.Errorf("TenantPolicyOf(%q) = %q, want \"\" (reading / authoring has no tenant switch)", name, got)
		}
	}
}
