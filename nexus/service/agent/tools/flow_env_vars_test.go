package tools

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

// envVarDetail is a saved flow whose env_vars projection already declares two variables.
func envVarDetail(diagram string) *FlowDetail {
	d := &FlowDetail{
		FlowInfo: FlowInfo{ID: "f1", Name: "demo"},
		EnvVars: json.RawMessage(`{
			"API_TOKEN": {"type":"secret","description":"ci token","has_value":true},
			"RETRIES":   {"type":"number","description":"retry count","has_value":true}
		}`),
		FlowVars: json.RawMessage(`{}`),
	}
	if diagram != "" {
		d.Diagram = json.RawMessage(diagram)
	}
	return d
}

// set merges by name: a name it does not mention is not in the patch at all (the repository keeps the stored entry), an entry
// without a value keeps the stored one, and the receipt is a projection - a value must never be echoed back.
func TestUpdateFlowEnvVarsSetMerges(t *testing.T) {
	fk := &fakeFlows{detail: envVarDetail("")}
	out, err := (&updateFlowEnvVarsTool{}).Execute(context.Background(), &Context{Flows: fk}, map[string]any{
		"flow": "demo",
		"set": map[string]any{
			"REGION":    map[string]any{"type": "string", "value": "eu-west-1", "description": "deploy region"},
			"API_TOKEN": map[string]any{"description": "ci token (rotated)"},
		},
	})
	if err != nil {
		t.Fatalf("update_flow_env_vars = %v", err)
	}

	var sent map[string]map[string]any
	if err := json.Unmarshal(fk.updatedEnvSet, &sent); err != nil {
		t.Fatalf("sent set = %s: %v", fk.updatedEnvSet, err)
	}
	if len(sent) != 2 {
		t.Errorf("sent = %s, want only the two names that were touched", fk.updatedEnvSet)
	}
	if _, has := sent["API_TOKEN"]["value"]; has {
		t.Errorf("API_TOKEN = %#v, want no value key (the stored one is kept)", sent["API_TOKEN"])
	}
	if sent["REGION"]["value"] != "eu-west-1" {
		t.Errorf("REGION = %#v, want the supplied value", sent["REGION"])
	}
	if len(fk.updatedEnvRemove) != 0 {
		t.Errorf("remove = %v, want none", fk.updatedEnvRemove)
	}

	res, _ := out.(map[string]any)
	receipt, _ := json.Marshal(res["env_vars"])
	if strings.Contains(string(receipt), "eu-west-1") {
		t.Fatalf("receipt = %s, must not carry a value", receipt)
	}
	decl, _ := res["env_vars"].(map[string]map[string]any)
	if decl["API_TOKEN"]["has_value"] != true || decl["API_TOKEN"]["type"] != "secret" {
		t.Errorf("API_TOKEN = %#v, want the stored projection kept (secret, has_value)", decl["API_TOKEN"])
	}
	if decl["REGION"]["has_value"] != true {
		t.Errorf("REGION = %#v, want has_value from the supplied value", decl["REGION"])
	}
	if names, _ := res["names"].([]string); strings.Join(names, ",") != "API_TOKEN,REGION,RETRIES" {
		t.Errorf("names = %v, want all three sorted", names)
	}
}

// Removing a name the diagram still reads is reported: the input row now fails with `config`, which bypasses on_error.
func TestUpdateFlowEnvVarsRemoveWarnsAboutInputs(t *testing.T) {
	diagram := `{"nodes":[
		{"id":"1","type":"start"},
		{"id":"2","type":"code","data":{"config":{"code":{"script":"return {}"},"inputs":{"token":{"source_type":"env","source_key":"API_TOKEN"}}}}}
	],"edges":[{"id":"e1","source":"1","target":"2"}]}`
	fk := &fakeFlows{detail: envVarDetail(diagram)}
	out, err := (&updateFlowEnvVarsTool{}).Execute(context.Background(), &Context{Flows: fk}, map[string]any{
		"flow":   "demo",
		"remove": []any{"API_TOKEN"},
	})
	if err != nil {
		t.Fatalf("update_flow_env_vars = %v", err)
	}
	res, _ := out.(map[string]any)
	warnings, _ := res["warnings"].([]string)
	if len(warnings) == 0 || !strings.Contains(warnings[0], "API_TOKEN") {
		t.Fatalf("warnings = %v, want the orphaned input row named", warnings)
	}
	decl, _ := res["env_vars"].(map[string]map[string]any)
	if _, still := decl["API_TOKEN"]; still {
		t.Errorf("env_vars = %v, want API_TOKEN removed", decl)
	}
}

