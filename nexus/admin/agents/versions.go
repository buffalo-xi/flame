package agents

// Agent version handlers: thin wrappers over the repository's version methods.
//
// The snapshot transaction itself (freezing the draft, the private skill metadata, the production pointer) lives in
// repository/agents/versions.go, because the model tools call the same six operations - see that file for the design
// notes and the state machine. What stays here is the HTTP surface: auth, body / path parsing and the error-code
// mapping, so the console's behaviour and error codes do not change.

import (
	"context"
	"errors"
	"io"
	"strconv"

	"flame/nexus/shared/auth"
	"flame/nexus/shared/models"
	repository "flame/nexus/shared/repository/agents"
	"flame/nexus/shared/versions"
	"flame/tools/xhttp"
	"flame/tools/xsql"

	"github.com/gin-gonic/gin"
)

// agentVersionView is a list item: summary only, no file bodies.
type agentVersionView struct {
	Version       int       `json:"version"`
	Name          string    `json:"name"`
	Description   string    `json:"description"`
	IsCurrent     bool      `json:"is_current"`
	Note          string    `json:"note"`
	CreatedBy     xsql.UUID `json:"created_by"`
	CreatedByName string    `json:"created_by_name"`
	CreatedAt     xsql.Time `json:"created_at"`
	FilesCount    int       `json:"files_count"`
	TotalBytes    int64     `json:"total_bytes"`
	PrivateSkills int       `json:"private_skills"` // number of private skills in the snapshot
}

func versionView(v repository.AgentVersion) agentVersionView {
	return agentVersionView{
		Version:       v.Version,
		Name:          v.Name,
		Description:   v.Description,
		IsCurrent:     v.IsCurrent,
		Note:          v.Note,
		CreatedBy:     xsql.UUID(v.CreatedBy),
		CreatedByName: v.CreatedByName,
		CreatedAt:     xsql.Time(v.CreatedAt),
		FilesCount:    v.FilesCount,
		TotalBytes:    v.TotalBytes,
		PrivateSkills: v.PrivateSkills,
	}
}

// writeVersionError maps the repository's sentinels onto the codes the console already knows.
func writeVersionError(c *gin.Context, err error, action string) {
	var last *repository.ErrLastVersion
	switch {
	case errors.Is(err, repository.ErrAgentNotFound):
		xhttp.ErrCode(c, "agent.not_found", nil, "Agent instance not found", "")
	case errors.Is(err, repository.ErrAgentDeprecated):
		xhttp.ErrCode(c, "agent.deprecated", nil, "this agent is deprecated, cannot "+action+" (switch it back to Active first)", "")
	case errors.Is(err, repository.ErrVersionNotFound):
		xhttp.ErrCode(c, "version.not_found", nil, "version not found", "")
	case errors.As(err, &last):
		xhttp.ErrCode(c, "agent.last_version_undeletable", gin.H{"version": last.Version}, last.Error(), "")
	case errors.Is(err, versions.ErrCannotDeleteCurrentVersion):
		xhttp.ErrCode(c, "version.in_use", nil, versions.ErrCannotDeleteCurrentVersion.Error(), "")
	case errors.Is(err, versions.ErrNoReleasedVersion):
		xhttp.ErrCode(c, "version.none", nil, "nothing is released, so there is nothing to unrelease", "")
	default:
		xhttp.ErrCode(c, "common.internal", nil, err.Error(), "")
	}
}

// ListAgentVersions GET /agents/:id/versions
func ListAgentVersions(c *gin.Context) {
	info, ok := authOf(c)
	if !ok {
		return
	}
	inst, ok := mustAgent(c, info)
	if !ok {
		return
	}

	list, err := repo.ListAgentVersions(info, inst.ID)
	if err != nil {
		writeVersionError(c, err, "read the version history")
		return
	}
	out := make([]agentVersionView, 0, len(list))
	for _, v := range list {
		out = append(out, versionView(v))
	}
	xhttp.OkJSON(c, "Success", gin.H{"versions": out}, "")
}

// ReleaseAgentVersion POST /agents/:id/versions  body: {"note": "..."}
func ReleaseAgentVersion(c *gin.Context) {
	info, ok := authOf(c)
	if !ok {
		return
	}
	inst, ok := mustAgent(c, info)
	if !ok {
		return
	}
	if !inst.IsModifiable() {
		xhttp.ErrCode(c, "agent.deprecated", nil, "this agent is deprecated, cannot release a version (switch it back to Active first)", "")
		return
	}

	var body struct {
		Note string `json:"note"`
	}
	if err := c.ShouldBindJSON(&body); err != nil && !errors.Is(err, io.EOF) {
		xhttp.ErrCode(c, "common.invalid_params", nil, "Invalid request body", "")
		return
	}
	note, err := versions.NormalizeNote(body.Note)
	if err != nil {
		xhttp.ErrCode(c, "common.internal", nil, err.Error(), "")
		return
	}
	st, serr := getStorage()
	if serr != nil {
		xhttp.ErrCode(c, "common.internal", nil, "storage not ready: "+serr.Error(), "")
		return
	}

	v, err := repo.ReleaseAgentVersion(context.Background(), st, info, inst, note)
	if err != nil {
		writeVersionError(c, err, "release a version")
		return
	}
	xhttp.OkJSON(c, "Success", gin.H{"version": versionView(*v)}, "")
}

