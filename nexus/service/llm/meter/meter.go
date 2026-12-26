// Package meter wraps LLM gateway calls: it enforces the per-tenant / per-user token and
// rate limits before a call and records one usage row after it (prompts/completions are never
// stored). Call sites pass attribution (tenant, user, run, agent/flow, model) via CallInfo.
package meter

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"flame/nexus/service/llm/gateway"
	"flame/nexus/shared/db"
	"flame/nexus/shared/quota"
	"flame/nexus/shared/redis"
	"flame/nexus/shared/repository/llmusage"
	"flame/tools/xlog"

	"github.com/google/uuid"
	"github.com/lib/pq"
)

// CallInfo carries everything the meter needs to attribute and price one model call.
type CallInfo struct {
	Schema     string
	UserID     string
	Source     string // agent | flow_llm | flow_intent | test
	RunID      string
	SessionID  string
	AgentID    string
	AgentName  string
	FlowID     string
	FlowName   string
	NodeID     string
	ModelID    string
	ModelName  string
	ProviderID string
	// Prices are optional per-1M-token prices from llm_models (0 = not configured -> cost is NULL).
	InputPrice  float64
	OutputPrice float64
}

// LimitError is a quota / rate-limit refusal. Code is the business error code
// (quota.llm_tokens_exceeded / quota.llm_rate_limited) and Params carries displayable values.
type LimitError struct {
	Code   string
	Params map[string]any
	Msg    string
}

func (e *LimitError) Error() string {
	return e.Code + ": " + e.Msg
}

// EstimateTokens is a rough token estimate used before a call (admission) and whenever the upstream
// does not report usage. It is intentionally simple (CJK characters cost more than Latin).
func EstimateTokens(messages []gateway.Message, tools []gateway.ToolDef) int {
	runes := 0
	for _, m := range messages {
		runes += utf8.RuneCountInString(m.Content) + utf8.RuneCountInString(m.Name) + 4
		for _, tc := range m.ToolCalls {
			runes += utf8.RuneCountInString(tc.Function.Name) + utf8.RuneCountInString(tc.Function.Arguments)
		}
	}
	for _, t := range tools {
		runes += utf8.RuneCountInString(t.Name) + utf8.RuneCountInString(t.Description) + 32
	}
	if runes <= 0 {
		return 0
	}
	n := int(math.Ceil(float64(runes) / 3.0))
	if n < 1 {
		n = 1
	}
	return n
}

func estimateContentTokens(s string) int {
	if s == "" {
		return 0
	}
	n := int(math.Ceil(float64(utf8.RuneCountInString(s)) / 3.0))
	if n < 1 {
		n = 1
	}
	return n
}

func schemaTable(schema, name string) string {
	return pq.QuoteIdentifier(schema) + "." + name
}

// ---- quota checks ----

func periodBounds(now time.Time) (dayStart, dayEnd, monthStart, monthEnd, minuteStart, minuteEnd time.Time) {
	now = now.UTC()
	dayStart = time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	dayEnd = dayStart.AddDate(0, 0, 1)
	monthStart = time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	monthEnd = monthStart.AddDate(0, 1, 0)
	minuteStart = now.Truncate(time.Minute)
	minuteEnd = minuteStart.Add(time.Minute)
	return
}

func scopeField(userID string) string {
	if strings.TrimSpace(userID) == "" {
		return "t"
	}
	return "u:" + userID
}

// readCounter reads one integer counter from a Redis hash, rebuilding it from the ledger on a miss.
func readCounter(key, field string, ttl time.Duration, rebuild func() (int64, error)) (int64, bool) {
	if redis.Client == nil || !redis.IsConnected() {
		return 0, false
	}
	v, err := redis.Client.HGet(key, field)
	if err == nil && v != "" {
		var n int64
		if _, serr := fmt.Sscanf(v, "%d", &n); serr == nil {
			return n, true
		}
	}
	n, rerr := rebuild()
	if rerr != nil {
		xlog.Error("[LLM_METER] failed to rebuild counter %s/%s: %v", key, field, rerr)
		return 0, false
	}
	_ = redis.Client.HSet(key, field, n)
	_ = redis.Client.Expire(key, ttl)
	return n, true
}

