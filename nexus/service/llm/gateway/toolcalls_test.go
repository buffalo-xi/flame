package gateway

import (
	"encoding/json"
	"testing"
)

// ToolCallsJSON is the only shape an author reads: snake_case keys, args always present, and never null.
func TestToolCallsJSON(t *testing.T) {
	calls := []ToolCall{
		{ID: "c1", Name: "search", Args: map[string]any{"q": "x"}},
		{ID: "c2", Name: "noop", FromText: true},
	}
	raw, err := json.Marshal(ToolCallsJSON(calls))
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	const want = `[{"args":{"q":"x"},"id":"c1","name":"search"},{"args":{},"id":"c2","name":"noop"}]`
	if string(raw) != want {
		t.Fatalf("ToolCallsJSON = %s, want %s", raw, want)
	}

	if got := ToolCallsJSON(nil); got == nil {
		t.Fatal("ToolCallsJSON(nil) must be an empty slice, not nil")
	}
	raw, _ = json.Marshal(ToolCallsJSON(nil))
	if string(raw) != "[]" {
		t.Fatalf("empty = %s, want []", raw)
	}
}
