package flows

import (
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"flame/nexus/service/agent/tools"
	"flame/nexus/shared/auth"
	"flame/nexus/shared/repository/flows"
	"flame/tools/xhttp"
	"flame/tools/xsql"

	"github.com/gin-gonic/gin"
)

// ListFlowVersions lists the version history (newest first, no diagram).
//
// GET /admin/flows/:id/versions
func ListFlowVersions(c *gin.Context) {
	raw, exists := c.Get("authInfo")
	if !exists {
		xhttp.ErrCode(c, "common.internal", nil, "Authentication info not found", "")
		return
	}
	ai := raw.(*auth.AuthInfo)

	list, err := repo.ListFlowVersions(ai, c.Param("id"))
	if err != nil {
		xhttp.ErrCode(c, "common.internal", nil, err.Error(), "")
		return
	}
	xhttp.OkJSON(c, "Success", gin.H{"versions": list}, "")
}

// GetFlowVersion returns one frozen version's definition for the console's read-only preview.
//
// GET /admin/flows/:id/versions/:version
//
// The diagram body is included as-is: for a workflow the graph **is** the definition, so a preview without it could not
// answer "what did this version look like" - the console renders it with the canvas in read-only mode (no drag, no edit,
// no save). The rest of the payload is the definition summary (name, description, limits, variables, entry arguments).
// Reading never touches the draft or the pointer; that is the whole point of this route.
func GetFlowVersion(c *gin.Context) {
	raw, exists := c.Get("authInfo")
	if !exists {
		xhttp.ErrCode(c, "common.internal", nil, "Authentication info not found", "")
		return
	}
	ai := raw.(*auth.AuthInfo)

	target, err := strconv.Atoi(c.Param("version"))
	if err != nil || target <= 0 {
		xhttp.ErrCode(c, "common.invalid_params", nil, "invalid version", "")
		return
	}

	def, err := repo.GetFlowVersionDefinition(ai, c.Param("id"), target)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			xhttp.ErrCode(c, "version.not_found", nil, "version not found", "")
			return
		}
		xhttp.ErrCode(c, "common.internal", nil, err.Error(), "")
		return
	}

	flowVars, err := versionJSON(def.FlowVars, "{}")
	if err != nil {
		xhttp.ErrCode(c, "common.internal", nil, err.Error(), "")
		return
	}
	// Projected the same way the editor projects the draft: names / types / has_value, never a value.
	envVars, err := versionJSON(def.EnvVars, "{}")
	if err != nil {
		xhttp.ErrCode(c, "common.internal", nil, err.Error(), "")
		return
	}
	var args any
	if !def.Arguments.IsNil() {
		rawArgs, aerr := def.Arguments.MarshalJSON()
		if aerr != nil {
			xhttp.ErrCode(c, "common.internal", nil, aerr.Error(), "")
			return
		}
		args = json.RawMessage(rawArgs)
	}
	diagram, derr := def.Diagram.MarshalJSON()
	if derr != nil {
		xhttp.ErrCode(c, "common.internal", nil, derr.Error(), "")
		return
	}

	createdAt := ""
	if t := time.Time(def.CreatedAt); !t.IsZero() {
		createdAt = t.Format(time.RFC3339)
	}
	xhttp.OkJSON(c, "Success", gin.H{
		"version":         def.Version,
		"is_current":      def.IsCurrent,
		"note":            def.Note,
		"created_by_name": string(def.CreatedByName),
		"created_at":      createdAt,
		"name":            def.Name,
		"description":     string(def.Description),
		"timeout":         int(def.Timeout),
		"max_exec_count":  int(def.MaxExecCount),
		"store_runs":      def.StoreRuns,
		"session_memory":  def.SessionMemory,
		"flow_vars":       flowVars,
		"env_vars":        tools.FlowEnvVarsProjection(envVars),
		"arguments":       args,
		"diagram":         json.RawMessage(diagram),
	}, "")
}

// versionJSON renders one frozen JSONB column as raw JSON, falling back when the version never declared it.
func versionJSON(j xsql.JSONB, fallback string) (json.RawMessage, error) {
	if j.IsNil() {
		return json.RawMessage(fallback), nil
	}
	b, err := j.MarshalJSON()
	if err != nil {
		return nil, err
	}
	return json.RawMessage(b), nil
}

