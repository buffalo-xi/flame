package handler

import (
	"strconv"
	"strings"
	"time"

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