// The tool refuses what the runtime would only report much later (an unknown type, an unparseable number, a duplicate in
// set and remove) and writes nothing on a refusal.
func TestUpdateFlowEnvVarsRefusesBadInput(t *testing.T) {
	cases := []struct {
		name string
		args map[string]any
		want string
	}{
		{"unknown type", map[string]any{"flow": "demo", "set": map[string]any{"A": map[string]any{"type": "decimal"}}}, "does not know"},
		{"number does not parse", map[string]any{"flow": "demo", "set": map[string]any{"A": map[string]any{"type": "number", "value": "many"}}}, "does not parse"},
		{"both set and remove", map[string]any{"flow": "demo", "set": map[string]any{"A": map[string]any{"type": "string"}}, "remove": []any{"A"}}, "both set and remove"},
		{"name with whitespace", map[string]any{"flow": "demo", "set": map[string]any{"API TOKEN": map[string]any{"type": "string"}}}, "whitespace"},
		{"nothing to do", map[string]any{"flow": "demo"}, "at least one of set / remove"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fk := &fakeFlows{detail: envVarDetail("")}
			_, err := (&updateFlowEnvVarsTool{}).Execute(context.Background(), &Context{Flows: fk}, tc.args)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
			if fk.updatedEnvSet != nil || fk.updatedEnvRemove != nil {
				t.Errorf("nothing must be written on a refusal, got set=%s remove=%v", fk.updatedEnvSet, fk.updatedEnvRemove)
			}
		})
	}
}

// An entry without a type keeps the stored one, and a JSON number is accepted for a value (env_vars stores strings, and "0" is
// what the console writes).
func TestUpdateFlowEnvVarsKeepsStoredTypeAndFormatsNumbers(t *testing.T) {
	fk := &fakeFlows{detail: envVarDetail("")}
	out, err := (&updateFlowEnvVarsTool{}).Execute(context.Background(), &Context{Flows: fk}, map[string]any{
		"flow": "demo",
		"set": map[string]any{
			"RETRIES": map[string]any{"description": "retry count (max 32)"},
			"TIMEOUT": map[string]any{"type": "number", "value": float64(30)},
		},
	})
	if err != nil {
		t.Fatalf("update_flow_env_vars = %v", err)
	}
	// No value key means "kept", so the receipt must still say the variable has one - for every type, not only secret.
	decl, _ := out.(map[string]any)["env_vars"].(map[string]map[string]any)
	if decl["RETRIES"]["has_value"] != true {
		t.Errorf("RETRIES = %#v, want has_value kept from the stored declaration", decl["RETRIES"])
	}
	var sent map[string]map[string]any
	if err := json.Unmarshal(fk.updatedEnvSet, &sent); err != nil {
		t.Fatalf("sent set = %s: %v", fk.updatedEnvSet, err)
	}
	if sent["RETRIES"]["type"] != "number" {
		t.Errorf("RETRIES = %#v, want the stored type kept", sent["RETRIES"])
	}
	if _, has := sent["RETRIES"]["value"]; has {
		t.Errorf("RETRIES = %#v, want no value key", sent["RETRIES"])
	}
	if sent["TIMEOUT"]["value"] != "30" {
		t.Errorf("TIMEOUT = %#v, want the formatted number", sent["TIMEOUT"])
	}
}
