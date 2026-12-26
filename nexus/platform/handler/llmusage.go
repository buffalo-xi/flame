package handler

import (
	"errors"
	"strings"
	"time"

	platformauth "flame/nexus/platform/auth"
	tenantsrepo "flame/nexus/platform/repository/tenants"
	"flame/nexus/shared/audit"
	"flame/nexus/shared/db"
	"flame/nexus/shared/repository/llmusage"
	"flame/nexus/shared/repository/sharedassets"
	"flame/tools/xhttp"
	"flame/tools/xlog"

	"github.com/gin-gonic/gin"
)

func parseLLMDate(raw string, endOfDay bool) (time.Time, bool) {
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

// LLMUsageSummary GET /platform/llm-usage/summary?from=&to=
//
// Cross-tenant view of the LLM usage ledger (per-tenant token totals, calls, failures, cost).
func LLMUsageSummary(c *gin.Context) {
	now := time.Now().UTC()
	to := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC).Add(24 * time.Hour)
	from := to.AddDate(0, 0, -30)
	var good bool
	if v := c.Query("from"); strings.TrimSpace(v) != "" {
		from, good = parseLLMDate(v, false)
		if !good {
			xhttp.ErrCode(c, "common.invalid_params", nil, "from must be YYYY-MM-DD or RFC3339", "")
			return
		}
	}
	if v := c.Query("to"); strings.TrimSpace(v) != "" {
		to, good = parseLLMDate(v, true)
		if !good {
			xhttp.ErrCode(c, "common.invalid_params", nil, "to must be YYYY-MM-DD or RFC3339", "")
			return
		}
	}
	rows, err := llmusage.PlatformSummary(from, to)
	if err != nil {
		xhttp.ErrCode(c, "common.internal", nil, "failed to query LLM usage: "+err.Error(), "")
		return
	}
	grants, _ := llmusage.PurgeAllowedMap()
	tenants, terr := tenantsrepo.List("", "", 0, 0)
	var items []gin.H
	if terr != nil {
		// Fallback: keep the previous ledger-only behaviour rather than blanking the page.
		xlog.Error("[platform] list tenants for LLM usage summary failed, falling back to ledger rows: %v", terr)
		items = mergePlatformUsageItems(nil, rows, grants)
	} else {
		items = mergePlatformUsageItems(tenants, rows, grants)
	}
	xhttp.OkJSON(c, "Success", gin.H{"from": from, "to": to, "items": items, "total": len(items)}, "")
}

// mergePlatformUsageItems merges the ledger aggregate with the tenant registry so every non-deleted
// tenant appears (zero usage for tenants without ledger rows) and the per-tenant cleanup permission can
// be edited before the tenant's first LLM call.
//
// When tenants is empty/nil (the registry query failed, or in unit tests exercising ledger-only rows),
// the function falls back to the ledger rows as-is. Tenants with usage come first in the aggregate's
// order; zero-usage tenants follow in schema order, each flagged has_usage=false.
func mergePlatformUsageItems(tenants []tenantsrepo.Tenant, usage []llmusage.TenantUsageRow, grants map[string]bool) []gin.H {
	allowedFor := func(schema string) bool {
		if v, ok := grants[schema]; ok {
			return v
		}
		return true
	}
	ledgerOnly := len(tenants) == 0
	bySchema := make(map[string]tenantsrepo.Tenant, len(tenants))
	for _, t := range tenants {
		if t.Status == "deleted" {
			continue
		}
		bySchema[t.Schema] = t
	}
	display := func(schema string) string {
		if t, ok := bySchema[schema]; ok {
			if t.DisplayName != "" {
				return t.DisplayName
			}
			return schema
		}
		if db.DB != nil {
			return sharedassets.TenantDisplayName(schema)
		}
		return schema
	}

	items := make([]gin.H, 0, len(usage)+len(bySchema))
	seen := make(map[string]struct{}, len(usage))
	for _, r := range usage {
		if !ledgerOnly {
			if _, ok := bySchema[r.Schema]; !ok {
				continue // deleted / unregistered tenant: no permission row to manage
			}
		}
		seen[r.Schema] = struct{}{}
		items = append(items, gin.H{
			"schema":        r.Schema,
			"display_name":  display(r.Schema),
			"calls":         r.Calls,
			"error_calls":   r.ErrorCalls,
			"total_tokens":  r.TotalTokens,
			"cost":          r.Cost,
			"purge_allowed": allowedFor(r.Schema),
			"has_usage":     true,
		})
	}
	for _, t := range tenants {
		if t.Status == "deleted" {
			continue
		}
		if _, ok := seen[t.Schema]; ok {
			continue
		}
		name := t.DisplayName
		if name == "" {
			name = t.Schema
		}
		items = append(items, gin.H{
			"schema":        t.Schema,
			"display_name":  name,
			"calls":         0,
			"error_calls":   0,
			"total_tokens":  0,
			"cost":          nil,
			"purge_allowed": allowedFor(t.Schema),
			"has_usage":     false,
		})
	}
	return items
}

