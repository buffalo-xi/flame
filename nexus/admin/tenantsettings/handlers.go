package tenantsettings

import (
	"flame/nexus/shared/auth"
	tenantpolicy "flame/nexus/shared/tenantpolicy"
	"flame/tools/xhttp"

	"github.com/gin-gonic/gin"
)

// ============================================================================
// Tenant policy switches (/admin/tenantsettings)
//
// A row per tenant in platform.tenant_settings, one boolean column per switch; the code default applies until the tenant
// saves one. Six switches today, grouped by blast radius:
//   agents_write_global_vars  writes to {schema}.global_vars (update_global_var)
//   agents_write_versions     draft-side versioning: apply a version into the draft, delete a historical version
//   agents_publish_versions   production-side versioning: release / rollback / unrelease
//   agents_write_endpoints    endpoint slots of an agent / flow: create one, delete one (a slot stays unexposed)
//   agents_expose_endpoints   the exposure switch: expose to callers outside the tenant, retract back
//   agents_manage_connections create MCP/RPC connections (default off; reads are always available)
//
// The switches that matter for behaviour are read by shared/tenantpolicy on the tool call itself, not here: this API only
// stores them. Reads are not cached, so turning one off takes effect on the next tool call.
// ============================================================================

// updateRequest is a partial update: only the keys sent are written. Pointers distinguish "not sent" from false.
type updateRequest struct {
	AgentsWriteGlobalVars   *bool `json:"agents_write_global_vars"`
	AgentsWriteVersions     *bool `json:"agents_write_versions"`
	AgentsPublishVersions   *bool `json:"agents_publish_versions"`
	AgentsWriteEndpoints    *bool `json:"agents_write_endpoints"`
	AgentsExposeEndpoints   *bool `json:"agents_expose_endpoints"`
	AgentsManageConnections *bool `json:"agents_manage_connections"`
}

// GetTenantSettings reports the effective policy switches, defaults filled in.
func GetTenantSettings(c *gin.Context) {
	info, ok := authInfo(c)
	if !ok {
		return
	}
	policy, err := tenantpolicy.Load(info.Schema)
	if err != nil {
		xhttp.ErrCode(c, "common.internal", nil, "failed to read tenant settings: "+err.Error(), "")
		return
	}
	xhttp.OkJSON(c, "Success", policy, "")
}

// UpdateTenantSettings stores one or more switches in one statement (unnamed columns are untouched).
func UpdateTenantSettings(c *gin.Context) {
	info, ok := authInfo(c)
	if !ok {
		return
	}
	var req updateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		xhttp.ErrCode(c, "common.invalid_params", nil, "invalid request body: "+err.Error(), "")
		return
	}
	set := map[string]bool{}
	if req.AgentsWriteGlobalVars != nil {
		set[tenantpolicy.AgentsWriteGlobalVars] = *req.AgentsWriteGlobalVars
	}
	if req.AgentsWriteVersions != nil {
		set[tenantpolicy.AgentsWriteVersions] = *req.AgentsWriteVersions
	}
	if req.AgentsPublishVersions != nil {
		set[tenantpolicy.AgentsPublishVersions] = *req.AgentsPublishVersions
	}
	if req.AgentsWriteEndpoints != nil {
		set[tenantpolicy.AgentsWriteEndpoints] = *req.AgentsWriteEndpoints
	}
	if req.AgentsExposeEndpoints != nil {
		set[tenantpolicy.AgentsExposeEndpoints] = *req.AgentsExposeEndpoints
	}
	if req.AgentsManageConnections != nil {
		set[tenantpolicy.AgentsManageConnections] = *req.AgentsManageConnections
	}
	if len(set) == 0 {
		xhttp.ErrCode(c, "common.invalid_params", nil, "nothing to update: send at least one switch", "")
		return
	}
	if err := tenantpolicy.Update(info.Schema, set, info.ID); err != nil {
		xhttp.ErrCode(c, "common.internal", nil, "failed to save tenant settings: "+err.Error(), "")
		return
	}
	policy, err := tenantpolicy.Load(info.Schema)
	if err != nil {
		xhttp.ErrCode(c, "common.internal", nil, "failed to read tenant settings: "+err.Error(), "")
		return
	}
	xhttp.OkJSON(c, "Success", policy, "")
}

// authInfo returns the signed-in tenant (injected by the admin middleware).
func authInfo(c *gin.Context) (*auth.AuthInfo, bool) {
	value, exists := c.Get("authInfo")
	if !exists {
		xhttp.ErrCode(c, "common.internal", nil, "Authentication info not found", "")
		return nil, false
	}
	info, ok := value.(*auth.AuthInfo)
	if !ok || info == nil {
		xhttp.ErrCode(c, "common.internal", nil, "Authentication information not found", "")
		return nil, false
	}
	return info, true
}
