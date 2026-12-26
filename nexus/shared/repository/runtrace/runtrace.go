// Package runtrace stores per-run trace spans for agent tool calls and assembles the unified trace
// (flow nodes, agent tool calls, LLM calls) for one run.
package runtrace

import (
	"database/sql"
	"encoding/json"
	"sort"
	"strings"
	"time"

	"flame/nexus/shared/config"
	"flame/nexus/shared/db"
	"flame/nexus/shared/redact"

	"github.com/google/uuid"
	"github.com/lib/pq"
)

const PreviewMax = 4096

type Span struct {
	Kind            string          `json:"kind"` // tool | llm | node
	Name            string          `json:"name"`
	CallID          string          `json:"call_id,omitempty"`
	Status          string          `json:"status"`
	StartedAt       *time.Time      `json:"started_at"`
	EndedAt         *time.Time      `json:"ended_at"`
	DurationMs      int64           `json:"duration_ms"`
	Input           string          `json:"input,omitempty"`
	Output          string          `json:"output,omitempty"`
	InputTruncated  bool            `json:"input_truncated,omitempty"`
	OutputTruncated bool            `json:"output_truncated,omitempty"`
	ErrorCode       string          `json:"error_code,omitempty"`
	ErrorMsg        string          `json:"error_msg,omitempty"`
	Meta            json.RawMessage `json:"meta,omitempty"`
}

type Run struct {
	Kind             string     `json:"kind"` // agent | flow
	ID               string     `json:"id"`
	Name             string     `json:"name"`
	AgentID          string     `json:"agent_id,omitempty"`
	FlowID           string     `json:"flow_id,omitempty"`
	Version          int        `json:"flow_version,omitempty"`
	UserID           string     `json:"user_id"`
	SessionID        string     `json:"session_id"`
	RunType          string     `json:"run_type"`
	Status           string     `json:"status"`
	ErrorMsg         string     `json:"err_msg"`
	DurationMs       int64      `json:"duration_ms"`
	StartedAt        *time.Time `json:"started_at"`
	FinishedAt       *time.Time `json:"finished_at"`
	TotalTokens      int64      `json:"total_tokens"`
	PromptTokens     int64      `json:"prompt_tokens"`
	CompletionTokens int64      `json:"completion_tokens"`
	Cost             *float64   `json:"cost"`
}

type Trace struct {
	Run   Run    `json:"run"`
	Items []Span `json:"items"`
}

func qt(schema, name string) string {
	return pq.QuoteIdentifier(schema) + "." + pq.QuoteIdentifier(name)
}

func platformTable(name string) string {
	return pq.QuoteIdentifier(config.Cfg.Database.PlatformSchema) + "." + pq.QuoteIdentifier(name)
}

// InsertToolSpan persists one completed agent tool-call span (input/output are redacted and bounded).
func InsertToolSpan(schema string, runID, callID, tool, status string, started, ended time.Time,
	input, output any, errCode, errMsg string, meta map[string]any) error {
	if strings.TrimSpace(runID) == "" || db.DB == nil {
		return nil
	}
	if _, err := uuid.Parse(runID); err != nil {
		return nil
	}
	inStr, inCut := redact.JSON(input, PreviewMax)
	outStr, outCut := redact.JSON(output, PreviewMax)
	if meta == nil {
		meta = map[string]any{}
	}
	metaBytes, _ := json.Marshal(meta)
	_, err := db.DB.Exec(`INSERT INTO `+qt(schema, "run_trace_spans")+`
		(id, run_id, kind, name, call_id, status, started_at, ended_at, duration_ms,
		 input_preview, output_preview, input_truncated, output_truncated, error_code, error_msg, meta)
		VALUES ($1,$2,'tool',$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15::jsonb)`,
		uuid.NewString(), runID, truncateStr(tool, 128), truncateStr(callID, 64), status, started.UTC(), ended.UTC(),
		ended.Sub(started).Milliseconds(), inStr, outStr, inCut, outCut, truncateStr(errCode, 64), truncateStr(errMsg, 1000), string(metaBytes))
	return err
}

