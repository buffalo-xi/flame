// Package llmusage exposes the tenant-side LLM usage / quota endpoints.
package llmusage

import (
	"errors"
	"strconv"
	"strings"
	"time"

	"flame/nexus/shared/auth"
	"flame/nexus/shared/quota"
	"flame/nexus/shared/repository/llmusage"
	"flame/tools/xhttp"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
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

// parseDate parses a date (YYYY-MM-DD, inclusive of the whole UTC day when used as `to`) or an
// RFC3339 timestamp. An empty value returns the zero time.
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

func parseRange(c *gin.Context) (from, to time.Time, ok bool) {
	now := time.Now().UTC()
	to = time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC).Add(24 * time.Hour)
	from = to.AddDate(0, 0, -30)
	var good bool
	if v := c.Query("from"); strings.TrimSpace(v) != "" {
		from, good = parseDate(v, false)
		if !good {
			xhttp.ErrCode(c, "common.invalid_params", nil, "from must be YYYY-MM-DD or RFC3339", "")
			return
		}
	}
	if v := c.Query("to"); strings.TrimSpace(v) != "" {
		to, good = parseDate(v, true)
		if !good {
			xhttp.ErrCode(c, "common.invalid_params", nil, "to must be YYYY-MM-DD or RFC3339", "")
			return
		}
	}
	if !to.After(from) {
		xhttp.ErrCode(c, "common.invalid_params", nil, "to must be after from", "")
		return
	}
	return from, to, true
}

func periodBounds(now time.Time) (dayStart, dayEnd, monthStart, monthEnd time.Time) {
	now = now.UTC()
	dayStart = time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	dayEnd = dayStart.AddDate(0, 0, 1)
	monthStart = time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	monthEnd = monthStart.AddDate(0, 1, 0)
	return
}

// applyUsageFilters reads the shared uuid / text filters of the summary and records endpoints.
// A uuid dimension accepts the empty string, "__none__" (IS NULL) or a valid uuid.
func applyUsageFilters(c *gin.Context, f *llmusage.SummaryFilter) bool {
	for _, fld := range []struct {
		name string
		dst  *string
	}{
		{"user_id", &f.UserID},
		{"agent_id", &f.AgentID},
		{"flow_id", &f.FlowID},
		{"model_id", &f.ModelID},
	} {
		v := strings.TrimSpace(c.Query(fld.name))
		if v == "" || v == llmusage.NoneFilter {
			*fld.dst = v
			continue
		}
		if _, err := uuid.Parse(v); err != nil {
			xhttp.ErrCode(c, "common.invalid_params", nil, fld.name+" must be a uuid or __none__", "")
			return false
		}
		*fld.dst = v
	}
	f.RunID = strings.TrimSpace(c.Query("run_id"))
	f.SessionID = strings.TrimSpace(c.Query("session_id"))
	f.Status = strings.TrimSpace(c.Query("status"))
	return true
}

// Summary GET /admin/llmusage/summary?from=&to=&group_by=user|agent|flow|model&user_id=
//
// Returns totals + the requested grouping, the tenant's effective LLM quotas, and the current
// day/month tenant consumption (for the usage bars).
func Summary(c *gin.Context) {
	info, ok := authOf(c)
	if !ok {
		return
	}
	from, to, ok := parseRange(c)
	if !ok {
		return
	}
	groupBy := strings.ToLower(strings.TrimSpace(c.Query("group_by")))
	switch groupBy {
	case "", "user", "agent", "flow", "model":
	default:
		xhttp.ErrCode(c, "common.invalid_params", nil, "group_by must be user, agent, flow or model", "")
		return
	}
	f := llmusage.SummaryFilter{
		Schema:  info.Schema,
		From:    from,
		To:      to,
		GroupBy: groupBy,
	}
	if !applyUsageFilters(c, &f) {
		return
	}
	totals, rows, err := llmusage.Summary(f)
	if err != nil {
		xhttp.ErrCode(c, "common.internal", nil, "failed to query LLM usage: "+err.Error(), "")
		return
	}
	lim := quota.Resolve(info.Schema)
	now := time.Now().UTC()
	dayStart, dayEnd, monthStart, monthEnd := periodBounds(now)
	dayUsed, _ := llmusage.SumTokens(info.Schema, "", dayStart, dayEnd)
	purgeAllowed, perr := llmusage.PurgeAllowed(info.Schema)
	if perr != nil {
		purgeAllowed = false // fail-closed read: hide the cleanup entry
	}
	monthUsed, _ := llmusage.SumTokens(info.Schema, "", monthStart, monthEnd)

	items := make([]gin.H, 0, len(rows))
	for _, r := range rows {
		items = append(items, gin.H{
			"key": r.Key, "name": r.Name,
			"calls": r.Calls, "error_calls": r.ErrorCalls,
			"prompt_tokens": r.PromptTokens, "completion_tokens": r.CompletionTokens,
			"total_tokens": r.TotalTokens, "cost": r.Cost,
		})
	}
	xhttp.OkJSON(c, "Success", gin.H{
		"from": from, "to": to,
		"totals": gin.H{
			"calls": totals.Calls, "error_calls": totals.ErrorCalls,
			"prompt_tokens": totals.PromptTokens, "completion_tokens": totals.CompletionTokens,
			"total_tokens": totals.TotalTokens, "cost": totals.Cost,
		},
		"items": items,
		"quota": gin.H{
			"daily_tokens":   lim.MaxLLMTokensDaily,
			"monthly_tokens": lim.MaxLLMTokensMonthly,
			"rpm":            lim.MaxLLMRPM,
		},
		"usage": gin.H{
			"daily_tokens":   dayUsed,
			"monthly_tokens": monthUsed,
		},
		"purge_allowed": purgeAllowed,
	}, "")
}