func incrCounter(key, field string, delta int64, ttl time.Duration) {
	if delta == 0 || redis.Client == nil || !redis.IsConnected() {
		return
	}
	if _, err := redis.Client.HIncrBy(key, field, delta); err != nil {
		xlog.Error("[LLM_METER] failed to increment counter %s/%s: %v", key, field, err)
		return
	}
	_ = redis.Client.Expire(key, ttl)
}

func checkScope(schema, scope string, userID string, info *CallInfo, promptEst int, now time.Time) error {
	var daily, monthly int64
	var rpm int
	if userID == "" {
		lim := quota.Resolve(schema)
		daily, monthly, rpm = lim.MaxLLMTokensDaily, lim.MaxLLMTokensMonthly, lim.MaxLLMRPM
	} else {
		daily, monthly, rpm = quota.ResolveUserLLMQuota(schema, userID)
	}
	dayStart, dayEnd, monthStart, monthEnd, minuteStart, minuteEnd := periodBounds(now)
	field := scopeField(userID)

	if daily >= 0 {
		key := "llm:quota:" + schema + ":" + dayStart.Format("2006-01-02")
		used, ok := readCounter(key, field, time.Until(dayEnd), func() (int64, error) {
			return llmusage.SumTokens(schema, userID, dayStart, dayEnd)
		})
		if ok && used+int64(promptEst) > daily {
			return &LimitError{Code: "quota.llm_tokens_exceeded", Params: map[string]any{
				"scope": scope, "metric": "tokens", "window": "day", "used": used, "limit": daily,
			}, Msg: fmt.Sprintf("daily token quota exceeded (%d/%d)", used, daily)}
		}
	}
	if monthly >= 0 {
		key := "llm:quota:" + schema + ":" + monthStart.Format("2006-01")
		used, ok := readCounter(key, field, time.Until(monthEnd), func() (int64, error) {
			return llmusage.SumTokens(schema, userID, monthStart, monthEnd)
		})
		if ok && used+int64(promptEst) > monthly {
			return &LimitError{Code: "quota.llm_tokens_exceeded", Params: map[string]any{
				"scope": scope, "metric": "tokens", "window": "month", "used": used, "limit": monthly,
			}, Msg: fmt.Sprintf("monthly token quota exceeded (%d/%d)", used, monthly)}
		}
	}
	if rpm >= 0 {
		key := "llm:rpm:" + schema + ":" + minuteStart.Format("200601021504")
		used, ok := readCounter(key, field, time.Until(minuteEnd), func() (int64, error) {
			return llmusage.CountCalls(schema, userID, minuteStart, minuteEnd)
		})
		if ok && used+1 > int64(rpm) {
			return &LimitError{Code: "quota.llm_rate_limited", Params: map[string]any{
				"scope": scope, "limit": rpm,
			}, Msg: fmt.Sprintf("too many LLM calls per minute (%d/%d)", used, rpm)}
		}
	}
	return nil
}

// Admit checks the tenant and per-user LLM limits before starting a call. Source=test calls are exempt.
func Admit(ctx context.Context, info CallInfo, messages []gateway.Message, tools []gateway.ToolDef) error {
	if info.Schema == "" || info.Source == "test" {
		return nil
	}
	promptEst := EstimateTokens(messages, tools)
	now := time.Now().UTC()
	if err := checkScope(info.Schema, "tenant", "", &info, promptEst, now); err != nil {
		return err
	}
	if strings.TrimSpace(info.UserID) != "" {
		if err := checkScope(info.Schema, "user", info.UserID, &info, promptEst, now); err != nil {
			return err
		}
	}
	return nil
}

// ---- recording ----

var (
	recordCh     = make(chan *llmusage.Record, 256)
	workerOnce   sync.Once
	workerClosed bool
)

