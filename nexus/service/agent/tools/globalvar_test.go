package tools

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"flame/nexus/shared/globalvars"
	globalvarsrepo "flame/nexus/shared/repository/globalvars"
)

// The global variable list belongs to the management surface: the category must be flow-admin and the execution layer must only
// let the super agent through.
func TestListGlobalVarsToolIsSupervisorOnly(t *testing.T) {
	tool, ok := Get("list_global_vars")
	if !ok {
		t.Fatal("list_global_vars is not registered")
	}
	m := tool.Meta()
	if m.Category != CategoryFlowAdmin {
		t.Errorf("category = %q, want %q", m.Category, CategoryFlowAdmin)
	}
	if !IsSupervisorOnlyTool("list_global_vars") {
		t.Error("list_global_vars should be classified as super-agent only")
	}
	if strings.TrimSpace(m.Description) == "" {
		t.Error("the description must not be empty: the model relies on it to decide when to look things up")
	}
	if m.Parameters == nil {
		t.Error("the parameter schema must not be empty")
	}
}

// A non-super agent must be refused by the execution layer even if it writes the tool name by hand.
func TestListGlobalVarsRejectedForNonSupervisor(t *testing.T) {
	_, err := ExecuteTool(context.Background(), &Context{
		Schema: "t0", AgentName: "poet", IsSupervisor: false,
	}, "list_global_vars", map[string]any{})
	if err == nil {
		t.Fatal("a non-super agent must not be able to run list_global_vars")
	}
	if !strings.Contains(err.Error(), "supervisor") {
		t.Fatalf("the error should say it is a permission problem, got: %v", err)
	}
}

// read_global_var is the point read of the same surface, so it carries the same category and the same permission.
func TestReadGlobalVarToolIsSupervisorOnly(t *testing.T) {
	tool, ok := Get("read_global_var")
	if !ok {
		t.Fatal("read_global_var is not registered")
	}
	m := tool.Meta()
	if m.Category != CategoryFlowAdmin {
		t.Errorf("category = %q, want %q", m.Category, CategoryFlowAdmin)
	}
	if !IsSupervisorOnlyTool("read_global_var") {
		t.Error("read_global_var should be classified as super-agent only")
	}
	if strings.TrimSpace(m.Description) == "" {
		t.Error("the description must not be empty: the model relies on it to decide when to read a value")
	}
	if _, err := ExecuteTool(context.Background(), &Context{
		Schema: "t0", AgentName: "poet", IsSupervisor: false,
	}, "read_global_var", map[string]any{"name": "DB_HOST"}); err == nil || !strings.Contains(err.Error(), "supervisor") {
		t.Fatalf("err = %v, want a supervisor permission error", err)
	}
}

// The write tool is on the same surface: a non-super agent must not reach it even by name.
func TestUpdateGlobalVarIsSupervisorOnly(t *testing.T) {
	if _, ok := Get("update_global_var"); !ok {
		t.Fatal("update_global_var is not registered")
	}
	if !IsSupervisorOnlyTool("update_global_var") {
		t.Error("update_global_var should be classified as super-agent only")
	}
	withWriteSwitch(t, true)
	_, err := ExecuteTool(context.Background(), &Context{
		Schema: "t0", AgentName: "poet", IsSupervisor: false, GlobalVars: &fakeGlobalVars{},
	}, "update_global_var", map[string]any{"name": "DB_HOST", "value": "x"})
	if err == nil || !strings.Contains(err.Error(), "supervisor") {
		t.Fatalf("err = %v, want a supervisor permission error", err)
	}
}

// A secret is withheld by default: the list stays value-free, and a point read has to opt in, which also tells the caller
// where the value is about to end up.
func TestGlobalVarViewWithholdsSecretByDefault(t *testing.T) {
	secret := &globalvarsrepo.GlobalVar{Name: "CRM_TOKEN", Kind: globalvarsrepo.KindSecret, Value: "sk-live", Description: "crm"}
	out := globalVarView(secret, false)
	if _, has := out["value"]; has {
		t.Fatalf("out = %v, a secret must be withheld by default", out)
	}
	if out["withheld"] != true || out["has_value"] != true || out["kind"] != "secret" {
		t.Errorf("out = %v, want withheld + has_value + kind", out)
	}
	if notes, _ := out["notes"].([]string); len(notes) < 2 || !strings.Contains(notes[1], "include_secret") {
		t.Errorf("notes = %v, want the opt-in hint", out["notes"])
	}

	opened := globalVarView(secret, true)
	if opened["value"] != "sk-live" {
		t.Fatalf("opened = %v, want the value with include_secret", opened)
	}
	if _, withheld := opened["withheld"]; withheld {
		t.Errorf("opened = %v, must not be marked withheld", opened)
	}
}

