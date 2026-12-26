// Package llmusage is the data access layer for the LLM usage ledger
// (platform.llm_usage_records / platform.llm_usage_daily).
//
// The ledger stores metadata and token counts only — never prompts or completions. It is the
// source of truth for dashboards, cost, and (via Redis counters rebuilt from it) quota checks.
package llmusage

import (
	"database/sql"
	"fmt"
	"strings"
	"time"

	"flame/nexus/shared/config"
	"flame/nexus/shared/db"

	"github.com/google/uuid"
	"github.com/lib/pq"
)

const zeroUUID = "00000000-0000-0000-0000-000000000000"

func table(name string) string {
	return pq.QuoteIdentifier(config.Cfg.Database.PlatformSchema) + "." + name
}

// Record is one model call in the ledger.
type Record struct {
	ID               string
	Schema           string
	UserID           string // empty = tenant/system level
	UserName         string
	InitiatorKind    string // user | service | system
	Source           string // agent | flow_llm | flow_intent | test
	RunID            string
	SessionID        string
	AgentID          string
	AgentName        string
	FlowID           string
	FlowName         string
	NodeID           string
	ModelID          string
	ModelName        string
	ProviderID       string
	Status           string // ok | error | cancelled
	ErrorCode        string
	PromptTokens     int
	CompletionTokens int
	TotalTokens      int
	UsageSource      string // provider | estimated | missing
	LatencyMs        int
	Cost             *float64
	CreatedAt        time.Time
}

// Insert appends one usage record. Empty optional uuids become NULL.
func Insert(r *Record) error {
	if r.ID == "" {
		r.ID = uuid.NewString()
	}
	if r.TotalTokens == 0 {
		r.TotalTokens = r.PromptTokens + r.CompletionTokens
	}
	var cost any
	if r.Cost != nil {
		cost = *r.Cost
	}
	if r.CreatedAt.IsZero() {
		r.CreatedAt = time.Now().UTC()
	}
	_, err := db.DB.Exec(`INSERT INTO `+table("llm_usage_records")+`
		(id, schema_name, user_id, user_name, initiator_kind, source, run_id, session_id,
		 agent_id, agent_name, flow_id, flow_name, node_id,
		 model_id, model_name, provider_id, status, error_code,
		 prompt_tokens, completion_tokens, total_tokens, usage_source, latency_ms, cost, created_at)
		VALUES ($1::uuid,$2,$3::uuid,$4,$5,$6,$7,$8,
		        $9::uuid,$10,$11::uuid,$12,$13,
		        $14::uuid,$15,$16::uuid,$17,$18,
		        $19,$20,$21,$22,$23,$24,$25)`,
		r.ID, r.Schema, nullIfEmpty(r.UserID), r.UserName, r.InitiatorKind, r.Source, r.RunID, r.SessionID,
		nullIfEmpty(r.AgentID), r.AgentName, nullIfEmpty(r.FlowID), r.FlowName, r.NodeID,
		nullIfEmpty(r.ModelID), r.ModelName, nullIfEmpty(r.ProviderID), r.Status, r.ErrorCode,
		r.PromptTokens, r.CompletionTokens, r.TotalTokens, r.UsageSource, r.LatencyMs, cost, r.CreatedAt)
	return err
}

func nullIfEmpty(s string) any {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	return s
}

// NoneFilter is the sentinel a uuid-shaped filter uses to mean "IS NULL" (the empty-key group of
// the summary, e.g. system-level calls with no user / agent / flow / model).
const NoneFilter = "__none__"

// SummaryFilter is the filter for Summary / Records. From is inclusive, To is exclusive.
type SummaryFilter struct {
	Schema    string
	From      time.Time
	To        time.Time
	UserID    string
	AgentID   string
	FlowID    string
	ModelID   string
	RunID     string
	SessionID string
	Status    string
	GroupBy   string // user | agent | flow | model
}

// SummaryRow is one grouped row (or the totals when Key is empty).
type SummaryRow struct {
	Key              string
	Name             string
	Calls            int64
	ErrorCalls       int64
	PromptTokens     int64
	CompletionTokens int64
	TotalTokens      int64
	Cost             *float64
}

// Totals is the aggregate of the filtered range.
type Totals struct {
	Calls            int64
	ErrorCalls       int64
	PromptTokens     int64
	CompletionTokens int64
	TotalTokens      int64
	Cost             *float64
}

