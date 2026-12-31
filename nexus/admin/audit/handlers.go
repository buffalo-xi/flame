// Package audit exposes the tenant-side management audit log (own schema only).
package audit

import (
	"errors"
	"strconv"
	"strings"
	"time"

	"flame/nexus/shared/audit"
	"flame/nexus/shared/auth"
	"flame/tools/xhttp"

	"github.com/gin-gonic/gin"
)

func authOf(c *gin.Context) (*auth.AuthInfo, bool) {
	v, ok := c.Get("authInfo")
	if !ok {
		xhttp.ErrCode(c, "common.internal", nil, "Authentication information not found", "")
		return nil, false
	}
	info, ok := v.(*auth.AuthInfo)
	if !ok || info == nil {
		xhttp.ErrCode(c, "common.internal", nil, "Invalid authentication information", "")
		return nil, false
	}
	return info, true
}

func parseDate(raw string, endOfDay bool) (time.Time, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return time.Time{}, true
	}
	if t, err := time.Parse("2006-01-02", s); err == nil {
		if endOfDay {
			return t.Add(24 * time.Hour), true
		}
		return t, true
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, true
	}
	return time.Time{}, false
}

func parseFilter(c *gin.Context) (audit.Filter, int, int, bool) {
	var f audit.Filter
	var ok bool
	if f.From, ok = parseDate(c.Query("from"), false); !ok {
		xhttp.ErrCode(c, "common.invalid_params", nil, "from must be YYYY-MM-DD or RFC3339", "")
		return f, 0, 0, false
	}
	if f.To, ok = parseDate(c.Query("to"), true); !ok {
		xhttp.ErrCode(c, "common.invalid_params", nil, "to must be YYYY-MM-DD or RFC3339", "")
		return f, 0, 0, false
	}
	f.Action = strings.TrimSpace(c.Query("action"))
	f.ActorID = strings.TrimSpace(c.Query("actor_id"))
	f.TargetType = strings.TrimSpace(c.Query("target_type"))
	f.TargetID = strings.TrimSpace(c.Query("target_id"))
	f.Status = strings.TrimSpace(c.Query("status"))
	limit, _ := strconv.Atoi(strings.TrimSpace(c.Query("limit")))
	offset, _ := strconv.Atoi(strings.TrimSpace(c.Query("offset")))
	return f, limit, offset, true
}

// Actors GET /admin/audit/actors - distinct actors in this tenant's audit log for the actor filter.
func Actors(c *gin.Context) {
	info, ok := authOf(c)
	if !ok {
		return
	}
	items, err := audit.Actors(info.Schema)
	if err != nil {
		xhttp.ErrCode(c, "common.internal", nil, "failed to query audit actors: "+err.Error(), "")
		return
	}
	xhttp.OkJSON(c, "Success", gin.H{"items": items}, "")
}

// List GET /admin/audit?from=&to=&action=&actor_id=&target_type=&target_id=&status=&limit=&offset=
func List(c *gin.Context) {
	info, ok := authOf(c)
	if !ok {
		return
	}
	f, limit, offset, ok := parseFilter(c)
	if !ok {
		return
	}
	f.Schema = info.Schema // tenant view is always restricted to its own schema
	rows, total, err := audit.List(f, limit, offset)
	if err != nil {
		xhttp.ErrCode(c, "common.internal", nil, "failed to query audit log: "+err.Error(), "")
		return
	}
	xhttp.OkJSON(c, "Success", gin.H{"items": rows, "total": total, "limit": limit, "offset": offset}, "")
}

// Get GET /admin/audit/:id - one audit entry including before/after snapshots.
func Get(c *gin.Context) {
	info, ok := authOf(c)
	if !ok {
		return
	}
	row, err := audit.Get(c.Param("id"), info.Schema)
	if err != nil {
		xhttp.ErrCode(c, "common.internal", nil, "failed to load audit entry: "+err.Error(), "")
		return
	}
	if row == nil {
		xhttp.ErrCode(c, "audit.not_found", nil, "audit entry not found", "")
		return
	}
	xhttp.OkJSON(c, "Success", gin.H{"entry": row}, "")
}

// Meta GET /admin/audit/meta - whether this tenant may purge its own audit rows.
func Meta(c *gin.Context) {
	info, ok := authOf(c)
	if !ok {
		return
	}
	allowed, err := audit.PurgeAllowed(info.Schema)
	if err != nil {
		xhttp.ErrCode(c, "common.internal", nil, "failed to read audit purge permission: "+err.Error(), "")
		return
	}
	xhttp.OkJSON(c, "Success", gin.H{"purge_allowed": allowed, "effective_retention_days": audit.EffectiveTenantRetentionDays(info.Schema)}, "")
}

