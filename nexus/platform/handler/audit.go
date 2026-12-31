package handler

import (
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	platformauth "flame/nexus/platform/auth"
	tenantsrepo "flame/nexus/platform/repository/tenants"
	"flame/nexus/shared/audit"
	"flame/tools/xhttp"

	"github.com/gin-gonic/gin"
)

func parseAuditDate(raw string, endOfDay bool) (time.Time, bool) {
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

// ListAuditActors GET /platform/audit/actors?schema= - distinct actors for the platform audit filter.
func ListAuditActors(c *gin.Context) {
	items, err := audit.Actors(strings.TrimSpace(c.Query("schema")))
	if err != nil {
		xhttp.ErrCode(c, "common.internal", nil, "failed to query audit actors: "+err.Error(), "")
		return
	}
	xhttp.OkJSON(c, "Success", gin.H{"items": items}, "")
}

// ListAudit GET /platform/audit?schema=&from=&to=&action=&actor_id=&target_type=&target_id=&status=&limit=&offset=
func ListAudit(c *gin.Context) {
	var f audit.Filter
	var ok bool
	if f.From, ok = parseAuditDate(c.Query("from"), false); !ok {
		xhttp.ErrCode(c, "common.invalid_params", nil, "from must be YYYY-MM-DD or RFC3339", "")
		return
	}
	if f.To, ok = parseAuditDate(c.Query("to"), true); !ok {
		xhttp.ErrCode(c, "common.invalid_params", nil, "to must be YYYY-MM-DD or RFC3339", "")
		return
	}
	f.Schema = strings.TrimSpace(c.Query("schema"))
	f.Action = strings.TrimSpace(c.Query("action"))
	f.ActorID = strings.TrimSpace(c.Query("actor_id"))
	f.TargetType = strings.TrimSpace(c.Query("target_type"))
	f.TargetID = strings.TrimSpace(c.Query("target_id"))
	f.Status = strings.TrimSpace(c.Query("status"))
	limit, _ := strconv.Atoi(strings.TrimSpace(c.Query("limit")))
	offset, _ := strconv.Atoi(strings.TrimSpace(c.Query("offset")))
	rows, total, err := audit.List(f, limit, offset)
	if err != nil {
		xhttp.ErrCode(c, "common.internal", nil, "failed to query audit log: "+err.Error(), "")
		return
	}
	xhttp.OkJSON(c, "Success", gin.H{"items": rows, "total": total, "limit": limit, "offset": offset}, "")
}

// SetAuditTenantRetention PUT /platform/audit/tenants/:schema/retention body {retention_days: number|null}
func SetAuditTenantRetention(c *gin.Context) {
	info, ok := platformauth.FromContext(c)
	if !ok {
		xhttp.SendErrorResponse(c, 401, "unauthorized", "missing platform identity")
		return
	}
	schema := strings.TrimSpace(c.Param("schema"))
	t, err := tenantsrepo.Get(schema)
	if err != nil {
		xhttp.ErrCode(c, "common.internal", nil, "load tenant: "+err.Error(), "")
		return
	}
	if t == nil {
		xhttp.ErrCode(c, "tenant.not_found", gin.H{"name": schema}, "tenant not found", "")
		return
	}
	var req struct {
		RetentionDays json.RawMessage `json:"retention_days"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		xhttp.ErrCode(c, "common.invalid_params", nil, "Invalid request body", "")
		return
	}
	var days *int
	raw := strings.TrimSpace(string(req.RetentionDays))
	if raw != "" && raw != "null" {
		var v int
		if err := json.Unmarshal(req.RetentionDays, &v); err != nil || v < 0 || v > 36500 {
			xhttp.ErrCode(c, "common.invalid_params", nil, "retention_days must be null (follow default) or an integer between 0 and 36500", "")
			return
		}
		days = &v
	}
	before, _ := audit.TenantRetentionOverride(schema)
	if err := audit.SetTenantRetention(schema, days, info.ID); err != nil {
		xhttp.ErrCode(c, "common.internal", nil, "save tenant retention: "+err.Error(), "")
		return
	}
	audit.Record(c, audit.Entry{
		Action: "audit.retention.set", TargetType: "tenant", TargetID: schema, TargetName: t.DisplayName,
		Before: map[string]any{"retention_days": before}, After: map[string]any{"retention_days": days},
	})
	eff := audit.EffectiveTenantRetentionDays(schema)
	xhttp.OkJSON(c, "Success", gin.H{"schema": schema, "retention_days": days, "effective_retention_days": eff}, "")
}

// GetAudit GET /platform/audit/:id
func GetAudit(c *gin.Context) {
	row, err := audit.Get(c.Param("id"), "")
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

// GetAuditSettings GET /platform/audit/settings
func GetAuditSettings(c *gin.Context) {
	xhttp.OkJSON(c, "Success", gin.H{"retention_days": audit.EffectiveRetentionDays()}, "")
}

// SetAuditSettings PUT /platform/audit/settings body {retention_days} (0 = keep forever)
func SetAuditSettings(c *gin.Context) {
	info, ok := platformauth.FromContext(c)
	if !ok {
		xhttp.SendErrorResponse(c, 401, "unauthorized", "missing platform identity")
		return
	}
	var req struct {
		RetentionDays int `json:"retention_days"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		xhttp.ErrCode(c, "common.invalid_params", nil, "Invalid request body", "")
		return
	}
	if req.RetentionDays < 0 || req.RetentionDays > 36500 {
		xhttp.ErrCode(c, "common.invalid_params", nil, "retention_days must be between 0 and 36500 (0 = keep forever)", "")
		return
	}
	before := audit.EffectiveRetentionDays()
	if err := audit.SetSettings(req.RetentionDays, info.ID); err != nil {
		xhttp.ErrCode(c, "common.internal", nil, "save audit settings: "+err.Error(), "")
		return
	}
	audit.Record(c, audit.Entry{
		Action: "audit.settings.update", TargetType: "audit_settings", TargetID: "global",
		Before: map[string]any{"retention_days": before}, After: map[string]any{"retention_days": req.RetentionDays},
	})
	xhttp.OkJSON(c, "Success", gin.H{"retention_days": req.RetentionDays}, "")
}

// ListAuditPurgePermissions GET /platform/audit/purge-permissions
func ListAuditPurgePermissions(c *gin.Context) {
	items, err := audit.TenantPermissions()
	if err != nil {
		xhttp.ErrCode(c, "common.internal", nil, "failed to query audit purge permissions: "+err.Error(), "")
		return
	}
	xhttp.OkJSON(c, "Success", gin.H{"items": items}, "")
}

// SetAuditPurgePermission PUT /platform/audit/purge-permissions/:schema body {allowed}
func SetAuditPurgePermission(c *gin.Context) {
	info, ok := platformauth.FromContext(c)
	if !ok {
		xhttp.SendErrorResponse(c, 401, "unauthorized", "missing platform identity")
		return
	}
	schema := strings.TrimSpace(c.Param("schema"))
	t, err := tenantsrepo.Get(schema)
	if err != nil {
		xhttp.ErrCode(c, "common.internal", nil, "load tenant: "+err.Error(), "")
		return
	}
	if t == nil {
		xhttp.ErrCode(c, "tenant.not_found", gin.H{"name": schema}, "tenant not found", "")
		return
	}
	var req struct {
		Allowed bool `json:"allowed"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		xhttp.ErrCode(c, "common.invalid_params", nil, "Invalid request body", "")
		return
	}
	before, _ := audit.PurgeAllowed(schema)
	if err := audit.SetPurgeAllowed(schema, req.Allowed, info.ID); err != nil {
		xhttp.ErrCode(c, "common.internal", nil, "save audit purge permission: "+err.Error(), "")
		return
	}
	audit.Record(c, audit.Entry{
		Action: "audit.purge_permission.set", TargetType: "tenant", TargetID: schema, TargetName: t.DisplayName,
		Before: map[string]any{"purge_allowed": before}, After: map[string]any{"purge_allowed": req.Allowed},
	})
	xhttp.OkJSON(c, "Success", gin.H{"schema": schema, "purge_allowed": req.Allowed}, "")
}

type platformAuditPurgeRequest struct {
	Schema string `json:"schema"`
	From   string `json:"from"`
	To     string `json:"to"`
}

func parsePlatformAuditPurge(c *gin.Context) (schema string, from, to time.Time, req platformAuditPurgeRequest, ok bool) {
	if err := c.ShouldBindJSON(&req); err != nil {
		xhttp.ErrCode(c, "common.invalid_params", nil, "Invalid request body", "")
		return
	}
	schema = strings.TrimSpace(req.Schema)
	if schema != "" {
		t, err := tenantsrepo.Get(schema)
		if err != nil {
			xhttp.ErrCode(c, "common.internal", nil, "load tenant: "+err.Error(), "")
			return
		}
		if t == nil {
			xhttp.ErrCode(c, "tenant.not_found", gin.H{"name": schema}, "tenant not found", "")
			return
		}
	}
	from, to, err := audit.ParsePurgeRange(req.From, req.To, time.Now().UTC())
	if err != nil {
		xhttp.ErrCode(c, "common.invalid_params", nil, err.Error(), "")
		return
	}
	return schema, from, to, req, true
}

// PreviewAuditPurge POST /platform/audit/purge/preview body {schema?, from?, to}
func PreviewAuditPurge(c *gin.Context) {
	schema, from, to, _, ok := parsePlatformAuditPurge(c)
	if !ok {
		return
	}
	if schema == "" {
		n, err := audit.PurgePreview("", from, to)
		if err != nil {
			if errors.Is(err, audit.ErrPurgeRetentionForever) {
				xhttp.ErrCode(c, "audit.retention_forever", nil, "audit retention is set to keep forever; manual purge is disabled", "")
				return
			}
			if errors.Is(err, audit.ErrPurgeWithinRetention) {
				xhttp.ErrCode(c, "audit.purge_retention", gin.H{"days": audit.EffectiveRetentionDays()}, "the selected range is inside the retention window for every schema", "")
				return
			}
			xhttp.ErrCode(c, "common.internal", nil, "failed to preview audit purge: "+err.Error(), "")
			return
		}
		xhttp.OkJSON(c, "Success", gin.H{"rows": n, "effective_to": "", "retention_days": 0, "clamped": false}, "")
		return
	}
	effFrom, effTo, retentionDays, clamped, rerr := audit.ResolvePurgeRange(schema, from, to, time.Now().UTC())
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
	n, err := audit.PurgePreview(schema, effFrom, effTo)
	if err != nil {
		xhttp.ErrCode(c, "common.internal", nil, "failed to preview audit purge: "+err.Error(), "")
		return
	}
	xhttp.OkJSON(c, "Success", gin.H{"rows": n, "effective_to": effTo.Format(time.RFC3339), "retention_days": retentionDays, "clamped": clamped}, "")
}

// PurgeAudit POST /platform/audit/purge body {schema?, from?, to}
func PurgeAudit(c *gin.Context) {
	schema, from, to, req, ok := parsePlatformAuditPurge(c)
	if !ok {
		return
	}
	var deleted int64
	var err error
	if schema == "" {
		deleted, err = audit.Purge("", from, to)
		if err != nil {
			if errors.Is(err, audit.ErrPurgeRetentionForever) {
				xhttp.ErrCode(c, "audit.retention_forever", nil, "audit retention is set to keep forever; manual purge is disabled", "")
				return
			}
			if errors.Is(err, audit.ErrPurgeWithinRetention) {
				xhttp.ErrCode(c, "audit.purge_retention", gin.H{"days": audit.EffectiveRetentionDays()}, "the selected range is inside the retention window for every schema", "")
				return
			}
			xhttp.ErrCode(c, "common.internal", nil, "failed to purge audit log: "+err.Error(), "")
			return
		}
	} else {
		effFrom, effTo, retentionDays, _, rerr := audit.ResolvePurgeRange(schema, from, to, time.Now().UTC())
		if rerr != nil {
			if errors.Is(rerr, audit.ErrPurgeWithinRetention) {
				xhttp.ErrCode(c, "audit.purge_retention", gin.H{"days": retentionDays}, "the selected range is inside the retention window", "")
				return
			}
			xhttp.ErrCode(c, "common.invalid_params", nil, rerr.Error(), "")
			return
		}
		deleted, err = audit.Purge(schema, effFrom, effTo)
		if err != nil {
			xhttp.ErrCode(c, "common.internal", nil, "failed to purge audit log: "+err.Error(), "")
			return
		}
	}
	target := schema
	if target == "" {
		target = "all"
	}
	audit.Record(c, audit.Entry{
		Action: "audit.purge", TargetType: "audit", TargetID: target, TargetName: target,
		After: map[string]any{"schema": schema, "from": req.From, "to": req.To, "deleted": deleted},
	})
	xhttp.OkJSON(c, "Success", gin.H{"deleted": deleted}, "")
}