func where(f SummaryFilter, args *[]any) string {
	conds := []string{"schema_name = $" + addArg(args, f.Schema)}
	if !f.From.IsZero() {
		conds = append(conds, "created_at >= $"+addArg(args, f.From))
	}
	if !f.To.IsZero() {
		conds = append(conds, "created_at < $"+addArg(args, f.To))
	}
	addUUID := func(col, v string) {
		v = strings.TrimSpace(v)
		if v == "" {
			return
		}
		if v == NoneFilter {
			conds = append(conds, col+" IS NULL")
			return
		}
		conds = append(conds, col+" = $"+addArg(args, v)+"::uuid")
	}
	addUUID("user_id", f.UserID)
	addUUID("agent_id", f.AgentID)
	addUUID("flow_id", f.FlowID)
	addUUID("model_id", f.ModelID)
	if v := strings.TrimSpace(f.RunID); v != "" {
		conds = append(conds, "run_id = $"+addArg(args, v))
	}
	if v := strings.TrimSpace(f.SessionID); v != "" {
		conds = append(conds, "session_id = $"+addArg(args, v))
	}
	if strings.TrimSpace(f.Status) != "" {
		conds = append(conds, "status = $"+addArg(args, f.Status))
	}
	return strings.Join(conds, " AND ")
}

func addArg(args *[]any, v any) string {
	*args = append(*args, v)
	return fmt.Sprintf("%d", len(*args))
}

// Summary returns totals plus the requested grouping (GroupBy empty = no rows).
func Summary(f SummaryFilter) (Totals, []SummaryRow, error) {
	var totals Totals
	var args []any
	cond := where(f, &args)
	var costSum sql.NullFloat64
	var costCount int64
	err := db.DB.QueryRow(`SELECT count(*),
	       count(*) FILTER (WHERE status <> 'ok'),
	       COALESCE(sum(prompt_tokens),0), COALESCE(sum(completion_tokens),0), COALESCE(sum(total_tokens),0),
	       sum(cost), count(cost)
	  FROM `+table("llm_usage_records")+` WHERE `+cond, args...).
		Scan(&totals.Calls, &totals.ErrorCalls, &totals.PromptTokens, &totals.CompletionTokens, &totals.TotalTokens, &costSum, &costCount)
	if err != nil {
		return totals, nil, err
	}
	if costCount > 0 && costSum.Valid {
		v := costSum.Float64
		totals.Cost = &v
	}

	var keyExpr, nameExpr string
	switch f.GroupBy {
	case "user":
		keyExpr = "COALESCE(user_id::text, '')"
		nameExpr = "COALESCE(max(user_name), '')"
	case "agent":
		keyExpr = "COALESCE(agent_id::text, '')"
		nameExpr = "COALESCE(max(agent_name), '')"
	case "flow":
		keyExpr = "COALESCE(flow_id::text, '')"
		nameExpr = "COALESCE(max(flow_name), '')"
	case "model":
		keyExpr = "COALESCE(model_id::text, '')"
		nameExpr = "COALESCE(max(model_name), '')"
	default:
		return totals, nil, nil
	}

	var gargs []any
	gcond := where(f, &gargs)
	q := `SELECT ` + keyExpr + `, ` + nameExpr + `,
	       count(*), count(*) FILTER (WHERE status <> 'ok'),
	       COALESCE(sum(prompt_tokens),0), COALESCE(sum(completion_tokens),0), COALESCE(sum(total_tokens),0),
	       sum(cost), count(cost)
	  FROM ` + table("llm_usage_records") + ` WHERE ` + gcond + `
	 GROUP BY 1 ORDER BY COALESCE(sum(total_tokens),0) DESC, 1`
	rows, err := db.DB.Query(q, gargs...)
	if err != nil {
		return totals, nil, err
	}
	defer rows.Close()
	out := make([]SummaryRow, 0, 16)
	for rows.Next() {
		var r SummaryRow
		var cs sql.NullFloat64
		var cc int64
		if err := rows.Scan(&r.Key, &r.Name, &r.Calls, &r.ErrorCalls,
			&r.PromptTokens, &r.CompletionTokens, &r.TotalTokens, &cs, &cc); err != nil {
			return totals, nil, err
		}
		if cc > 0 && cs.Valid {
			v := cs.Float64
			r.Cost = &v
		}
		out = append(out, r)
	}
	return totals, out, rows.Err()
}

