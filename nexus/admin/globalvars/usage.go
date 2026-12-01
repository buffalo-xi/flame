package globalvars

import (
	"strings"

	varsvc "flame/nexus/shared/globalvars"
	"flame/tools/xhttp"

	"github.com/gin-gonic/gin"
)

// GlobalVarUsage reports the reference surface of a global variable (used by the confirmation dialog before deletion).
//
// The scan itself lives in shared/globalvars: the agent tool update_global_var refuses a referenced deletion with the same
// words, and a service package cannot import this one.
func GlobalVarUsage(c *gin.Context) {
	info, ok := authInfo(c)
	if !ok {
		return
	}
	name := strings.TrimSpace(c.Param("name"))
	if name == "" {
		xhttp.ErrCode(c, "globalvar.name_required", nil, "the variable name cannot be empty", "")
		return
	}

	hits, err := varsvc.ScanUsage(info.Schema, name)
	if err != nil {
		xhttp.ErrCode(c, "common.internal", nil, err.Error(), "")
		return
	}
	xhttp.OkJSON(c, "Success", gin.H{"items": hits, "total": len(hits)}, "")
}
