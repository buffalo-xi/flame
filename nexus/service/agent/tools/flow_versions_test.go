package tools

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

// versionFixture is a saved workflow with something to act on. The production pointer is derived from the same list, the
// way the repository reads both from the is_current row: a fixture whose history says v2 is live must not also report
// "nothing released".
func versionFixture(list []FlowVersionInfo) *fakeFlows {
	f := &fakeFlows{detail: envVarDetail(""), versionList: list}
	for _, v := range list {
		if v.Current {
			f.versionCurrent = v.Version
		}
	}
	return f
}

// withVersionSwitches stubs both version switches for one test.
func withVersionSwitches(t *testing.T, write, publish bool) {
	t.Helper()
	prevWrite, prevPublish := writeVersionsAllowed, publishVersionsAllowed
	writeVersionsAllowed = func(string) bool { return write }
	publishVersionsAllowed = func(string) bool { return publish }
	t.Cleanup(func() { writeVersionsAllowed, publishVersionsAllowed = prevWrite, prevPublish })
}

// The read tools are an ordinary group; the five write tools stay supervisor-only.
func TestVersionToolsSplitReadAndWrite(t *testing.T) {
	withVersionSwitches(t, true, true)
	for _, name := range []string{"list_flow_versions", "read_flow_version"} {
		tool, ok := Get(name)
		if !ok {
			t.Fatalf("%s is not registered", name)
		}
		if tool.Meta().Category != CategoryFlowVersionRead || IsSupervisorOnlyTool(name) {
			t.Errorf("%s must be in ordinary read group %q", name, CategoryFlowVersionRead)
		}
	}
	for _, name := range []string{"release_flow_version", "rollback_flow_version",
		"unrelease_flow_version", "apply_flow_version", "delete_flow_version"} {
		tool, ok := Get(name)
		if !ok {
			t.Fatalf("%s is not registered", name)
		}
		if tool.Meta().Category != CategoryFlowVersion || !IsSupervisorOnlyTool(name) {
			t.Errorf("%s is not gated as a flow-version write tool", name)
		}
		if _, err := ExecuteTool(context.Background(), &Context{
			Schema: "t0", AgentName: "poet", IsSupervisor: false, Flows: versionFixture(nil),
		}, name, map[string]any{"flow": "demo", "version": 1}); err == nil || !strings.Contains(err.Error(), "supervisor") {
			t.Errorf("%s: err = %v, want a supervisor permission error", name, err)
		}
	}
}

// The list is the index the other five depend on: it must say which version production runs, whether the draft has moved
// on, and say "none" rather than "0" when nothing is released.
func TestListFlowVersions(t *testing.T) {
	fk := versionFixture([]FlowVersionInfo{
		{Version: 3, Note: "latest"},
		{Version: 2, Current: true, Note: "live"},
	})
	fk.versionDraft = true
	out, err := (&listFlowVersionsTool{}).Execute(context.Background(), &Context{Schema: "t0", Flows: fk}, map[string]any{"flow": "demo"})
	if err != nil {
		t.Fatalf("list_flow_versions = %v", err)
	}
	res, _ := out.(map[string]any)
	if res["current"] != 2 {
		t.Errorf("current = %v, want 2", res["current"])
	}
	// The draft differs from v2: without this flag the model has to run read_flow and diff it against the released copy
	// by hand, which is exactly what the skill doc promises it does not have to do.
	if res["draft_changed"] != true {
		t.Errorf("draft_changed = %v, want true", res["draft_changed"])
	}
	if versions, _ := res["versions"].([]FlowVersionInfo); len(versions) != 2 {
		t.Errorf("versions = %v, want both", res["versions"])
	}

	empty, err := (&listFlowVersionsTool{}).Execute(context.Background(), &Context{Schema: "t0", Flows: versionFixture(nil)}, map[string]any{"flow": "demo"})
	if err != nil {
		t.Fatalf("list_flow_versions = %v", err)
	}
	emptyRes, _ := empty.(map[string]any)
	if got := emptyRes["current"]; got != nil {
		t.Errorf("current = %v, want null when nothing is released", got)
	}
	// Nothing released -> nothing to be "changed" from: a true here would read as "a release is pending" and hide the
	// more important "no released version yet".
	if emptyRes["draft_changed"] != false {
		t.Errorf("draft_changed = %v, want false when nothing is released", emptyRes["draft_changed"])
	}
}