func truncateStr(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

func nullTime(t sql.NullTime) *time.Time {
	if !t.Valid {
		return nil
	}
	v := t.Time
	return &v
}

// Trace assembles one run's trace: flow node records + LLM ledger calls for a flow run, agent tool
// spans + LLM ledger calls for an agent run. Returns (nil, nil) when the run id is in neither table.
func LoadTrace(schema, runID string) (*Trace, error) {
	runID = strings.TrimSpace(runID)
	if runID == "" || db.DB == nil {
		return nil, nil
	}
	if _, err := uuid.Parse(runID); err != nil {
		return nil, nil
	}
	tr := &Trace{Items: []Span{}}

	// Agent run?
	var ag Run
	var aUser, aSess sql.NullString
	var aStart, aEnd sql.NullTime
	err := db.DB.QueryRow(`SELECT r.id::text, r.agent_id::text, COALESCE(a.name,''), r.user_id::text, r.session_id::text,
	       COALESCE(r.run_type,''), r.status, COALESCE(r.err_msg,''), r.duration_ms, r.started_at, r.finished_at
	  FROM `+qt(schema, "agent_run_records")+` r
	  LEFT JOIN `+qt(schema, "agents")+` a ON a.id = r.agent_id
	 WHERE r.id = $1`, runID).
		Scan(&ag.ID, &ag.AgentID, &ag.Name, &aUser, &aSess, &ag.RunType, &ag.Status, &ag.ErrorMsg, &ag.DurationMs, &aStart, &aEnd)
	if err == nil {
		ag.Kind = "agent"
		ag.UserID, ag.SessionID = aUser.String, aSess.String
		ag.StartedAt, ag.FinishedAt = nullTime(aStart), nullTime(aEnd)
		tr.Run = ag
		if err := loadToolSpans(tr, schema, runID); err != nil {
			return nil, err
		}
	} else if err != sql.ErrNoRows {
		return nil, err
	}

	if tr.Run.ID == "" {
		// Flow run?
		var fl Run
		var fUser, fSess sql.NullString
		var fStart, fEnd sql.NullTime
		err := db.DB.QueryRow(`SELECT r.id::text, r.flow_id::text, COALESCE(f.name,''), r.user_id::text, r.session_id::text,
		       COALESCE(r.run_type,''), r.status, COALESCE(r.err_msg,''), r.duration_ms, r.started_at, r.finished_at,
		       COALESCE(r.flow_version, 0)
		  FROM `+qt(schema, "flow_run_records")+` r
		  LEFT JOIN `+qt(schema, "flows")+` f ON f.id = r.flow_id
		 WHERE r.id = $1`, runID).
			Scan(&fl.ID, &fl.FlowID, &fl.Name, &fUser, &fSess, &fl.RunType, &fl.Status, &fl.ErrorMsg, &fl.DurationMs, &fStart, &fEnd, &fl.Version)
		if err == sql.ErrNoRows {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		fl.Kind = "flow"
		fl.UserID, fl.SessionID = fUser.String, fSess.String
		fl.StartedAt, fl.FinishedAt = nullTime(fStart), nullTime(fEnd)
		tr.Run = fl
		if err := loadFlowNodeSpans(tr, schema, runID); err != nil {
			return nil, err
		}
	}

	if err := loadLLMSpans(tr, schema, runID); err != nil {
		return nil, err
	}

	sort.SliceStable(tr.Items, func(i, j int) bool {
		ti, tj := tr.Items[i].StartedAt, tr.Items[j].StartedAt
		if ti == nil && tj == nil {
			return tr.Items[i].Kind < tr.Items[j].Kind
		}
		if ti == nil {
			return false
		}
		if tj == nil {
			return true
		}
		if ti.Equal(*tj) {
			return tr.Items[i].Kind < tr.Items[j].Kind
		}
		return ti.Before(*tj)
	})
	return tr, nil
}

func loadToolSpans(tr *Trace, schema, runID string) error {
	rows, err := db.DB.Query(`SELECT kind, name, call_id, status, started_at, ended_at, duration_ms,
	       COALESCE(input_preview,''), COALESCE(output_preview,''), input_truncated, output_truncated,
	       COALESCE(error_code,''), COALESCE(error_msg,''), COALESCE(meta, '{}'::jsonb)
	  FROM `+qt(schema, "run_trace_spans")+` WHERE run_id = $1 ORDER BY seq, created_at`, runID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var sp Span
		var st, en sql.NullTime
		var meta []byte
		if err := rows.Scan(&sp.Kind, &sp.Name, &sp.CallID, &sp.Status, &st, &en, &sp.DurationMs,
			&sp.Input, &sp.Output, &sp.InputTruncated, &sp.OutputTruncated,
			&sp.ErrorCode, &sp.ErrorMsg, &meta); err != nil {
			return err
		}
		sp.StartedAt, sp.EndedAt = nullTime(st), nullTime(en)
		if len(meta) > 0 {
			sp.Meta = json.RawMessage(meta)
		}
		tr.Items = append(tr.Items, sp)
	}
	return rows.Err()
}

func loadFlowNodeSpans(tr *Trace, schema, runID string) error {
	rows, err := db.DB.Query(`SELECT node_id, COALESCE(node_type,''), COALESCE(process_id,''), COALESCE(status,''),
	       input_vars, input_vars_truncated, output_vars, output_vars_truncated,
	       COALESCE(err_code,''), COALESCE(err_msg,''), start_time, end_time, duration_ms
	  FROM `+qt(schema, "flow_node_records")+` WHERE run_id = $1 ORDER BY start_time NULLS LAST, id`, runID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var sp Span
		var nodeID, nodeType, processID, errCode, errMsg string
		var inRaw, outRaw []byte
		var inCut, outCut bool
		var st, en sql.NullTime
		if err := rows.Scan(&nodeID, &nodeType, &processID, &sp.Status, &inRaw, &inCut, &outRaw, &outCut,
			&errCode, &errMsg, &st, &en, &sp.DurationMs); err != nil {
			return err
		}
		sp.Kind = "node"
		sp.Name = nodeID
		sp.Input, sp.InputTruncated = redact.JSON(inRaw, PreviewMax)
		sp.Output, sp.OutputTruncated = redact.JSON(outRaw, PreviewMax)
		if inCut {
			sp.InputTruncated = true
		}
		if outCut {
			sp.OutputTruncated = true
		}
		sp.ErrorCode, sp.ErrorMsg = errCode, errMsg
		sp.StartedAt, sp.EndedAt = nullTime(st), nullTime(en)
		meta, _ := json.Marshal(map[string]any{"node_type": nodeType, "process_id": processID})
		sp.Meta = json.RawMessage(meta)
		tr.Items = append(tr.Items, sp)
	}
	return rows.Err()
}

func loadLLMSpans(tr *Trace, schema, runID string) error {
	rows, err := db.DB.Query(`SELECT COALESCE(model_name,''), COALESCE(node_id,''), COALESCE(source,'agent'),
	       COALESCE(status,'ok'), COALESCE(error_code,''), latency_ms,
	       prompt_tokens, completion_tokens, total_tokens, COALESCE(usage_source,''), cost, created_at
	  FROM `+platformTable("llm_usage_records")+`
	 WHERE schema_name = $1 AND run_id = $2 ORDER BY created_at, id`, schema, runID)
	if err != nil {
		return err
	}
	defer rows.Close()
	var prompt, completion, total int64
	var costSum float64
	var hasCost bool
	for rows.Next() {
		var modelName, nodeID, source, status, errCode, usageSource string
		var latency, pTok, cTok, tTok int
		var cost sql.NullFloat64
		var createdAt time.Time
		if err := rows.Scan(&modelName, &nodeID, &source, &status, &errCode, &latency,
			&pTok, &cTok, &tTok, &usageSource, &cost, &createdAt); err != nil {
			return err
		}
		start := createdAt.Add(-time.Duration(latency) * time.Millisecond)
		end := createdAt
		name := modelName
		if name == "" {
			name = "llm"
		}
		meta, _ := json.Marshal(map[string]any{
			"model_name": modelName, "node_id": nodeID, "source": source,
			"prompt_tokens": pTok, "completion_tokens": cTok, "total_tokens": tTok,
			"usage_source": usageSource, "cost": nullFloat(cost),
		})
		sp := Span{
			Kind: "llm", Name: name, Status: status, StartedAt: &start, EndedAt: &end,
			DurationMs: int64(latency), ErrorCode: errCode, Meta: json.RawMessage(meta),
		}
		tr.Items = append(tr.Items, sp)
		prompt += int64(pTok)
		completion += int64(cTok)
		total += int64(tTok)
		if cost.Valid {
			costSum += cost.Float64
			hasCost = true
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	tr.Run.PromptTokens = prompt
	tr.Run.CompletionTokens = completion
	tr.Run.TotalTokens = total
	if hasCost {
		tr.Run.Cost = &costSum
	}
	return nil
}

func nullFloat(v sql.NullFloat64) any {
	if !v.Valid {
		return nil
	}
	return v.Float64
}