func startWorker() {
	workerOnce.Do(func() {
		go func() {
			for rec := range recordCh {
				if err := llmusage.Insert(rec); err != nil {
					xlog.Error("[LLM_METER] failed to write usage record schema=%s model=%s: %v", rec.Schema, rec.ModelName, err)
				}
			}
		}()
	})
}

func enqueue(rec *llmusage.Record) {
	if rec == nil || rec.Schema == "" {
		return
	}
	startWorker()
	select {
	case recordCh <- rec:
	default:
		xlog.Error("[LLM_METER] usage queue full, dropping record schema=%s run=%s", rec.Schema, rec.RunID)
	}
}

// resolveUser fills the display-name snapshot and initiator kind (manage -> user, service -> service).
func resolveUser(schema, userID string) (name, kind string) {
	kind = "system"
	if strings.TrimSpace(userID) == "" || db.DB == nil {
		return "", kind
	}
	var n, role string
	err := db.DB.QueryRow(`SELECT name, role FROM `+schemaTable(schema, "users")+` WHERE id = $1::uuid`, userID).Scan(&n, &role)
	if err != nil {
		if err != sql.ErrNoRows {
			xlog.Error("[LLM_METER] lookup user %s/%s: %v", schema, userID, err)
		}
		return "", "user"
	}
	if role == "service" {
		return n, "service"
	}
	return n, "user"
}

func computeCost(info CallInfo, prompt, completion int) *float64 {
	if info.InputPrice <= 0 && info.OutputPrice <= 0 {
		return nil
	}
	c := float64(prompt)/1e6*info.InputPrice + float64(completion)/1e6*info.OutputPrice
	return &c
}

func makeRecord(info CallInfo, prompt, completion int, usageSource, status, errCode string, latency time.Duration, now time.Time) *llmusage.Record {
	if usageSource == "" {
		usageSource = "estimated"
	}
	userName, initiator := resolveUser(info.Schema, info.UserID)
	uid := strings.TrimSpace(info.UserID)
	src := info.Source
	if src == "" {
		src = "agent"
	}
	if status == "" {
		status = "ok"
	}
	return &llmusage.Record{
		ID:               uuid.NewString(),
		Schema:           info.Schema,
		UserID:           uid,
		UserName:         userName,
		InitiatorKind:    initiator,
		Source:           src,
		RunID:            info.RunID,
		SessionID:        info.SessionID,
		AgentID:          info.AgentID,
		AgentName:        info.AgentName,
		FlowID:           info.FlowID,
		FlowName:         info.FlowName,
		NodeID:           info.NodeID,
		ModelID:          info.ModelID,
		ModelName:        info.ModelName,
		ProviderID:       info.ProviderID,
		Status:           status,
		ErrorCode:        errCode,
		PromptTokens:     prompt,
		CompletionTokens: completion,
		TotalTokens:      prompt + completion,
		UsageSource:      usageSource,
		LatencyMs:        int(latency.Milliseconds()),
		Cost:             computeCost(info, prompt, completion),
		CreatedAt:        now,
	}
}

// account updates the Redis counters after a call (tenant scope + user scope when present).
func account(info CallInfo, tokens int64, now time.Time) {
	if info.Schema == "" || info.Source == "test" {
		return
	}
	dayStart, dayEnd, monthStart, monthEnd, minuteStart, minuteEnd := periodBounds(now)
	scopes := []string{""}
	if strings.TrimSpace(info.UserID) != "" {
		scopes = append(scopes, info.UserID)
	}
	for _, uid := range scopes {
		field := scopeField(uid)
		incrCounter("llm:quota:"+info.Schema+":"+dayStart.Format("2006-01-02"), field, tokens, time.Until(dayEnd))
		incrCounter("llm:quota:"+info.Schema+":"+monthStart.Format("2006-01"), field, tokens, time.Until(monthEnd))
		incrCounter("llm:rpm:"+info.Schema+":"+minuteStart.Format("200601021504"), field, 1, time.Until(minuteEnd))
	}
}

