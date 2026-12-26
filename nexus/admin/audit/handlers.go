// Package audit exposes the tenant-side management audit log (own schema only).
package audit

import (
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