// ApplyAgentVersion POST /agents/:id/versions/:version/apply
//
// Apply = write this version's definition files back to the draft, leaving is_current alone.
func ApplyAgentVersion(c *gin.Context) {
	info, ok := authOf(c)
	if !ok {
		return
	}
	inst, ok := mustAgent(c, info)
	if !ok {
		return
	}
	if !inst.IsModifiable() {
		xhttp.ErrCode(c, "agent.deprecated", nil, "this agent is deprecated, cannot apply a version (switch it back to Active first)", "")
		return
	}
	target, perr := strconv.Atoi(c.Param("version"))
	if perr != nil || target <= 0 {
		xhttp.ErrCode(c, "common.invalid_params", nil, "invalid version", "")
		return
	}
	st, serr := getStorage()
	if serr != nil {
		xhttp.ErrCode(c, "common.internal", nil, "storage not ready: "+serr.Error(), "")
		return
	}

	warnings, err := repo.ApplyAgentVersion(context.Background(), st, info, inst, target)
	if err != nil {
		writeVersionError(c, err, "apply a version")
		return
	}
	xhttp.OkJSON(c, "Success", gin.H{"version": target, "warnings": warnings}, "")
}

// RollbackAgentVersion POST /agents/:id/versions/:version/rollback
//
// Point "the version in use" at this historical version; production changes immediately.
func RollbackAgentVersion(c *gin.Context) {
	info, ok := authOf(c)
	if !ok {
		return
	}
	inst, ok := mustAgent(c, info)
	if !ok {
		return
	}
	// Switching a version changes production behaviour, so it follows the release rule: a deprecated agent cannot do it.
	if !inst.IsModifiable() {
		xhttp.ErrCode(c, "agent.deprecated", nil, "this agent is deprecated, cannot switch versions (switch it back to Active first)", "")
		return
	}
	target, err := strconv.Atoi(c.Param("version"))
	if err != nil || target <= 0 {
		xhttp.ErrCode(c, "common.invalid_params", nil, "invalid version", "")
		return
	}

	if err := repo.RollbackAgentVersion(info, inst.ID, target); err != nil {
		writeVersionError(c, err, "switch versions")
		return
	}
	xhttp.OkJSON(c, "Success", gin.H{"version": target}, "")
}

// UnreleaseAgentVersion POST /agents/:id/versions/unrelease
//
// Clears is_current only: the version row, its directory, the draft files and the endpoints stay as they are.
func UnreleaseAgentVersion(c *gin.Context) {
	info, ok := authOf(c)
	if !ok {
		return
	}
	inst, ok := mustAgent(c, info)
	if !ok {
		return
	}

	version, err := repo.UnreleaseAgentVersion(info, inst.ID)
	if err != nil {
		writeVersionError(c, err, "unrelease a version")
		return
	}
	xhttp.OkJSON(c, "Success", gin.H{"version": version}, "")
}

// DeleteAgentVersion DELETE /agents/:id/versions/:version
func DeleteAgentVersion(c *gin.Context) {
	info, ok := authOf(c)
	if !ok {
		return
	}
	inst, ok := mustAgent(c, info)
	if !ok {
		return
	}
	if !inst.IsModifiable() {
		xhttp.ErrCode(c, "agent.deprecated", nil, "this agent is deprecated, cannot delete a version (switch it back to Active first)", "")
		return
	}
	target, perr := strconv.Atoi(c.Param("version"))
	if perr != nil || target <= 0 {
		xhttp.ErrCode(c, "common.invalid_params", nil, "invalid version", "")
		return
	}
	st, serr := getStorage()
	if serr != nil {
		xhttp.ErrCode(c, "common.internal", nil, "storage not ready: "+serr.Error(), "")
		return
	}

	if err := repo.DeleteAgentVersion(context.Background(), st, info, inst, target); err != nil {
		writeVersionError(c, err, "delete a version")
		return
	}
	xhttp.OkJSON(c, "Success", gin.H{"version": target}, "")
}

// ===== internal helpers =====

func authOf(c *gin.Context) (*auth.AuthInfo, bool) {
	v, exists := c.Get("authInfo")
	if !exists {
		xhttp.ErrCode(c, "common.internal", nil, "Authentication info not found", "")
		return nil, false
	}
	ai, ok := v.(*auth.AuthInfo)
	if !ok || ai == nil {
		xhttp.ErrCode(c, "common.internal", nil, "no tenant context in the request", "")
		return nil, false
	}
	return ai, true
}

func mustAgent(c *gin.Context, info *auth.AuthInfo) (*models.Agent, bool) {
	inst, err := repo.GetAgent(info, c.Param("id"))
	if err != nil {
		xhttp.ErrCode(c, "common.internal", nil, err.Error(), "")
		return nil, false
	}
	if inst == nil {
		xhttp.ErrCode(c, "agent.not_found", nil, "Agent not found", "")
		return nil, false
	}
	return inst, true
}
