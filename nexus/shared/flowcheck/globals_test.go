package flowcheck

import (
	"encoding/json"
	"testing"
)

// The one check that needs tenant data: a name that does not exist is a run-time config error, and config bypasses
// on_error, so it has to be caught here or not at all.
func TestGlobalsUnknownName(t *testing.T) {
	diagram := json.RawMessage(`{
		"nodes": [
			{"id": "1", "type": "start", "data": {"label": "start"}},
			{"id": "2", "type": "llm", "data": {"label": "reply", "config": {
				"llm": {"messages": [{"role": "user", "content": "{{ .input.city }}"}]},
				"inputs": {"city": {"type": "string", "source_type": "global", "source_key": "city"}}
			}}},
			{"id": "3", "type": "llm", "data": {"label": "typo", "config": {
				"llm": {"messages": [{"role": "user", "content": "{{ .input.ciyt }}"}]},
				"inputs": {"ciyt": {"type": "string", "source_type": "global", "source_key": "nope"}}
			}}}
		],
		"edges": []
	}`)

	fs := Globals(diagram, map[string]struct{}{"city": {}})
	if len(fs) != 1 {
		t.Fatalf("findings = %v, want exactly one", fs)
	}
	if fs[0].Severity != SeverityError || fs[0].Code != CodeUnknownGlobalVar {
		t.Fatalf("finding = %+v, want a %s error", fs[0], CodeUnknownGlobalVar)
	}
	if fs[0].NodeID != "3" || fs[0].Path != "inputs.ciyt" {
		t.Errorf("finding = node %q path %q, want node 3 at inputs.ciyt", fs[0].NodeID, fs[0].Path)
	}

	// nil means "could not read the tenant's variables": one visible warning, never silence and never "every name is wrong".
	fs = Globals(diagram, nil)
	if len(fs) != 1 || fs[0].Code != CodeGlobalCheckSkipped || fs[0].Severity != SeverityWarning {
		t.Fatalf("findings = %+v, want a single %s warning", fs, CodeGlobalCheckSkipped)
	}

	// An empty but readable tenant does report both rows.
	if fs := Globals(diagram, map[string]struct{}{}); len(fs) != 2 {
		t.Fatalf("findings = %d (%v), want 2 when the tenant has no globals", len(fs), fs)
	}
}