// fakeGlobalVars records the write surface calls; the reference scan and the encryption live below it.
type fakeGlobalVars struct {
	upserts []GlobalVarInput
	deletes []struct {
		name  string
		force bool
	}
	deleteResult *GlobalVarDeleteResult
	info         *GlobalVarInfo
	err          error
}

func (f *fakeGlobalVars) Upsert(_ context.Context, in GlobalVarInput) (*GlobalVarInfo, error) {
	f.upserts = append(f.upserts, in)
	if f.err != nil {
		return nil, f.err
	}
	if f.info != nil {
		return f.info, nil
	}
	return &GlobalVarInfo{Name: in.Name, Kind: in.Kind, Description: in.Description}, nil
}

func (f *fakeGlobalVars) Delete(_ context.Context, name string, force bool) (*GlobalVarDeleteResult, error) {
	f.deletes = append(f.deletes, struct {
		name  string
		force bool
	}{name, force})
	if f.err != nil {
		return nil, f.err
	}
	if f.deleteResult != nil {
		return f.deleteResult, nil
	}
	return &GlobalVarDeleteResult{Deleted: true}, nil
}

// withWriteSwitch stubs the tenant switch for one test, so the tool can be exercised without platform.tenant_settings.
func withWriteSwitch(t *testing.T, allowed bool) {
	t.Helper()
	prev := writeGlobalVarsAllowed
	writeGlobalVarsAllowed = func(string) bool { return allowed }
	t.Cleanup(func() { writeGlobalVarsAllowed = prev })
}

// The tenant switch is the only thing standing between the model and a tenant-wide write, so "off" must refuse before
// anything reaches the manager.
func TestUpdateGlobalVarRefusedWhenSwitchOff(t *testing.T) {
	withWriteSwitch(t, false)
	fk := &fakeGlobalVars{}
	_, err := (&updateGlobalVarTool{}).Execute(context.Background(), &Context{Schema: "t0", GlobalVars: fk}, map[string]any{
		"name": "DB_HOST", "kind": "text", "value": "db.internal",
	})
	if err == nil || !strings.Contains(err.Error(), "Settings") {
		t.Fatalf("err = %v, want a refusal that names the switch", err)
	}
	if len(fk.upserts) != 0 {
		t.Errorf("nothing must be written when the switch is off, got %v", fk.upserts)
	}
}

// A set passes the value through as optional (absent = keep), never echoes it back, and flags the secret caveat.
func TestUpdateGlobalVarSet(t *testing.T) {
	withWriteSwitch(t, true)
	fk := &fakeGlobalVars{info: &GlobalVarInfo{Name: "CRM_TOKEN", Kind: "secret", HasValue: true}}
	out, err := (&updateGlobalVarTool{}).Execute(context.Background(), &Context{Schema: "t0", GlobalVars: fk}, map[string]any{
		"name": "CRM_TOKEN", "kind": "secret", "value": "sk-live", "description": "crm",
	})
	if err != nil {
		t.Fatalf("update_global_var = %v", err)
	}
	if len(fk.upserts) != 1 || fk.upserts[0].Value == nil || *fk.upserts[0].Value != "sk-live" {
		t.Fatalf("upserts = %#v, want the secret value passed through", fk.upserts)
	}
	receipt, _ := json.Marshal(out)
	if strings.Contains(string(receipt), "sk-live") {
		t.Fatalf("receipt = %s, must not echo the value", receipt)
	}
	res, _ := out.(map[string]any)
	if res["has_value"] != true {
		t.Errorf("has_value = %v, want true", res["has_value"])
	}
	notes, _ := res["notes"].([]string)
	joined := strings.Join(notes, " | ")
	if !strings.Contains(joined, "tenant") || !strings.Contains(joined, "include_secret") {
		t.Errorf("notes = %v, want the blast radius and the secret hint", notes)
	}
}

// A value key that is absent stays absent, which is what makes the manager keep the stored value.
func TestUpdateGlobalVarOmitsValue(t *testing.T) {
	withWriteSwitch(t, true)
	fk := &fakeGlobalVars{}
	if _, err := (&updateGlobalVarTool{}).Execute(context.Background(), &Context{Schema: "t0", GlobalVars: fk}, map[string]any{
		"name": "DB_HOST", "description": "primary database",
	}); err != nil {
		t.Fatalf("update_global_var = %v", err)
	}
	if len(fk.upserts) != 1 || fk.upserts[0].Value != nil {
		t.Fatalf("upserts = %#v, want a nil value", fk.upserts)
	}
	if fk.upserts[0].Kind != "" {
		t.Errorf("kind = %q, want it left to the manager (stored kind, else text)", fk.upserts[0].Kind)
	}
}