// Records GET /admin/llmusage/records?from=&to=&user_id=&status=&limit=&offset=
func Records(c *gin.Context) {
	info, ok := authOf(c)
	if !ok {
		return
	}
	from, to, ok := parseRange(c)
	if !ok {
		return
	}
	limit, _ := strconv.Atoi(strings.TrimSpace(c.Query("limit")))
	offset, _ := strconv.Atoi(strings.TrimSpace(c.Query("offset")))
	f := llmusage.SummaryFilter{
		Schema: info.Schema, From: from, To: to,
	}
	if !applyUsageFilters(c, &f) {
		return
	}
	rows, total, err := llmusage.Records(f, limit, offset)
	if err != nil {
		xhttp.ErrCode(c, "common.internal", nil, "failed to query LLM usage records: "+err.Error(), "")
		return
	}
	items := make([]gin.H, 0, len(rows))
	for _, r := range rows {
		items = append(items, gin.H{
			"id": r.ID, "user_id": r.UserID, "user_name": r.UserName,
			"initiator_kind": r.InitiatorKind, "source": r.Source,
			"run_id": r.RunID, "session_id": r.SessionID,
			"agent_id": r.AgentID, "agent_name": r.AgentName,
			"flow_id": r.FlowID, "flow_name": r.FlowName, "node_id": r.NodeID,
			"model_id": r.ModelID, "model_name": r.ModelName,
			"status": r.Status, "error_code": r.ErrorCode,
			"prompt_tokens": r.PromptTokens, "completion_tokens": r.CompletionTokens,
			"total_tokens": r.TotalTokens, "usage_source": r.UsageSource,
			"latency_ms": r.LatencyMs, "cost": r.Cost, "created_at": r.CreatedAt,
		})
	}
	xhttp.OkJSON(c, "Success", gin.H{"items": items, "total": total, "limit": limit, "offset": offset}, "")
}

// RunUsage GET /admin/llmusage/run?run_id= - token usage aggregated for one run (for run details).
func RunUsage(c *gin.Context) {
	info, ok := authOf(c)
	if !ok {
		return
	}
	runID := strings.TrimSpace(c.Query("run_id"))
	if runID == "" {
		xhttp.ErrCode(c, "common.invalid_params", nil, "run_id is required", "")
		return
	}
	u, err := llmusage.RunUsageFor(info.Schema, runID)
	if err != nil {
		xhttp.ErrCode(c, "common.internal", nil, "failed to query run usage: "+err.Error(), "")
		return
	}
	if u == nil {
		xhttp.OkJSON(c, "Success", gin.H{"run_id": runID, "calls": 0, "total_tokens": 0}, "")
		return
	}
	xhttp.OkJSON(c, "Success", gin.H{
		"run_id": runID, "calls": u.Calls,
		"prompt_tokens": u.PromptTokens, "completion_tokens": u.CompletionTokens,
		"total_tokens": u.TotalTokens, "cost": u.Cost,
	}, "")
}