type purgeRequest struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// PurgePreview POST /admin/audit/purge/preview body {from?, to}
func PurgePreview(c *gin.Context) {
	info, ok := authOf(c)
	if !ok {
		return
	}
	allowed, err := audit.PurgeAllowed(info.Schema)
	if err != nil {
		xhttp.ErrCode(c, "common.internal", nil, "failed to read audit purge permission: "+err.Error(), "")
		return
	}
	if !allowed {
		xhttp.ErrCode(c, "audit.purge_forbidden", nil, audit.PurgeForbiddenError.Error(), "")
		return
	}
	var req purgeRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		xhttp.ErrCode(c, "common.invalid_params", nil, "Invalid request body", "")
		return
	}
	from, to, err := audit.ParsePurgeRange(req.From, req.To, time.Now().UTC())
	if err != nil {
		xhttp.ErrCode(c, "common.invalid_params", nil, err.Error(), "")
		return
	}
	effFrom, effTo, retentionDays, clamped, rerr := audit.ResolvePurgeRange(info.Schema, from, to, time.Now().UTC())
	if rerr != nil {
		if errors.Is(rerr, audit.ErrPurgeRetentionForever) {
			xhttp.ErrCode(c, "audit.retention_forever", nil, "audit retention is set to keep forever; manual purge is disabled", "")
			return
		}
		if errors.Is(rerr, audit.ErrPurgeWithinRetention) {
			xhttp.ErrCode(c, "audit.purge_retention", gin.H{"days": retentionDays}, "the selected range is inside the retention window", "")
			return
		}
		xhttp.ErrCode(c, "common.invalid_params", nil, rerr.Error(), "")
		return
	}
	n, err := audit.PurgePreview(info.Schema, effFrom, effTo)
	if err != nil {
		xhttp.ErrCode(c, "common.internal", nil, "failed to preview audit purge: "+err.Error(), "")
		return
	}
	xhttp.OkJSON(c, "Success", gin.H{"rows": n, "effective_to": effTo.Format(time.RFC3339), "retention_days": retentionDays, "clamped": clamped}, "")
}

// Purge POST /admin/audit/purge body {from?, to}
func Purge(c *gin.Context) {
	info, ok := authOf(c)
	if !ok {
		return
	}
	allowed, err := audit.PurgeAllowed(info.Schema)
	if err != nil {
		xhttp.ErrCode(c, "common.internal", nil, "failed to read audit purge permission: "+err.Error(), "")
		return
	}
	if !allowed {
		xhttp.ErrCode(c, "audit.purge_forbidden", nil, audit.PurgeForbiddenError.Error(), "")
		return
	}
	var req purgeRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		xhttp.ErrCode(c, "common.invalid_params", nil, "Invalid request body", "")
		return
	}
	from, to, err := audit.ParsePurgeRange(req.From, req.To, time.Now().UTC())
	if err != nil {
		xhttp.ErrCode(c, "common.invalid_params", nil, err.Error(), "")
		return
	}
	effFrom, effTo, retentionDays, _, rerr := audit.ResolvePurgeRange(info.Schema, from, to, time.Now().UTC())
	if rerr != nil {
		if errors.Is(rerr, audit.ErrPurgeRetentionForever) {
			xhttp.ErrCode(c, "audit.retention_forever", nil, "audit retention is set to keep forever; manual purge is disabled", "")
			return
		}
		if errors.Is(rerr, audit.ErrPurgeWithinRetention) {
			xhttp.ErrCode(c, "audit.purge_retention", gin.H{"days": retentionDays}, "the selected range is inside the retention window", "")
			return
		}
		xhttp.ErrCode(c, "common.invalid_params", nil, rerr.Error(), "")
		return
	}
	deleted, err := audit.Purge(info.Schema, effFrom, effTo)
	if err != nil {
		xhttp.ErrCode(c, "common.internal", nil, "failed to purge audit log: "+err.Error(), "")
		return
	}
	audit.Record(c, audit.Entry{
		Action: "audit.purge", TargetType: "audit", TargetID: info.Schema, TargetName: info.Schema,
		After: map[string]any{"schema": info.Schema, "from": req.From, "to": req.To, "deleted": deleted},
	})
	xhttp.OkJSON(c, "Success", gin.H{"deleted": deleted}, "")
}
