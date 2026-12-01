package flowcheck

import (
	"encoding/json"
	"testing"
)

// A declaration without a type (or with one the engine does not know) cannot be enforced by the runtime: the write is not
// converted and the variable starts as an empty string, whatever the author meant. Both shapes are errors.
func TestDeclarationWithoutKnownTypeIsReported(t *testing.T) {
	const graph = `{"nodes":[
		{"id":"1","type":"start"},
		{"id":"2","type":"code","data":{"config":{
			"code":{"script":"return { x = 1 }"},
			"outputs":{"x":{},"n":{"type":"text"}}
		}}}
	],"edges":[{"id":"e1","source":"1","target":"2"}]}`
	fs := checkDiagram(t, graph)
	count := 0
	for _, f := range fs {
		if f.Code != CodeDeclType {
			continue
		}
		count++
		if f.Severity != SeverityError {
			t.Errorf("decl_type must be an error, got %+v", f)
		}
	}
	if count != 2 {
		t.Fatalf("want a decl_type error for the missing and the unknown type, got %v", codes(fs))
	}
}

// flow_vars are the authority every targets row writes against, so a wrong type or an unfitting default is an error too.
func TestFlowVarDeclarationIsChecked(t *testing.T) {
	const graph = `{"nodes":[{"id":"1","type":"start"}],"edges":[]}`
	fs, err := DiagramWithDeclarations(json.RawMessage(graph), nil, Declarations{FlowVars: map[string]any{
		"counter": map[string]any{"type": "number", "default": "abc"},
		"total":   map[string]any{"type": "number", "default": "0"},
		"weird":   map[string]any{"type": "text"},
	}})
	if err != nil {
		t.Fatalf("DiagramWithDeclarations = %v", err)
	}
	seen := map[string]bool{}
	for _, f := range fs {
		if f.Code == CodeDeclType {
			seen[f.Path] = true
		}
	}
	for _, want := range []string{"flow_vars.counter.default", "flow_vars.weird"} {
		if !seen[want] {
			t.Errorf("want decl_type at %s, got %v", want, codes(fs))
		}
	}
	if seen["flow_vars.total"] || seen["flow_vars.total.default"] {
		t.Errorf("a number default of \"0\" is valid, got %v", codes(fs))
	}
}

// A literal assign value is decidable at save time; the same check has to leave a template alone, because its type is only
// known once the run renders it.
func TestAssignLiteralIsCheckedAgainstTheDeclaration(t *testing.T) {
	const bad = `{"nodes":[
		{"id":"1","type":"start"},
		{"id":"2","type":"assign","data":{"config":{
			"outputs":{"sum":{"type":"number"}},
			"assignments":[{"kind":"output","target":"sum","value":"abc"}]
		}}}
	],"edges":[{"id":"e1","source":"1","target":"2"}]}`
	fs := checkDiagram(t, bad)
	if !has(fs, SeverityError, CodeValueType) {
		t.Fatalf("text written into a number output must be reported, got %v", codes(fs))
	}

	const ok = `{"nodes":[
		{"id":"1","type":"start"},
		{"id":"2","type":"assign","data":{"config":{
			"outputs":{"sum":{"type":"number"}},
			"assignments":[{"kind":"output","target":"sum","value":"{{ .input.x }}"}]
		}}}
	],"edges":[{"id":"e1","source":"1","target":"2"}]}`
	fs = checkDiagram(t, ok)
	if has(fs, SeverityError, CodeValueType) {
		t.Fatalf("a template is unknowable at save time and must not be reported, got %v", codes(fs))
	}
}

// Two rows that answer the same question differently are a warning: the read is handed over as written, so the value may
// still be usable, and only the author knows which of the two declarations is the intended one.
func TestRowTypeDisagreementIsAWarning(t *testing.T) {
	const graph = `{"nodes":[
		{"id":"1","type":"start"},
		{"id":"2","type":"code","data":{"config":{
			"code":{"script":"return { n = 1 }"},
			"outputs":{"n":{"type":"number"}}
		}}},
		{"id":"3","type":"code","data":{"config":{
			"code":{"script":"return {}"},
			"inputs":{"t":{"type":"string","source_type":"node","source_ref":"2","source_key":"n"}}
		}}}
	],"edges":[{"id":"e1","source":"1","target":"2"},{"id":"e2","source":"2","target":"3"}]}`
	fs := checkDiagram(t, graph)
	var found *Finding
	for i := range fs {
		if fs[i].Code == CodeTypeMismatch {
			found = &fs[i]
		}
	}
	if found == nil {
		t.Fatalf("a string row reading a number output must be reported, got %v", codes(fs))
	}
	if found.Severity != SeverityWarning {
		t.Errorf("type_mismatch must be a warning, got %+v", *found)
	}
	if found.Path != "inputs.t.type" {
		t.Errorf("path = %q, want inputs.t.type", found.Path)
	}

	// The same graph with matching declarations is silent, and an aligned row never turns into a finding by accident.
	const aligned = `{"nodes":[
		{"id":"1","type":"start"},
		{"id":"2","type":"code","data":{"config":{
			"code":{"script":"return { n = 1 }"},
			"outputs":{"n":{"type":"number"}}
		}}},
		{"id":"3","type":"code","data":{"config":{
			"code":{"script":"return {}"},
			"inputs":{"t":{"type":"number","source_type":"node","source_ref":"2","source_key":"n"}}
		}}}
	],"edges":[{"id":"e1","source":"1","target":"2"},{"id":"e2","source":"2","target":"3"}]}`
	if has(checkDiagram(t, aligned), SeverityWarning, CodeTypeMismatch) {
		t.Error("matching types must not be reported")
	}
}