// read_flow_version is the read that makes "what does production run" answerable: it must return the frozen copy whole and
// leave the draft alone - the reason it exists next to apply_flow_version, which loads the same content into the draft.
func TestReadFlowVersionIsWholeAndReadOnly(t *testing.T) {
	withVersionSwitches(t, false, false) // neither switch: reading is ungated
	fk := versionFixture([]FlowVersionInfo{{Version: 2, Current: true}})
	draftBefore := fk.detail
	fk.versionDef = &FlowVersionDefinition{
		Version:      2,
		Current:      true,
		Note:         "live",
		Name:         "demo", // the frozen name, not the entity's current one
		Diagram:      json.RawMessage(`{"nodes":[{"id":"1"}]}`),
		FlowVars:     json.RawMessage(`{}`),
		EnvVars:      json.RawMessage(`{"region":{"type":"string","has_value":true}}`),
		Timeout:      60,
		MaxExecCount: 3,
	}
	out, err := (&readFlowVersionTool{}).Execute(context.Background(), &Context{Schema: "t0", Flows: fk}, map[string]any{
		"flow": "demo", "version": 2,
	})
	if err != nil {
		t.Fatalf("read_flow_version = %v", err)
	}
	res, _ := out.(map[string]any)
	def, ok := res["definition"].(*FlowVersionDefinition)
	if !ok {
		t.Fatalf("definition = %v, want the frozen version", res["definition"])
	}
	if def.Version != 2 || def.Note != "live" || def.Timeout != 60 || def.MaxExecCount != 3 {
		t.Errorf("definition = %+v, want the whole frozen header and limits", def)
	}
	if !strings.Contains(string(def.Diagram), `"nodes"`) || len(def.FlowVars) == 0 {
		t.Errorf("definition = %+v, want the diagram and the variable declaration", def)
	}
	// The draft has to survive a read: sharing a pointer would let a later write-through edit the "released" copy.
	if fk.detail != draftBefore || fk.appliedVer != 0 {
		t.Error("read_flow_version touched the draft: it must only read")
	}
}

// A missing version is reported as itself, not as a generic failure: the caller may have mistyped the number.
func TestReadFlowVersionMissingVersion(t *testing.T) {
	withVersionSwitches(t, true, true)
	fk := versionFixture(nil)
	if _, err := (&readFlowVersionTool{}).Execute(context.Background(), &Context{Schema: "t0", Flows: fk}, map[string]any{
		"flow": "demo", "version": 7,
	}); err == nil || !strings.Contains(err.Error(), "v7") {
		t.Fatalf("err = %v, want an error naming v7", err)
	}
	// 0 would address nothing, so it is refused before any read happens.
	if _, err := (&readFlowVersionTool{}).Execute(context.Background(), &Context{Schema: "t0", Flows: fk}, map[string]any{
		"flow": "demo",
	}); err == nil || !strings.Contains(err.Error(), "list_flow_versions") {
		t.Fatalf("err = %v, want a version-required error", err)
	}
}

// Release says what production was on before: the caller has to be able to tell whether this was the first release.
func TestReleaseFlowVersionReceipt(t *testing.T) {
	withVersionSwitches(t, true, true)
	fk := versionFixture([]FlowVersionInfo{{Version: 3, Current: true}})
	fk.released = &FlowVersionInfo{Version: 4, Current: true}
	out, err := (&releaseFlowVersionTool{}).Execute(context.Background(), &Context{Schema: "t0", Flows: fk}, map[string]any{
		"flow": "demo", "note": "fix the region",
	})
	if err != nil {
		t.Fatalf("release_flow_version = %v", err)
	}
	if fk.releasedNote != "fix the region" {
		t.Errorf("note = %q, want it passed to the history", fk.releasedNote)
	}
	res, _ := out.(map[string]any)
	if res["version"] != 4 || res["previous_version"] != 3 {
		t.Errorf("receipt = %v, want v4 coming from v3", res)
	}
}

