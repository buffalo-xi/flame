package handler

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"time"

	tenantsrepo "flame/nexus/platform/repository/tenants"
	"flame/nexus/shared/browserinfo"
	"flame/nexus/shared/config"
	"flame/nexus/shared/runledger"
	"flame/nexus/shared/sandboxinfo"
	"flame/tools/xhttp"
	"flame/tools/xlog"

	"github.com/gin-gonic/gin"
)

// Runtime page (read-only): what the sandbox / browser pools are doing right now, and which tenant runs occupy them.
//
// Why the platform console needs it: the pools are platform capacity, not a tenant's, and the only copy of "is the pool
// healthy / how full is it" lives inside sandboxg / browserg. Those services already publish /v1/metrics for their own
// load balancing, so the console reads the same endpoint instead of asking them to grow a second view.
//
// Every read here is best-effort: an unreachable pool is reported as reachable=false with the reason, never as a 5xx.
// The page exists to say "the pool is down" — failing the request would hide exactly that. The same rule applies to the
// run ledger: one tenant's Redis read failing narrows the list and sets complete=false; it does not fail the page (the
// tenant list uses the same rule for its usage columns, see tenantView).
const (
	// runtimeFetchTimeout bounds one pool scrape. These are internal services on the same network, so a short ceiling is
	// enough; the page must not hang behind a wedged pool.
	runtimeFetchTimeout = 3 * time.Second
	// runtimeMaxBody caps how much of a pool's body is read. The snapshot is a few hundred bytes per backend.
	runtimeMaxBody = 1 << 20
	// runtimeDefaultRuns / runtimeMaxRuns bound the flattened run list. The default is deliberately small: the per-tenant
	// aggregate is computed before the cap, so a caller that only wants "where is the pressure" never needs the detail
	// rows, and a page that folds its list asks for what it can actually show.
	runtimeDefaultRuns = 50
	runtimeMaxRuns     = 1000
)

// RuntimeSandbox GET /platform/runtime/sandbox
//
// The metrics come from whichever service the base address points at (sandboxd itself, or sandboxg in front of a pool);
// the gateway adds the per-backend health and score, the node reports one flat occupancy map. The response is passed
// through as-is and the frontend renders the fields that are present — normalizing here would mean guessing which
// deployment shape a given install runs.
func RuntimeSandbox(c *gin.Context) {
	cfg := config.Cfg
	url, token := "", ""
	if cfg != nil {
		url, token = cfg.Sandbox.MetricsEndpoint(), cfg.Sandbox.Token
	}
	info := sandboxinfo.Get()
	caps := gin.H{
		"mode":       info.Mode,
		"langs":      info.Langs,
		"code_langs": info.CodeLangs,
		"network": gin.H{
			"exec": info.Network.Exec,
			"code": info.Network.Code,
		},
		// The static policy behind those capabilities, for the per-sandbox config dialog. Raw: this handler does not
		// interpret it, and the same section reaches the console from a gateway's per-backend rows.
		"config":     info.Config,
		"fetched_at": info.FetchedAt,
		"error":      info.Err,
	}
	xhttp.OkJSON(c, "Success", poolView(url, token, caps), "")
}

// RuntimeBrowser GET /platform/runtime/browser
//
// Same shape as RuntimeSandbox. An unconfigured browser.url is a legitimate deployment ("no browser here"), so
// configured=false is reported as information rather than as a failure.
func RuntimeBrowser(c *gin.Context) {
	cfg := config.Cfg
	url, token := "", ""
	if cfg != nil {
		url, token = cfg.Browser.MetricsEndpoint(), cfg.Browser.Token
	}
	info := browserinfo.Get()
	caps := gin.H{
		"available":        info.Available,
		"engine":           info.Engine,
		"version":          info.Version,
		"headed_available": info.HeadedAvailable,
		"headless_default": info.HeadlessDefault,
		"workers":          info.Workers,
		"sessions":         info.Sessions,
		"busy":             info.Busy,
		"queue":            info.Queue,
		"error":            info.Error,
		// The static policy behind those numbers, for the per-instance config dialog. Raw: this handler does not
		// interpret it, and the same section reaches the console from a gateway's per-backend rows.
		"config":        info.Config,
		"fetched_at":    info.FetchedAt,
		"refresh_error": info.Err,
	}
	xhttp.OkJSON(c, "Success", poolView(url, token, caps), "")
}

