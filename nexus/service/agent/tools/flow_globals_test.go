package tools

import (
	"context"
	"testing"

	"flame/nexus/shared/flowcheck"
)

// The rule itself is tested in shared/flowcheck; this covers the wiring - that validate_flow merges the finding at all.
// A check that exists but is never called produces exactly the same report as a clean definition, which is how
// "documented but not enforced" happens.
func TestValidateFlowMergesUnknownGlobalFinding(t *testing.T) {
	orig := tenantGlobalNames
	tenantGlobalNames = func(context.Context, string) map[string]struct{} {
		return map[string]struct{}{"ddddd": {}}
	}
	defer func() { tenantGlobalNames = orig }()

	tool, ok := Get("validate_flow")
	if !ok {
		t.Fatal("validate_flow is not registered")
	}
	res, err := tool.Execute(context.Background(), &Context{Schema: "t0"}, map[string]any{
		"diagram": `{"nodes":[
			{"id":"1","type":"start","data":{"label":"s"}},
			{"id":"2","type":"llm","data":{"label":"reply","config":{
				"llm":{"messages":[{"role":"user","content":"{{ .input.g }}"}]},
				"inputs":{"g":{"type":"string","source_type":"global","source_key":"no_such_global_var"}}
			}}}
		],"edges":[{"id":"e1","source":"1","target":"2","source_handle":"source1right","target_handle":"target2left"}]}`,
	})
	if err != nil {
		t.Fatalf("Execute = %v", err)
	}
	out, ok := res.(map[string]any)
	if !ok {
		t.Fatalf("result = %T, want a map", res)
	}
	if out["ok"] != false {
		t.Errorf("ok = %v, want false: the reference cannot resolve", out["ok"])
	}
	found := false
	for _, f := range out["findings"].([]flowcheck.Finding) {
		if f.Code != flowcheck.CodeUnknownGlobalVar {
			continue
		}
		found = true
		if f.NodeID != "2" || f.Path != "inputs.g" {
			t.Errorf("finding = node %q path %q, want node 2 at inputs.g", f.NodeID, f.Path)
		}
	}
	if !found {
		t.Fatalf("findings = %v, want %s", out["findings"], flowcheck.CodeUnknownGlobalVar)
	}
}

// An unreadable tenant surfaces as a warning, not as a silently clean report.
func TestValidateFlowWarnsWhenGlobalsUnreadable(t *testing.T) {
	orig := tenantGlobalNames
	tenantGlobalNames = func(context.Context, string) map[string]struct{} { return nil }
	defer func() { tenantGlobalNames = orig }()

	tool, ok := Get("validate_flow")
	if !ok {
		t.Fatal("validate_flow is not registered")
	}
	res, err := tool.Execute(context.Background(), &Context{Schema: "t0"}, map[string]any{
		"diagram": `{"nodes":[{"id":"1","type":"start","data":{"label":"s"}}],"edges":[]}`,
	})
	if err != nil {
		t.Fatalf("Execute = %v", err)
	}
	out := res.(map[string]any)
	if out["warning_count"] != 1 {
		t.Errorf("warning_count = %v, want 1 (%v)", out["warning_count"], out["findings"])
	}
}