// The production switch is what stands between the model and a live change; off must refuse before anything is written.
func TestPublishSwitchRefusesReleaseRollbackUnrelease(t *testing.T) {
	withVersionSwitches(t, true, false)
	cases := map[string]struct {
		tool  Tool
		args  map[string]any
		wrote func(*fakeFlows) bool
	}{
		"release":   {&releaseFlowVersionTool{}, map[string]any{"flow": "demo"}, func(f *fakeFlows) bool { return f.releasedNote != "" }},
		"rollback":  {&rollbackFlowVersionTool{}, map[string]any{"flow": "demo", "version": 2}, func(f *fakeFlows) bool { return f.rolledBackTo != 0 }},
		"unrelease": {&unreleaseFlowVersionTool{}, map[string]any{"flow": "demo"}, func(f *fakeFlows) bool { return f.unreleased }},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			fk := versionFixture(nil)
			_, err := tc.tool.Execute(context.Background(), &Context{Schema: "t0", Flows: fk}, tc.args)
			if err == nil || !strings.Contains(err.Error(), "Settings") {
				t.Fatalf("err = %v, want a refusal naming the switch", err)
			}
			if tc.wrote(fk) {
				t.Error("nothing must be written when the publish switch is off")
			}
		})
	}
}

// The draft switch gates apply / delete, and the publish switch does not cover them.
func TestWriteSwitchGatesApplyAndDelete(t *testing.T) {
	withVersionSwitches(t, false, true)
	fk := versionFixture(nil)
	ctx := context.Background()
	if _, err := (&applyFlowVersionTool{}).Execute(ctx, &Context{Schema: "t0", Flows: fk}, map[string]any{"flow": "demo", "version": 2}); err == nil ||
		!strings.Contains(err.Error(), "Settings") {
		t.Fatalf("apply err = %v, want a refusal", err)
	}
	if _, err := (&deleteFlowVersionTool{}).Execute(ctx, &Context{Schema: "t0", Flows: fk}, map[string]any{"flow": "demo", "version": 2}); err == nil ||
		!strings.Contains(err.Error(), "Settings") {
		t.Fatalf("delete err = %v, want a refusal", err)
	}
	if fk.appliedVer != 0 || fk.deletedVer != 0 {
		t.Errorf("applied = %d, deleted = %d, want nothing written", fk.appliedVer, fk.deletedVer)
	}

	withVersionSwitches(t, true, false)
	if _, err := (&applyFlowVersionTool{}).Execute(ctx, &Context{Schema: "t0", Flows: fk}, map[string]any{"flow": "demo", "version": 2}); err != nil {
		t.Fatalf("apply with the write switch on = %v", err)
	}
	if fk.appliedVer != 2 {
		t.Errorf("applied = %d, want 2", fk.appliedVer)
	}
}

// A refused delete (the current version) reaches the caller with its own reason, not as a generic failure.
func TestDeleteCurrentVersionErrorPassesThrough(t *testing.T) {
	withVersionSwitches(t, true, true)
	fk := versionFixture(nil)
	fk.versionErr = errors.New("the current version cannot be deleted: switch production to another version first")
	_, err := (&deleteFlowVersionTool{}).Execute(context.Background(), &Context{Schema: "t0", Flows: fk}, map[string]any{"flow": "demo", "version": 3})
	if err == nil || !strings.Contains(err.Error(), "switch production") {
		t.Fatalf("err = %v, want the repository reason", err)
	}
}

// A version number is mandatory for the three tools that take one: 0 would silently address nothing.
func TestVersionNumberIsRequired(t *testing.T) {
	withVersionSwitches(t, true, true)
	cases := map[string]Tool{
		"rollback": &rollbackFlowVersionTool{},
		"apply":    &applyFlowVersionTool{},
		"delete":   &deleteFlowVersionTool{},
	}
	for name, tool := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := tool.Execute(context.Background(), &Context{Schema: "t0", Flows: versionFixture(nil)}, map[string]any{"flow": "demo"})
			if err == nil || !strings.Contains(err.Error(), "list_flow_versions") {
				t.Fatalf("err = %v, want a version-required error", err)
			}
		})
	}
}

// An unknown workflow is reported in the caller's words, and no version call is made.
func TestVersionToolUnknownFlow(t *testing.T) {
	withVersionSwitches(t, true, true)
	fk := &fakeFlows{} // no detail = Find returns nil
	_, err := (&listFlowVersionsTool{}).Execute(context.Background(), &Context{Schema: "t0", Flows: fk}, map[string]any{"flow": "nope"})
	if err == nil || !strings.Contains(err.Error(), "list_flows") {
		t.Fatalf("err = %v, want a not-found hint", err)
	}
}
