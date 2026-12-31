package tools

import (
	"strings"

	"flame/nexus/shared/tenantpolicy"
)

// TenantPolicyOf reports which tenant policy switch governs a built-in tool (keys in shared/tenantpolicy), or "" when
// the tenant has no say over it (reads, authoring, execution).
//
// The mapping is derived from the name, not declared per tool, because the five switches are *classes of action* and the
// tool names already spell the class out: <verb>_<entity>_version and <verb>_<entity>_endpoint, one family per entity.
// A second table would have to be kept in step with four version files and one endpoint file on every new entity, and a
// forgotten row is silent - the tool would simply stop being reported as blocked.
//
// It is used for **explanation only**: the switch itself is enforced where the write happens (requirePublish /
// requireVersionWrite / requireEndpointWrite / requireEndpointExpose and the global-variable gate), so a tool missing here
// still refuses at call time - it just vanishes from the resolved set without a `policy_off` note to the model.
// Keep it in step with those call sites: a tool that checks a switch must resolve to that switch here.
func TenantPolicyOf(name string) string {
	switch {
	case name == "update_global_var":
		// Tenant-wide, immediate: the only write of the global-variable surface (list / read are pure reads).
		return tenantpolicy.AgentsWriteGlobalVars

	case strings.HasSuffix(name, "_version"):
		// release / rollback / unrelease move the production pointer; apply overwrites the draft and delete drops a
		// history row - see docs/terminology.md and flow_versions.go.
		switch {
		case strings.HasPrefix(name, "release_"), strings.HasPrefix(name, "rollback_"), strings.HasPrefix(name, "unrelease_"):
			return tenantpolicy.AgentsPublishVersions
		case strings.HasPrefix(name, "apply_"), strings.HasPrefix(name, "delete_"):
			return tenantpolicy.AgentsWriteVersions
		}

	case name == "create_mcp_connection" || name == "create_rpc_connection":
		return tenantpolicy.AgentsManageConnections

	case strings.HasSuffix(name, "_endpoint"):
		// create / delete build the slot (unexposed until someone says otherwise); expose / retract decide whether an
		// outside caller can reach the tenant. Retract shares the expose key so an agent can always undo its own exposure.
		switch {
		case strings.HasPrefix(name, "create_"), strings.HasPrefix(name, "delete_"):
			return tenantpolicy.AgentsWriteEndpoints
		case strings.HasPrefix(name, "expose_"), strings.HasPrefix(name, "retract_"):
			return tenantpolicy.AgentsExposeEndpoints
		}
	}
	return ""
}
