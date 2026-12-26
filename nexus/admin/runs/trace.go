package runs

import (
	"strings"

	"flame/nexus/shared/repository/runtrace"
	"flame/tools/xhttp"

	"github.com/gin-gonic/gin"
)

// Trace GET /admin/running/trace?run_id=<uuid>
//
// Returns the unified trace of one run: flow nodes + LLM calls for a workflow run, persisted tool
// spans + LLM calls for an agent run. run_id is the id in flow_run_records / agent_run_records.
func Trace(c *gin.Context) {
	info, ok := authInfo(c)
	if !ok {
		return
	}
	runID := strings.TrimSpace(c.Query("run_id"))
	if runID == "" {
		xhttp.ErrCode(c, "common.invalid_params", nil, "run_id is required", "")
		return
	}
	tr, err := runtrace.LoadTrace(info.Schema, runID)
	if err != nil {
		xhttp.ErrCode(c, "common.internal", nil, "failed to load run trace: "+err.Error(), "")
		return
	}
	if tr == nil {
		xhttp.ErrCode(c, "run.not_found", nil, "Run record not found", "")
		return
	}
	xhttp.OkJSON(c, "Success", tr, "")
}
