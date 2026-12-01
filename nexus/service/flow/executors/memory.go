package executors

import (
	"encoding/json"
	"fmt"
	"time"

	"flame/nexus/service/flow/core"
	"flame/nexus/shared/models"
	sessionrecords "flame/nexus/shared/repository/sessionrecords"
)

var _ Executor = (*MemoryExecutor)(nil)

// MemoryExecutor is the memory node: it reads this flow's own past runs in the session and emits
// messages (the conversation message array).
type MemoryExecutor struct{}

func (e *MemoryExecutor) Execute(node *flow.Node, ctx *flow.ExecContext, processID string, nr *flow.NodeResult) error {
	if node.Data == nil || node.Data.Config == nil {
		return failf(nr, flow.ErrCodeConfig, "node data or config is nil")
	}

	// Merge the output variables: the fixed messages one (conversation message format)
	outputs := make(map[string]interface{})
	if v, ok := node.Data.Config["outputs"].(map[string]interface{}); ok {
		for k, val := range v {
			outputs[k] = val
		}
	}
	if _, ok := outputs["messages"]; !ok {
		outputs["messages"] = map[string]interface{}{"type": "array[object]"}
	}
	nr.InitOutputVars(outputs)
	nr.InitOutputBindings(outputs)

	// No session_id or memory not allowed -> emit an empty array
	if ctx.SessionID == "" {
		_ = nr.SetOutputVarWithFire("messages", []map[string]interface{}{})
		nr.Finish(flow.StatusSuccess, "", "")
		return nil
	}

	// limit: absent or <=0 means "use the tenant default"; a wrong type is a config error. It used to count as unset,
	// which silently read the tenant default - more history than the author asked for, with no signal.
	limit, err := memoryLimit(node.Data.Config)
	if err != nil {
		return failf(nr, flow.ErrCodeConfig, err.Error())
	}
	if limit <= 0 {
		limit = ctx.ResolveMaxSessionRecords()
	}
	if limit <= 0 {
		_ = nr.SetOutputVarWithFire("messages", []map[string]interface{}{})
		nr.Finish(flow.StatusSuccess, "", "")
		return nil
	}

	// window: disabled or value<=0 means "no lower bound" (documented); a wrong type or an unknown unit is a config
	// error, because dropping the window reads more history than asked for - the opposite of a safe fallback.
	since, err := memoryWindow(node.Data.Config)
	if err != nil {
		return failf(nr, flow.ErrCodeConfig, err.Error())
	}

	records, err := sessionrecords.NewRepository().ListBySession(ctx.Schema, models.SessionOwnerTypeFlow, ctx.GetflowId(), ctx.SessionID, limit, since, memoryRunTypes(ctx))
	if err != nil {
		return failf(nr, flow.ErrCodeInternal, "failed to load session memory: "+err.Error())
	}

	// Assemble the messages array (oldest first), splitting each record into a user and an assistant
	// message (the OpenAI messages format)
	messages := make([]map[string]interface{}, 0, len(records)*2)
	for _, rec := range records {
		ts := time.Time(rec.CreatedAt).Format(time.RFC3339)
		// user message: content is the full input JSON (raw jsonb bytes as a string, "{}" when empty)
		userContent := "{}"
		if len(rec.Input) > 0 {
			userContent = string(rec.Input)
		}
		messages = append(messages,
			map[string]interface{}{"role": "user", "content": userContent, "timestamp": ts},
			map[string]interface{}{"role": "assistant", "content": rec.Output, "timestamp": ts},
		)
	}

	if err := nr.SetOutputVarWithFire("messages", messages); err != nil {
		return failf(nr, flow.ErrCodeVar, err.Error())
	}

	nr.Finish(flow.StatusSuccess, "", "")
	return nil
}

func (e *MemoryExecutor) Capabilities() NodeCapabilities {
	return NodeCapabilities{
		ErrorCodes:   []string{flow.ErrCodeConfig, flow.ErrCodeInternal, flow.ErrCodeVar},
		HasPost:      false,
		FixedOutputs: []string{"messages"},
	}
}