// Records lists raw ledger rows (metadata only).
func Records(f SummaryFilter, limit, offset int) ([]Record, int64, error) {
	var args []any
	cond := where(f, &args)
	var total int64
	if err := db.DB.QueryRow(`SELECT count(*) FROM `+table("llm_usage_records")+` WHERE `+cond, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	q := `SELECT id::text, schema_name, COALESCE(user_id::text,''), user_name, initiator_kind, source,
	         run_id, session_id, COALESCE(agent_id::text,''), agent_name, COALESCE(flow_id::text,''), flow_name, node_id,
	         COALESCE(model_id::text,''), model_name, COALESCE(provider_id::text,''), status, error_code,
	         prompt_tokens, completion_tokens, total_tokens, usage_source, latency_ms, cost, created_at
	    FROM ` + table("llm_usage_records") + ` WHERE ` + cond + `
	   ORDER BY created_at DESC LIMIT ` + fmt.Sprint(limit) + ` OFFSET ` + fmt.Sprint(offset)
	rows, err := db.DB.Query(q, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := make([]Record, 0, limit)
	for rows.Next() {
		var r Record
		var cost sql.NullFloat64
		if err := rows.Scan(&r.ID, &r.Schema, &r.UserID, &r.UserName, &r.InitiatorKind, &r.Source,
			&r.RunID, &r.SessionID, &r.AgentID, &r.AgentName, &r.FlowID, &r.FlowName, &r.NodeID,
			&r.ModelID, &r.ModelName, &r.ProviderID, &r.Status, &r.ErrorCode,
			&r.PromptTokens, &r.CompletionTokens, &r.TotalTokens, &r.UsageSource, &r.LatencyMs, &cost, &r.CreatedAt); err != nil {
			return nil, 0, err
		}
		if cost.Valid {
			v := cost.Float64
			r.Cost = &v
		}
		out = append(out, r)
	}
	return out, total, rows.Err()
}

// RunUsage returns the aggregated usage of one run (for run details).
type RunUsage struct {
	Calls            int64
	TotalTokens      int64
	PromptTokens     int64
	CompletionTokens int64
	Cost             *float64
}

func RunUsageFor(schema, runID string) (*RunUsage, error) {
	if strings.TrimSpace(runID) == "" {
		return nil, nil
	}
	var u RunUsage
	var cs sql.NullFloat64
	var cc int64
	err := db.DB.QueryRow(`SELECT count(*), COALESCE(sum(total_tokens),0),
	       COALESCE(sum(prompt_tokens),0), COALESCE(sum(completion_tokens),0), sum(cost), count(cost)
	  FROM `+table("llm_usage_records")+` WHERE schema_name = $1 AND run_id = $2`, schema, runID).
		Scan(&u.Calls, &u.TotalTokens, &u.PromptTokens, &u.CompletionTokens, &cs, &cc)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if u.Calls == 0 {
		return nil, nil
	}
	if cc > 0 && cs.Valid {
		v := cs.Float64
		u.Cost = &v
	}
	return &u, nil
}

// SumTokens sums total_tokens for a schema in [from, to); userID empty = whole tenant.
func SumTokens(schema, userID string, from, to time.Time) (int64, error) {
	var n int64
	if strings.TrimSpace(userID) == "" {
		err := db.DB.QueryRow(`SELECT COALESCE(sum(total_tokens),0) FROM `+table("llm_usage_records")+
			` WHERE schema_name = $1 AND created_at >= $2 AND created_at < $3`, schema, from, to).Scan(&n)
		return n, err
	}
	err := db.DB.QueryRow(`SELECT COALESCE(sum(total_tokens),0) FROM `+table("llm_usage_records")+
		` WHERE schema_name = $1 AND user_id = $2::uuid AND created_at >= $3 AND created_at < $4`,
		schema, userID, from, to).Scan(&n)
	return n, err
}

// CountCalls counts calls for a schema (and optional user) in [from, to) — the DB fallback for
// the per-minute rate-limit counter.
func CountCalls(schema, userID string, from, to time.Time) (int64, error) {
	var n int64
	if strings.TrimSpace(userID) == "" {
		err := db.DB.QueryRow(`SELECT count(*) FROM `+table("llm_usage_records")+
			` WHERE schema_name = $1 AND created_at >= $2 AND created_at < $3`, schema, from, to).Scan(&n)
		return n, err
	}
	err := db.DB.QueryRow(`SELECT count(*) FROM `+table("llm_usage_records")+
		` WHERE schema_name = $1 AND user_id = $2::uuid AND created_at >= $3 AND created_at < $4`,
		schema, userID, from, to).Scan(&n)
	return n, err
}

// TenantUsageRow is one tenant's aggregate for the platform overview.
type TenantUsageRow struct {
	Schema      string
	Calls       int64
	ErrorCalls  int64
	TotalTokens int64
	Cost        *float64
}

// PlatformSummary groups the ledger by tenant for the platform overview (From/To optional).
func PlatformSummary(from, to time.Time) ([]TenantUsageRow, error) {
	conds := []string{"1=1"}
	var args []any
	if !from.IsZero() {
		args = append(args, from)
		conds = append(conds, "created_at >= $"+fmt.Sprint(len(args)))
	}
	if !to.IsZero() {
		args = append(args, to)
		conds = append(conds, "created_at < $"+fmt.Sprint(len(args)))
	}
	rows, err := db.DB.Query(`SELECT schema_name, count(*), count(*) FILTER (WHERE status <> 'ok'),
	       COALESCE(sum(total_tokens),0), sum(cost), count(cost)
	  FROM `+table("llm_usage_records")+` WHERE `+strings.Join(conds, " AND ")+`
	 GROUP BY schema_name ORDER BY COALESCE(sum(total_tokens),0) DESC, schema_name`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]TenantUsageRow, 0, 8)
	for rows.Next() {
		var r TenantUsageRow
		var cs sql.NullFloat64
		var cc int64
		if err := rows.Scan(&r.Schema, &r.Calls, &r.ErrorCalls, &r.TotalTokens, &cs, &cc); err != nil {
			return nil, err
		}
		if cc > 0 && cs.Valid {
			v := cs.Float64
			r.Cost = &v
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// RollupDay aggregates one UTC day from the raw ledger into llm_usage_daily (idempotent: re-running
// the same day overwrites the rollup rows). Unset dimensions use the zero uuid.
func RollupDay(day time.Time) error {
	d := day.UTC().Format("2006-01-02")
	tx, err := db.DB.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	// Upsert instead of delete+insert: if part of that day's raw rows was already purged (and rolled up
	// earlier), re-running the rollup must not wipe the rows that are no longer derivable from raw.
	// Explicit UTC day bounds avoid depending on the database session timezone.
	dayStart := time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, time.UTC)
	if _, err := tx.Exec(`INSERT INTO `+table("llm_usage_daily")+`
		(schema_name, day, user_id, agent_id, flow_id, model_id, calls, error_calls,
		 prompt_tokens, completion_tokens, total_tokens, cost)
		SELECT schema_name, $1::date,
		       COALESCE(user_id, '`+zeroUUID+`'::uuid),
		       COALESCE(agent_id, '`+zeroUUID+`'::uuid),
		       COALESCE(flow_id, '`+zeroUUID+`'::uuid),
		       COALESCE(model_id, '`+zeroUUID+`'::uuid),
		       count(*), count(*) FILTER (WHERE status <> 'ok'),
		       COALESCE(sum(prompt_tokens),0)::bigint, COALESCE(sum(completion_tokens),0)::bigint,
		       COALESCE(sum(total_tokens),0)::bigint, sum(cost)
		  FROM `+table("llm_usage_records")+`
		 WHERE created_at >= $2 AND created_at < $3
		 GROUP BY 1, 3, 4, 5, 6
		ON CONFLICT (schema_name, day, user_id, agent_id, flow_id, model_id) DO UPDATE
		   SET calls             = EXCLUDED.calls,
		       error_calls       = EXCLUDED.error_calls,
		       prompt_tokens     = EXCLUDED.prompt_tokens,
		       completion_tokens = EXCLUDED.completion_tokens,
		       total_tokens      = EXCLUDED.total_tokens,
		       cost              = EXCLUDED.cost`,
		d, dayStart, dayStart.AddDate(0, 0, 1)); err != nil {
		return err
	}
	return tx.Commit()
}

// DeleteOlderThan removes raw ledger rows older than cutoff (rollups stay).
func DeleteOlderThan(cutoff time.Time) (int64, error) {
	res, err := db.DB.Exec(`DELETE FROM `+table("llm_usage_records")+` WHERE created_at < $1`, cutoff)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