// ReleaseFlowVersion freezes the working copy into a new version and makes it current.
//
// POST /admin/flows/:id/versions  body: {"note": "..."}
//
// Release is not a "go live" switch: production uses this version, so releasing switches production
// immediately; older versions stay in the history for rollback, and draft edits before a release only affect debug runs.
func ReleaseFlowVersion(c *gin.Context) {
	raw, exists := c.Get("authInfo")
	if !exists {
		xhttp.ErrCode(c, "common.internal", nil, "Authentication info not found", "")
		return
	}
	ai := raw.(*auth.AuthInfo)

	var body struct {
		Note string `json:"note"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		xhttp.ErrCode(c, "common.invalid_params", nil, "Invalid request body", "")
		return
	}

	v, err := repo.ReleaseFlowVersion(ai, c.Param("id"), strings.TrimSpace(body.Note))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			xhttp.ErrCode(c, "flow.not_found", nil, "flow instance not found", "")
			return
		}
		xhttp.ErrCode(c, "common.internal", nil, err.Error(), "")
		return
	}
	xhttp.OkJSON(c, "Success", v, "")
}

// RollbackFlowVersion points "the version in use" at this historical version (production changes immediately).
//
// POST /admin/flows/:id/versions/:version/rollback
//
// A pure pointer flip: no new version, canvas untouched. To keep editing from an old version use ApplyFlowVersion below.
func RollbackFlowVersion(c *gin.Context) {
	raw, exists := c.Get("authInfo")
	if !exists {
		xhttp.ErrCode(c, "common.internal", nil, "Authentication info not found", "")
		return
	}
	ai := raw.(*auth.AuthInfo)

	target, err := strconv.Atoi(c.Param("version"))
	if err != nil || target <= 0 {
		xhttp.ErrCode(c, "common.invalid_params", nil, "invalid version", "")
		return
	}

	v, err := repo.RollbackFlowVersion(ai, c.Param("id"), target)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			xhttp.ErrCode(c, "version.not_found", nil, "version not found", "")
			return
		}
		xhttp.ErrCode(c, "common.internal", nil, err.Error(), "")
		return
	}
	xhttp.OkJSON(c, "Success", v, "")
}

// ApplyFlowVersion loads this version into the canvas (the working copy) without releasing.
//
// POST /admin/flows/:id/versions/:version/apply
//
// Kept apart from rollback: this is "keep editing from an old version", and the current production version is unaffected;
// afterwards the working copy differs from the current version, the UI shows "modified", and nothing takes effect until the next release.
func ApplyFlowVersion(c *gin.Context) {
	raw, exists := c.Get("authInfo")
	if !exists {
		xhttp.ErrCode(c, "common.internal", nil, "Authentication info not found", "")
		return
	}
	ai := raw.(*auth.AuthInfo)

	target, err := strconv.Atoi(c.Param("version"))
	if err != nil || target <= 0 {
		xhttp.ErrCode(c, "common.invalid_params", nil, "invalid version", "")
		return
	}

	if err := repo.ApplyFlowVersionToDraft(ai, c.Param("id"), target); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			xhttp.ErrCode(c, "version.not_found", nil, "version not found", "")
			return
		}
		xhttp.ErrCode(c, "common.internal", nil, err.Error(), "")
		return
	}
	xhttp.OkJSON(c, "Success", gin.H{"version": target}, "")
}

// UnreleaseFlowVersion takes the current version off production.
//
// POST /admin/flows/:id/versions/unrelease
//
// Only is_current is cleared: the version row, the canvas and the endpoints stay as they are, so the workflow can be
// edited and released again. Production entry points then report "no released version", which is the explicit
// offline state. Deleting the workflow needs this step first (a delete must not be the thing that takes a service
// down), which is why the button sits next to delete.
func UnreleaseFlowVersion(c *gin.Context) {
	raw, exists := c.Get("authInfo")
	if !exists {
		xhttp.ErrCode(c, "common.internal", nil, "Authentication info not found", "")
		return
	}
	ai := raw.(*auth.AuthInfo)

	version, err := repo.UnreleaseFlowVersion(ai, c.Param("id"))
	if err != nil {
		switch {
		case errors.Is(err, sql.ErrNoRows):
			xhttp.ErrCode(c, "flow.not_found", nil, "flow instance not found", "")
		case errors.Is(err, repository.ErrNoReleasedVersion):
			xhttp.ErrCode(c, "version.none", nil, "nothing is released, so there is nothing to unrelease", "")
		default:
			xhttp.ErrCode(c, "common.internal", nil, err.Error(), "")
		}
		return
	}
	xhttp.OkJSON(c, "Success", gin.H{"version": version}, "")
}

// DeleteFlowVersion deletes one historical version (the current one cannot be deleted).
//
// DELETE /admin/flows/:id/versions/:version
//
// History only: production still runs the is_current version and the canvas draft is untouched.
// To delete the current one, POST .../rollback to another version first - deleting must not double as a service stop.
// The last remaining version is refused as well, released or not: the history is never emptied while the flow stays,
// and version numbers are never reused, so an emptied history would restart at v1 and hand an old number to new content.
func DeleteFlowVersion(c *gin.Context) {
	raw, exists := c.Get("authInfo")
	if !exists {
		xhttp.ErrCode(c, "common.internal", nil, "Authentication info not found", "")
		return
	}
	ai := raw.(*auth.AuthInfo)

	target, err := strconv.Atoi(c.Param("version"))
	if err != nil || target <= 0 {
		xhttp.ErrCode(c, "common.invalid_params", nil, "invalid version", "")
		return
	}

	if err := repo.DeleteFlowVersion(ai, c.Param("id"), target); err != nil {
		var lastVersion *repository.ErrLastVersion
		switch {
		case errors.Is(err, sql.ErrNoRows):
			xhttp.ErrCode(c, "version.not_found", nil, "version not found", "")
		case errors.As(err, &lastVersion):
			xhttp.ErrCode(c, "flow.last_version_undeletable", gin.H{"version": lastVersion.Version}, err.Error(), "")
		case errors.Is(err, repository.ErrCannotDeleteCurrentVersion):
			// Guidance for a human (roll back or unrelease first), not a parameter error: it keeps its own code so the
			// console can say "switch production away" instead of "something went wrong".
			xhttp.ErrCode(c, "version.in_use", nil, err.Error(), "")
		default:
			xhttp.ErrCode(c, "common.internal", nil, err.Error(), "")
		}
		return
	}
	xhttp.OkJSON(c, "Success", gin.H{"version": target}, "")
}