// A referenced variable is not deleted unless force is set; the refusal names the sites so the caller can quote them.
func TestUpdateGlobalVarDeleteRefusedWhenReferenced(t *testing.T) {
	withWriteSwitch(t, true)
	fk := &fakeGlobalVars{deleteResult: &GlobalVarDeleteResult{
		References: []globalvars.UsageHit{{Kind: "flow", Name: "nightly-sync"}, {Kind: "agent_doc", Name: "t0/agents/main/AGENT.md"}},
	}}
	_, err := (&updateGlobalVarTool{}).Execute(context.Background(), &Context{Schema: "t0", GlobalVars: fk}, map[string]any{
		"name": "DB_HOST", "delete": true,
	})
	if err == nil {
		t.Fatal("a referenced variable must not be deleted without force")
	}
	for _, want := range []string{"nightly-sync", "AGENT.md", "force=true"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("err = %v, want it to mention %q", err, want)
		}
	}
}

// force skips the scan and the receipt says what happened.
func TestUpdateGlobalVarDeleteForce(t *testing.T) {
	withWriteSwitch(t, true)
	fk := &fakeGlobalVars{}
	out, err := (&updateGlobalVarTool{}).Execute(context.Background(), &Context{Schema: "t0", GlobalVars: fk}, map[string]any{
		"name": "DB_HOST", "delete": true, "force": true,
	})
	if err != nil {
		t.Fatalf("update_global_var = %v", err)
	}
	if len(fk.deletes) != 1 || !fk.deletes[0].force {
		t.Fatalf("deletes = %#v, want force passed through", fk.deletes)
	}
	res, _ := out.(map[string]any)
	if res["name"] != "DB_HOST" || res["deleted"] != true {
		t.Errorf("receipt = %v, want the deletion reported", res)
	}
}

// Deleting a name that does not exist is an error, not a silent success: the model may have mistyped it.
func TestUpdateGlobalVarDeleteMissing(t *testing.T) {
	withWriteSwitch(t, true)
	fk := &fakeGlobalVars{deleteResult: &GlobalVarDeleteResult{Missing: true}}
	_, err := (&updateGlobalVarTool{}).Execute(context.Background(), &Context{Schema: "t0", GlobalVars: fk}, map[string]any{
		"name": "NOPE", "delete": true,
	})
	if err == nil || !strings.Contains(err.Error(), "list_global_vars") {
		t.Fatalf("err = %v, want a not-found error pointing at list_global_vars", err)
	}
}

// The name / kind / value checks happen before the manager, so the error names the argument.
func TestUpdateGlobalVarRejectsBadInput(t *testing.T) {
	withWriteSwitch(t, true)
	cases := []struct {
		name string
		args map[string]any
		want string
	}{
		{"empty name", map[string]any{}, "name must not be empty"},
		{"bad name", map[string]any{"name": "DB HOST"}, "invalid"},
		{"unknown kind", map[string]any{"name": "DB_HOST", "kind": "json"}, "text / secret / number / bool"},
		{"value type", map[string]any{"name": "DB_HOST", "value": true}, "must be a string"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fk := &fakeGlobalVars{}
			_, err := (&updateGlobalVarTool{}).Execute(context.Background(), &Context{Schema: "t0", GlobalVars: fk}, tc.args)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
			if len(fk.upserts) != 0 {
				t.Errorf("nothing must be written, got %v", fk.upserts)
			}
		})
	}
}

// Non-secret values come back without an opt-in, and an unfilled variable still reports has_value=false.
func TestGlobalVarViewReturnsPlainValues(t *testing.T) {
	text := globalVarView(&globalvarsrepo.GlobalVar{Name: "REGION", Kind: globalvarsrepo.KindText, Value: "eu-west-1"}, false)
	if text["value"] != "eu-west-1" {
		t.Errorf("text = %v, want the value", text)
	}
	empty := globalVarView(&globalvarsrepo.GlobalVar{Name: "DB_HOST", Kind: globalvarsrepo.KindText}, false)
	if empty["has_value"] != false {
		t.Errorf("empty = %v, want has_value=false", empty)
	}
	if _, has := empty["value"]; !has {
		t.Errorf("empty = %v, want the (empty) value field on a non-secret", empty)
	}
}