func NewMemoryExecutor() *MemoryExecutor {
	return &MemoryExecutor{}
}

func init() {
	RegisterExecutor("memory", NewMemoryExecutor())
}

// memoryRunTypes is the read scope of the memory node: a real call sees only real calls, because debugger / trial rows
// belong to the author - reading them back into a production prompt is how a debugging session leaks into a user's
// conversation. A debugger / trial run sees every type, otherwise the node could not be debugged at all: the rows it
// just wrote would be filtered out.
func memoryRunTypes(ctx *flow.ExecContext) []string {
	if runTypeOf(ctx) == "call" {
		return []string{"call"}
	}
	return nil
}

// memoryLimit resolves config.limit. Absent or <=0 is "use the tenant default" (documented); a wrong type is a config
// error, not "unset" - a typo used to fall back to the tenant default and quietly read more than intended.
func memoryLimit(cfg map[string]any) (int, error) {
	raw, ok := cfg["limit"]
	if !ok {
		return 0, nil
	}
	n, ok := intValue(raw)
	if !ok {
		return 0, fmt.Errorf("memory limit must be a number, got %T", raw)
	}
	return n, nil
}

// memoryWindow resolves config.window. Disabled or value<=0 is "no lower bound" (documented); a wrong type or an
// unknown unit is a config error, because silently dropping the window reads more history than the author asked for.
func memoryWindow(cfg map[string]any) (*time.Time, error) {
	raw, ok := cfg["window"]
	if !ok {
		return nil, nil
	}
	w, ok := raw.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("memory window must be an object, got %T", raw)
	}
	enabled := false
	if rawEnabled, ok := w["enabled"]; ok {
		b, ok := rawEnabled.(bool)
		if !ok {
			return nil, fmt.Errorf("memory window.enabled must be a boolean, got %T", rawEnabled)
		}
		enabled = b
	}
	if !enabled {
		return nil, nil
	}
	value := 0
	if rawValue, ok := w["value"]; ok {
		n, ok := intValue(rawValue)
		if !ok {
			return nil, fmt.Errorf("memory window.value must be a number, got %T", rawValue)
		}
		value = n
	}
	if value <= 0 {
		return nil, nil
	}
	// The documented default object carries unit:"hour", so an omitted unit means hour; an unknown one is refused.
	unit := "hour"
	if rawUnit, ok := w["unit"]; ok {
		s, ok := rawUnit.(string)
		if !ok {
			return nil, fmt.Errorf("memory window.unit must be a string, got %T", rawUnit)
		}
		unit = s
	}
	d, err := timeWindowDuration(unit, value)
	if err != nil {
		return nil, err
	}
	t := time.Now().Add(-d)
	return &t, nil
}

// intValue reads a JSON number or a Go numeric literal; a fractional float is refused rather than truncated.
func intValue(v any) (int, bool) {
	switch n := v.(type) {
	case float64:
		i := int(n)
		return i, float64(i) == n
	case int:
		return n, true
	case int64:
		return int(n), true
	case json.Number:
		i, err := n.Int64()
		return int(i), err == nil
	}
	return 0, false
}

// timeWindowDuration converts a window unit plus value into a Duration; a non-positive value means "no lower bound",
// while an unknown unit is an error (the caller has to fail rather than silently drop the window).
func timeWindowDuration(unit string, value int) (time.Duration, error) {
	if value <= 0 {
		return 0, nil
	}
	switch unit {
	case "second":
		return time.Duration(value) * time.Second, nil
	case "minute":
		return time.Duration(value) * time.Minute, nil
	case "hour":
		return time.Duration(value) * time.Hour, nil
	case "day":
		return time.Duration(value) * 24 * time.Hour, nil
	default:
		return 0, fmt.Errorf("memory window.unit must be second / minute / hour / day, got %q", unit)
	}
}