func errorCodeOf(err error) string {
	if le, ok := err.(*LimitError); ok {
		return le.Code
	}
	return ""
}

func failureStatus(err error, ctx context.Context) string {
	if err == nil {
		return "ok"
	}
	if ctx.Err() != nil {
		return "cancelled"
	}
	return "error"
}

// Generate performs a metered non-streaming call.
func Generate(ctx context.Context, info CallInfo, model gateway.ModelInput, messages []gateway.Message, tools []gateway.ToolDef) (gateway.GenerateResponse, error) {
	if err := Admit(ctx, info, messages, tools); err != nil {
		return gateway.GenerateResponse{}, err
	}
	start := time.Now()
	resp, err := gateway.Current.Generate(ctx, model, messages, tools)
	latency := time.Since(start)
	now := time.Now().UTC()
	promptEst := EstimateTokens(messages, tools)
	status := failureStatus(err, ctx)
	prompt, completion, source := 0, 0, "estimated"
	if err == nil && resp.Usage != nil {
		prompt, completion, source = resp.Usage.PromptTokens, resp.Usage.CompletionTokens, "provider"
	} else {
		prompt = promptEst
		if resp.Content != "" || resp.ReasoningContent != "" {
			completion = estimateContentTokens(resp.Content + resp.ReasoningContent)
		}
	}
	rec := makeRecord(info, prompt, completion, source, status, errorCodeOf(err), latency, now)
	enqueue(rec)
	account(info, int64(prompt+completion), now)
	return resp, err
}

// Stream performs a metered streaming call. The returned channel forwards the upstream chunks and
// records usage when the stream finishes (including aborted streams).
func Stream(ctx context.Context, info CallInfo, model gateway.ModelInput, messages []gateway.Message, tools []gateway.ToolDef) (<-chan gateway.StreamChunk, error) {
	if err := Admit(ctx, info, messages, tools); err != nil {
		return nil, err
	}
	start := time.Now()
	up, err := gateway.Current.Stream(ctx, model, messages, tools)
	if err != nil {
		now := time.Now().UTC()
		promptEst := EstimateTokens(messages, tools)
		rec := makeRecord(info, promptEst, 0, "estimated", failureStatus(err, ctx), errorCodeOf(err), time.Since(start), now)
		enqueue(rec)
		account(info, int64(promptEst), now)
		return nil, err
	}
	out := make(chan gateway.StreamChunk, 64)
	go func() {
		defer close(out)
		var content strings.Builder
		var usage *gateway.Usage
		var streamErr error
		for chunk := range up {
			if chunk.Usage != nil {
				usage = chunk.Usage
			}
			if chunk.Error != nil {
				streamErr = chunk.Error
			}
			if chunk.Content != "" {
				content.WriteString(chunk.Content)
			}
			if chunk.ReasoningContent != "" {
				content.WriteString(chunk.ReasoningContent)
			}
			// Prefer delivering the chunk (especially an Error / Usage frame); only fall back to
			// ctx.Done when the consumer has stopped reading and the buffer is full.
			select {
			case out <- chunk:
			default:
				select {
				case out <- chunk:
				case <-ctx.Done():
					streamErr = ctx.Err()
					goto done
				}
			}
			if chunk.Done || chunk.Error != nil {
				if chunk.Done {
					// keep draining upstream until it closes so we do not leak the reader goroutine
					for range up {
					}
				}
				break
			}
		}
	done:
		now := time.Now().UTC()
		promptEst := EstimateTokens(messages, tools)
		prompt, completion, source := promptEst, 0, "estimated"
		if usage != nil {
			prompt, completion, source = usage.PromptTokens, usage.CompletionTokens, "provider"
		} else if content.Len() > 0 {
			completion = estimateContentTokens(content.String())
		}
		status := failureStatus(streamErr, ctx)
		rec := makeRecord(info, prompt, completion, source, status, errorCodeOf(streamErr), time.Since(start), now)
		enqueue(rec)
		account(info, int64(prompt+completion), now)
	}()
	return out, nil
}
