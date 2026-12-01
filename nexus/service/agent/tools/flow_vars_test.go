package tools

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

// The declaration is merged, not replaced: a name that this call does not mention keeps its type / default, and remove only
// drops the names it lists.
func TestUpdateFlowVarsMerges(t *testing.T) {
	fk := &fakeFlows{detail: &FlowDetail{
		FlowInfo: FlowInfo{ID: "f1", Name: "demo"},
		FlowVars: json.RawMessage(`{"total":{"type":"number","default":"0","description":"running total"}}`),
	}}
	out, err := (&updateFlowVarsTool{}).Execute(context.Background(), &Context{Flows: fk}, map[string]any{
		"flow":   "demo",
		"set":    map[string]any{"report": map[string]any{"type": "object", "description": "quarterly"}},
		"remove": []any{},
	})
	if err != nil {
		t.Fatalf("update_flow_vars = %v", err)
	}
	var stored map[string]map[string]any
	if err := json.Unmarshal(fk.updatedVars, &stored); err != nil {
		t.Fatalf("stored flow_vars = %s: %v", fk.updatedVars, err)
	}
	if stored["total"]["type"] != "number" || stored["total"]["default"] != "0" {
		t.Errorf("total = %#v, want the untouched declaration", stored["total"])
	}
	if stored["report"]["type"] != "object" {
		t.Errorf("report = %#v, want the new declaration", stored["report"])
	}
	if names, _ := out.(map[string]any)["flow_vars"].([]string); strings.Join(names, ",") != "report,total" {
		t.Errorf("returned names = %v, want report,total (sorted)", names)
	}
}

// remove deletes by name and leaves the rest alone.
func TestUpdateFlowVarsRemoves(t *testing.T) {
	fk := &fakeFlows{detail: &FlowDetail{
		FlowInfo: FlowInfo{ID: "f1", Name: "demo"},
		FlowVars: json.RawMessage(`{"total":{"type":"number"},"report":{"type":"object"}}`),
	}}
	if _, err := (&updateFlowVarsTool{}).Execute(context.Background(), &Context{Flows: fk}, map[string]any{
		"flow":   "demo",
		"remove": []any{"total"},
	}); err != nil {
		t.Fatalf("update_flow_vars = %v", err)
	}
	var stored map[string]any
	if err := json.Unmarshal(fk.updatedVars, &stored); err != nil {
		t.Fatalf("stored flow_vars = %s: %v", fk.updatedVars, err)
	}
	if _, still := stored["total"]; still {
		t.Errorf("stored = %s, want total removed", fk.updatedVars)
	}
	if _, ok := stored["report"]; !ok {
		t.Errorf("stored = %s, want report kept", fk.updatedVars)
	}
}

// The same name in both set and remove has no defined outcome, and a type the runtime does not know would initialise as a
// string zero value while reading as something else - both are refused before anything is written.
func TestUpdateFlowVarsRefusesBadInput(t *testing.T) {
	fk := &fakeFlows{detail: &FlowDetail{FlowInfo: FlowInfo{ID: "f1", Name: "demo"}, FlowVars: json.RawMessage(`{}`)}}
	if _, err := (&updateFlowVarsTool{}).Execute(context.Background(), &Context{Flows: fk}, map[string]any{
		"flow":   "demo",
		"set":    map[string]any{"total": map[string]any{"type": "number"}},
		"remove": []any{"total"},
	}); err == nil || !strings.Contains(err.Error(), "both set and remove") {
		t.Fatalf("err = %v, want a both-in-one-call refusal", err)
	}
	if _, err := (&updateFlowVarsTool{}).Execute(context.Background(), &Context{Flows: fk}, map[string]any{
		"flow": "demo",
		"set":  map[string]any{"total": map[string]any{"type": "decimal"}},
	}); err == nil || !strings.Contains(err.Error(), "does not know") {
		t.Fatalf("err = %v, want an unknown-type refusal", err)
	}
	if fk.updatedVars != nil {
		t.Errorf("nothing must be written on a refusal, got %s", fk.updatedVars)
	}
}

// A targets row that still writes a removed / never-declared name is reported: the write itself already fails the run with
// `var`, and this is the only moment the declaration and the diagram are visible together.
func TestUpdateFlowVarsWarnsAboutOrphanTargets(t *testing.T) {
	diagram := json.RawMessage(`{"nodes":[
		{"id":"1","type":"start"},
		{"id":"2","type":"code","data":{"config":{"code":{"script":"return {}"},"targets":{"sum":{"source_type":"flow","source_key":"sum"}}}}}
	],"edges":[{"id":"e1","source":"1","target":"2"}]}`)
	fk := &fakeFlows{detail: &FlowDetail{FlowInfo: FlowInfo{ID: "f1", Name: "demo"}, Diagram: diagram, FlowVars: json.RawMessage(`{}`)}}
	out, err := (&updateFlowVarsTool{}).Execute(context.Background(), &Context{Flows: fk}, map[string]any{
		"flow": "demo",
		"set":  map[string]any{"other": map[string]any{"type": "number"}},
	})
	if err != nil {
		t.Fatalf("update_flow_vars = %v", err)
	}
	warnings, _ := out.(map[string]any)["warnings"].([]string)
	if len(warnings) == 0 || !strings.Contains(warnings[0], "sum") {
		t.Fatalf("warnings = %v, want the orphaned targets row named", warnings)
	}
}

// The env-var declaration reaches the agent as a projection: names and metadata, never a value, in any type. A value in a tool
// result is a value in the transcript, and the agent only needs the names to wire source_type=env.
func TestFlowEnvVarsProjectionDropsValues(t *testing.T) {
	raw := json.RawMessage(`{"API_TOKEN":{"type":"secret","description":"ci token","value":"s3cr3t"},"REGION":{"type":"string","value":""}}`)
	got := FlowEnvVarsProjection(raw)
	if strings.Contains(string(got), "s3cr3t") {
		t.Fatalf("projection = %s, must not carry a value", got)
	}
	var decl map[string]map[string]any
	if err := json.Unmarshal(got, &decl); err != nil {
		t.Fatalf("projection = %s: %v", got, err)
	}
	if decl["API_TOKEN"]["type"] != "secret" || decl["API_TOKEN"]["description"] != "ci token" || decl["API_TOKEN"]["has_value"] != true {
		t.Errorf("API_TOKEN = %#v, want type / description / has_value kept", decl["API_TOKEN"])
	}
	if decl["REGION"]["has_value"] != false {
		t.Errorf("REGION = %#v, want has_value=false for an empty value", decl["REGION"])
	}
	if names := envVarNames(got); len(names) != 2 || !names["API_TOKEN"] || !names["REGION"] {
		t.Errorf("envVarNames = %v, want both names", names)
	}
	if string(FlowEnvVarsProjection(json.RawMessage("{}"))) != "{}" {
		t.Errorf("an empty declaration must project to {}, got %s", FlowEnvVarsProjection(json.RawMessage("{}")))
	}
	if envVarNames(nil) != nil {
		t.Errorf("an unknown declaration must stay nil, got %v", envVarNames(nil))
	}
}