// poolView assembles one pool's answer: the cached capability snapshot plus a live scrape of /v1/metrics.
func poolView(url, token string, caps gin.H) gin.H {
	out := gin.H{
		"configured":   url != "",
		"reachable":    false,
		"url":          url,
		"capabilities": caps,
	}
	if url == "" {
		return out
	}
	body, err := fetchPoolMetrics(url, token)
	if err != nil {
		// Not an error code: the page shows this sentence next to the pool's name, and a 400/500 screen would replace
		// the rest of the page (the run ledger is still useful when a pool is down).
		out["error"] = err.Error()
		return out
	}
	out["reachable"] = true
	out["fetched_at"] = time.Now()
	out["metrics"] = json.RawMessage(body)
	return out
}

// fetchPoolMetrics scrapes one pool's /v1/metrics. The body is returned raw: the service that answers decides the shape.
func fetchPoolMetrics(url, token string) ([]byte, error) {
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("bad metrics url: %w", err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	client := &http.Client{Timeout: runtimeFetchTimeout}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, runtimeMaxBody))
	if err != nil {
		return nil, fmt.Errorf("read metrics: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("metrics: %s", resp.Status)
	}
	return body, nil
}

// RuntimeRuns GET /platform/runtime/runs?limit=N
//
// The ledger is keyed per tenant (run:active:{schema}), so a cross-tenant view walks the tenant registry and reads one
// hash per schema. That is N small Redis reads on a page that refreshes every few seconds — acceptable for the tenant
// counts this deployment runs at, and it keeps the ledger's own isolation (no new global key, no cross-tenant scan).
func RuntimeRuns(c *gin.Context) {
	limit := runtimeDefaultRuns
	if raw := c.Query("limit"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			limit = min(n, runtimeMaxRuns)
		}
	}

	tenants, err := tenantsrepo.List("", "", 0, 0)
	if err != nil {
		xhttp.ErrCode(c, "common.internal", nil, "failed to list tenants: "+err.Error(), "")
		return
	}

	now := time.Now()
	summaries := make([]gin.H, 0, len(tenants))
	runs := make([]gin.H, 0, limit*2)
	complete := true
	scanned := 0
	totalAgent, totalFlow := 0, 0

	for _, t := range tenants {
		// A deleted tenant's schema is gone; reading its ledger would only produce noise.
		if t.Status == "deleted" {
			continue
		}
		scanned++
		snaps, err := runledger.List(t.Schema, "")
		if err != nil {
			complete = false
			xlog.Error("runtime: failed to read the run ledger schema=%s: %v", t.Schema, err)
		}
		agent, flow, longest := 0, 0, int64(0)
		for _, s := range snaps {
			switch s.Kind {
			case runledger.KindAgent:
				agent++
			case runledger.KindFlow:
				flow++
			}
			elapsed := now.UnixMilli() - s.StartedAt
			if elapsed > longest {
				longest = elapsed
			}
			runs = append(runs, gin.H{
				"schema":      t.Schema,
				"tenant":      t.DisplayName,
				"kind":        s.Kind,
				"run_id":      s.RunID,
				"session_id":  s.SessionID,
				"target_id":   s.TargetID,
				"target_name": s.TargetName,
				"user_id":     s.UserID,
				"run_type":    s.RunType,
				"instance":    s.Instance,
				"started_at":  s.StartedAt,
				"elapsed_ms":  elapsed,
				"local":       s.Local,
			})
		}
		if agent+flow == 0 {
			continue // idle tenants are not worth a row; the count above still says they were scanned
		}
		totalAgent += agent
		totalFlow += flow
		summaries = append(summaries, gin.H{
			"schema":     t.Schema,
			"tenant":     t.DisplayName,
			"status":     t.Status,
			"agent":      agent,
			"flow":       flow,
			"total":      agent + flow,
			"longest_ms": longest,
		})
	}

	// Busiest tenant first, then the longest run first inside the flattened list: both answer "where is the pressure".
	sort.Slice(summaries, func(i, j int) bool {
		gi, gj := summaries[i]["total"].(int), summaries[j]["total"].(int)
		if gi != gj {
			return gi > gj
		}
		return summaries[i]["schema"].(string) < summaries[j]["schema"].(string)
	})
	sort.Slice(runs, func(i, j int) bool {
		return runs[i]["started_at"].(int64) > runs[j]["started_at"].(int64)
	})
	truncated := len(runs) > limit
	if truncated {
		runs = runs[:limit]
	}

	xhttp.OkJSON(c, "Success", gin.H{
		"generated_at":    now,
		"instance":        runledger.LocalInstanceID(),
		"complete":        complete,
		"tenants_scanned": scanned,
		"totals": gin.H{
			"agent": totalAgent,
			"flow":  totalFlow,
			"all":   totalAgent + totalFlow,
		},
		"tenants":   summaries,
		"runs":      runs,
		"truncated": truncated,
	}, "")
}