// GetLLMUsageSettings GET /platform/llm-usage/settings
func GetLLMUsageSettings(c *gin.Context) {
	days := llmusage.EffectiveRetentionDays(90)
	xhttp.OkJSON(c, "Success", gin.H{"raw_retention_days": days}, "")
}

// SetLLMUsageSettings PUT /platform/llm-usage/settings body {raw_retention_days}
func SetLLMUsageSettings(c *gin.Context) {
	info, ok := platformauth.FromContext(c)
	if !ok {
		xhttp.SendErrorResponse(c, 401, "unauthorized", "missing platform identity")
		return
	}
	var req struct {
		RawRetentionDays int `json:"raw_retention_days"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		xhttp.ErrCode(c, "common.invalid_params", nil, "Invalid request body", "")
		return
	}
	if req.RawRetentionDays < 1 || req.RawRetentionDays > 36500 {
		xhttp.ErrCode(c, "common.invalid_params", nil, "raw_retention_days must be an integer between 1 and 36500", "")
		return
	}
	beforeDays := llmusage.EffectiveRetentionDays(90)
	if err := llmusage.SetSettings(req.RawRetentionDays, info.ID); err != nil {
		xhttp.ErrCode(c, "common.internal", nil, "save LLM usage settings: "+err.Error(), "")
		return
	}
	audit.Record(c, audit.Entry{
		Action: "llm_usage.settings.update", TargetType: "platform", TargetID: "llm_usage_settings",
		Before: map[string]any{"raw_retention_days": beforeDays},
		After:  map[string]any{"raw_retention_days": req.RawRetentionDays},
	})
	xhttp.OkJSON(c, "Success", gin.H{"raw_retention_days": req.RawRetentionDays}, "")
}

// SetLLMUsagePurgePermission PUT /platform/llm-usage/tenants/:schema/purge body {allowed}
func SetLLMUsagePurgePermission(c *gin.Context) {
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
	beforeAllowed, _ := llmusage.PurgeAllowed(schema)
	if err := llmusage.SetPurgeAllowed(schema, req.Allowed, info.ID); err != nil {
		xhttp.ErrCode(c, "common.internal", nil, "save purge permission: "+err.Error(), "")
		return
	}
	audit.Record(c, audit.Entry{
		Action: "llm_usage.purge_permission.set", TargetType: "tenant", TargetID: schema, TargetName: schema,
		Before: map[string]any{"purge_allowed": beforeAllowed},
		After:  map[string]any{"purge_allowed": req.Allowed},
	})
	xhttp.OkJSON(c, "Success", gin.H{"schema": schema, "purge_allowed": req.Allowed}, "")
}

type platformPurgeRequest struct {
	Schema       string `json:"schema"`
	From         string `json:"from"`
	To           string `json:"to"`
	IncludeDaily bool   `json:"include_daily"`
}

func parsePlatformPurgeRange(req *platformPurgeRequest) (schema string, from, to time.Time, ok bool) {
	schema = strings.TrimSpace(req.Schema)
	if strings.TrimSpace(req.From) != "" {
		t, good := parseLLMPurgeDate(req.From)
		if !good {
			return "", time.Time{}, time.Time{}, false
		}
		from = t
	}
	t, good := parseLLMPurgeDate(req.To)
	if !good {
		return "", time.Time{}, time.Time{}, false
	}
	return schema, from, t, true
}

// parseLLMPurgeDate parses YYYY-MM-DD as an exclusive UTC midnight or an RFC3339 timestamp.
func parseLLMPurgeDate(raw string) (time.Time, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return time.Time{}, false
	}
	if t, err := time.Parse("2006-01-02", s); err == nil {
		return t, true
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, true
	}
	return time.Time{}, false
}

// LLMUsagePurgePreview POST /platform/llm-usage/purge/preview body {schema?, from?, to, include_daily}
func LLMUsagePurgePreview(c *gin.Context) {
	var req platformPurgeRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		xhttp.ErrCode(c, "common.invalid_params", nil, "Invalid request body", "")
		return
	}
	schema, from, to, ok := parsePlatformPurgeRange(&req)
	if !ok {
		xhttp.ErrCode(c, "common.invalid_params", nil, "from/to must be YYYY-MM-DD or RFC3339 (to is required)", "")
		return
	}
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
	raw, daily, days, effTo, err := llmusage.PurgePreview(schema, from, to, time.Now().UTC())
	if errors.Is(err, llmusage.ErrPurgeRangeEmpty) {
		xhttp.ErrCode(c, "llm.purge_range_invalid", gin.H{"to": to.Format("2006-01-02")},
			"no complete days before the current UTC month can be purged in this range", "")
		return
	}
	if err != nil {
		xhttp.ErrCode(c, "common.internal", nil, "preview usage purge: "+err.Error(), "")
		return
	}
	xhttp.OkJSON(c, "Success", gin.H{
		"raw_rows": raw, "daily_rows": daily, "days": days,
		"effective_to": effTo.Format("2006-01-02"),
	}, "")
}

// LLMUsagePurge POST /platform/llm-usage/purge body {schema?, from?, to, include_daily}
func LLMUsagePurge(c *gin.Context) {
	var req platformPurgeRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		xhttp.ErrCode(c, "common.invalid_params", nil, "Invalid request body", "")
		return
	}
	schema, from, to, ok := parsePlatformPurgeRange(&req)
	if !ok {
		xhttp.ErrCode(c, "common.invalid_params", nil, "from/to must be YYYY-MM-DD or RFC3339 (to is required)", "")
		return
	}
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
	res, err := llmusage.Purge(c.Request.Context(), schema, from, to, req.IncludeDaily, time.Now().UTC())
	if errors.Is(err, llmusage.ErrPurgeRangeEmpty) {
		xhttp.ErrCode(c, "llm.purge_range_invalid", gin.H{"to": to.Format("2006-01-02")},
			"no complete days before the current UTC month can be purged in this range", "")
		return
	}
	if err != nil {
		xhttp.ErrCode(c, "common.internal", nil, "purge usage records: "+err.Error(), "")
		return
	}
	audit.Record(c, audit.Entry{
		Action: "llm_usage.purge", TargetType: "llm_usage", TargetID: schema,
		After: map[string]any{
			"schema": schema, "from": req.From, "to": req.To, "include_daily": req.IncludeDaily,
			"days": res.Days, "deleted_records": res.DeletedRecords, "deleted_daily": res.DeletedDaily,
		},
	})
	xhttp.OkJSON(c, "Success", gin.H{
		"days": res.Days, "deleted_records": res.DeletedRecords, "deleted_daily": res.DeletedDaily,
		"effective_to": res.EffectiveTo.Format("2006-01-02"),
	}, "")
}