// Me GET /admin/llmusage/me - the signed-in user's effective LLM quota and current usage.
func Me(c *gin.Context) {
	info, ok := authOf(c)
	if !ok {
		return
	}
	daily, monthly, rpm := quota.ResolveUserLLMQuota(info.Schema, info.ID)
	lim := quota.Resolve(info.Schema)
	now := time.Now().UTC()
	dayStart, dayEnd, monthStart, monthEnd := periodBounds(now)
	dayUsed, _ := llmusage.SumTokens(info.Schema, info.ID, dayStart, dayEnd)
	monthUsed, _ := llmusage.SumTokens(info.Schema, info.ID, monthStart, monthEnd)
	purgeAllowed, _ := llmusage.PurgeAllowed(info.Schema)
	xhttp.OkJSON(c, "Success", gin.H{
		"purge_allowed": purgeAllowed,
		"quota": gin.H{
			"daily_tokens":   daily,
			"monthly_tokens": monthly,
			"rpm":            rpm,
		},
		"tenant_quota": gin.H{
			"daily_tokens":   lim.MaxLLMTokensDaily,
			"monthly_tokens": lim.MaxLLMTokensMonthly,
			"rpm":            lim.MaxLLMRPM,
		},
		"usage": gin.H{
			"daily_tokens":   dayUsed,
			"monthly_tokens": monthUsed,
		},
	}, "")
}

// checkTenantPurgeAllowed enforces the platform-granted permission (default allowed, explicit revoke
// stored as false; a read error is fail-closed).
func checkTenantPurgeAllowed(c *gin.Context, info *auth.AuthInfo) bool {
	allowed, err := llmusage.PurgeAllowed(info.Schema)
	if err != nil {
		xhttp.ErrCode(c, "common.internal", nil, "check purge permission: "+err.Error(), "")
		return false
	}
	if !allowed {
		xhttp.ErrCode(c, "llm.purge_not_allowed", nil, "the platform has disabled usage cleanup for this tenant", "")
		return false
	}
	return true
}

func parsePurgeTo(raw string) (time.Time, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return time.Time{}, false
	}
	// date form is treated as exclusive UTC midnight (records before that day)
	if t, err := time.Parse("2006-01-02", s); err == nil {
		return t, true
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, true
	}
	return time.Time{}, false
}

// PurgePreview GET /admin/llmusage/purge/preview?from=&to=&include_daily=
func PurgePreview(c *gin.Context) {
	info, ok := authOf(c)
	if !ok {
		return
	}
	if !checkTenantPurgeAllowed(c, info) {
		return
	}
	fromRaw := strings.TrimSpace(c.Query("from"))
	from := time.Time{}
	if fromRaw != "" {
		t, good := parseDate(fromRaw, false)
		if !good {
			xhttp.ErrCode(c, "common.invalid_params", nil, "from must be YYYY-MM-DD or RFC3339", "")
			return
		}
		from = t
	}
	to, good := parsePurgeTo(c.Query("to"))
	if !good {
		xhttp.ErrCode(c, "common.invalid_params", nil, "to must be YYYY-MM-DD or RFC3339", "")
		return
	}
	raw, daily, days, effTo, err := llmusage.PurgePreview(info.Schema, from, to, time.Now().UTC())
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

// Purge POST /admin/llmusage/purge body {from?, to, include_daily}
func Purge(c *gin.Context) {
	info, ok := authOf(c)
	if !ok {
		return
	}
	if !checkTenantPurgeAllowed(c, info) {
		return
	}
	var req struct {
		From         string `json:"from"`
		To           string `json:"to"`
		IncludeDaily bool   `json:"include_daily"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		xhttp.ErrCode(c, "common.invalid_params", nil, "Invalid request body", "")
		return
	}
	var from time.Time
	if strings.TrimSpace(req.From) != "" {
		t, good := parseDate(req.From, false)
		if !good {
			xhttp.ErrCode(c, "common.invalid_params", nil, "from must be YYYY-MM-DD or RFC3339", "")
			return
		}
		from = t
	}
	to, good := parsePurgeTo(req.To)
	if !good {
		xhttp.ErrCode(c, "common.invalid_params", nil, "to must be YYYY-MM-DD or RFC3339", "")
		return
	}
	res, err := llmusage.Purge(c.Request.Context(), info.Schema, from, to, req.IncludeDaily, time.Now().UTC())
	if errors.Is(err, llmusage.ErrPurgeRangeEmpty) {
		xhttp.ErrCode(c, "llm.purge_range_invalid", gin.H{"to": to.Format("2006-01-02")},
			"no complete days before the current UTC month can be purged in this range", "")
		return
	}
	if err != nil {
		xhttp.ErrCode(c, "common.internal", nil, "purge usage records: "+err.Error(), "")
		return
	}
	xhttp.OkJSON(c, "Success", gin.H{
		"days": res.Days, "deleted_records": res.DeletedRecords, "deleted_daily": res.DeletedDaily,
		"effective_to": res.EffectiveTo.Format("2006-01-02"),
	}, "")
}
