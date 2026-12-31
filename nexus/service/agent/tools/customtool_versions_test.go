package tools

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
)

// stubCustomToolVersions records what the tools forwarded and returns canned results, so the cases below only test the tool
// layer (argument handling, switches, result shape) - the snapshot transaction has its own tests.
type stubCustomToolVersions struct {
	list       []CustomToolVersionInfo
	current    int
	draft      bool
	released   CustomToolVersionInfo
	previous   int
	unreleaseV int
	warnings   []string
	def        *CustomToolVersionDefinition
	err        error
	called     string
	gotName    string
	gotNote    string
	gotVersion int
	gotFile    string
}

func (s *stubCustomToolVersions) List(_ context.Context, name string) ([]CustomToolVersionInfo, int, bool, error) {
	s.called, s.gotName = "list", name
	return s.list, s.current, s.draft, s.err
}

// ReadVersion records which version / file was asked for; a nil definition stands for "that version does not exist".
func (s *stubCustomToolVersions) ReadVersion(_ context.Context, name string, version int, file string) (*CustomToolVersionDefinition, error) {
	s.called, s.gotName, s.gotVersion, s.gotFile = "read", name, version, file
	if s.err != nil {
		return nil, s.err
	}
	if s.def == nil {
		return nil, fmt.Errorf("v%d does not exist on custom tool %q: call list_custom_tool_versions for the real numbers", version, name)
	}
	return s.def, nil
}

func (s *stubCustomToolVersions) Release(_ context.Context, name, note string) (*CustomToolVersionInfo, int, error) {
	s.called, s.gotName, s.gotNote = "release", name, note
	return &s.released, s.previous, s.err
}

func (s *stubCustomToolVersions) Rollback(_ context.Context, name string, version int) (*CustomToolVersionInfo, error) {
	s.called, s.gotName, s.gotVersion = "rollback", name, version
	return &CustomToolVersionInfo{Version: version, Current: true}, s.err
}

func (s *stubCustomToolVersions) Unrelease(_ context.Context, name string) (int, error) {
	s.called, s.gotName = "unrelease", name
	return s.unreleaseV, s.err
}

func (s *stubCustomToolVersions) Apply(_ context.Context, name string, version int) ([]string, error) {
	s.called, s.gotName, s.gotVersion = "apply", name, version
	return s.warnings, s.err
}

func (s *stubCustomToolVersions) Delete(_ context.Context, name string, version int) error {
	s.called, s.gotName, s.gotVersion = "delete", name, version
	return s.err
}

// newCustomToolVersionCtx is the smallest usable Context: custom tools are always tenant-level, so only the manager is needed.
func newCustomToolVersionCtx(mgr CustomToolVersionsManager) *Context {
	return &Context{
		Schema:             "t0",
		AgentName:          "main",
		AgentID:            "aid",
		IsSupervisor:       true,
		CustomToolVersions: mgr,
	}
}

// A tenant switch that is off must stop the call before the manager is reached, and the sentence must name the switch.
func TestCustomToolVersionToolsRespectTenantSwitches(t *testing.T) {
	allowVersions(t, false)
	mgr := &stubCustomToolVersions{}

	cases := []struct {
		name string
		tool Tool
		args map[string]any
		want string
	}{
		{"release", &releaseCustomToolVersionTool{}, map[string]any{"name": "sum"}, "publish versions"},
		{"rollback", &rollbackCustomToolVersionTool{}, map[string]any{"name": "sum", "version": 1}, "publish versions"},
		{"unrelease", &unreleaseCustomToolVersionTool{}, map[string]any{"name": "sum"}, "publish versions"},
		{"apply", &applyCustomToolVersionTool{}, map[string]any{"name": "sum", "version": 1}, "edit versions"},
		{"delete", &deleteCustomToolVersionTool{}, map[string]any{"name": "sum", "version": 1}, "edit versions"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mgr.called = ""
			_, err := tc.tool.Execute(context.Background(), newCustomToolVersionCtx(mgr), tc.args)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want a message containing %q", err, tc.want)
			}
			if mgr.called != "" {
				t.Fatalf("a refused call reached the manager (%q)", mgr.called)
			}
		})
	}

	// Reading has no switch: list and read must still go through.
	allowVersions(t, true)
	mgr = &stubCustomToolVersions{}
	if _, err := (&listCustomToolVersionsTool{}).Execute(context.Background(), newCustomToolVersionCtx(mgr), map[string]any{"name": "sum"}); err != nil {
		t.Fatalf("list should not be gated by a tenant switch: %v", err)
	}
	if mgr.called != "list" || mgr.gotName != "sum" {
		t.Fatalf("list forwarded (%q, %q)", mgr.called, mgr.gotName)
	}
	mgr = &stubCustomToolVersions{def: &CustomToolVersionDefinition{Version: 1}}
	if _, err := (&readCustomToolVersionTool{}).Execute(context.Background(), newCustomToolVersionCtx(mgr), map[string]any{"name": "sum", "version": 1}); err != nil {
		t.Fatalf("read should not be gated by a tenant switch: %v", err)
	}
	if mgr.called != "read" {
		t.Fatalf("read did not reach the manager (%q)", mgr.called)
	}
}

// The `tool_name` alias the model likes to invent must be normalised onto the canonical `name` before validation.
func TestCustomToolVersionAcceptsToolNameAlias(t *testing.T) {
	allowVersions(t, true)
	mgr := &stubCustomToolVersions{}
	c := newCustomToolVersionCtx(mgr)
	meta := (&listCustomToolVersionsTool{}).Meta()
	args := map[string]any{"tool_name": "sum"}
	normalizeArgs(meta, args)
	if err := validateRequired(meta, args); err != nil {
		t.Fatalf("alias not normalised: %v", err)
	}
	if _, err := (&listCustomToolVersionsTool{}).Execute(context.Background(), c, args); err != nil {
		t.Fatal(err)
	}
	if mgr.gotName != "sum" {
		t.Fatalf("manager got %q, want sum", mgr.gotName)
	}
}

// Release must report the new version, the pointer before it and the note it forwarded (trimmed).
func TestReleaseCustomToolVersionReportsPreviousAndNote(t *testing.T) {
	allowVersions(t, true)
	mgr := &stubCustomToolVersions{released: CustomToolVersionInfo{Version: 3}, previous: 2}

	out, err := (&releaseCustomToolVersionTool{}).Execute(context.Background(), newCustomToolVersionCtx(mgr),
		map[string]any{"name": "sum", "note": "  add the rounding option  "})
	if err != nil {
		t.Fatal(err)
	}
	if mgr.gotNote != "add the rounding option" {
		t.Fatalf("note forwarded as %q, want it trimmed", mgr.gotNote)
	}
	res := out.(map[string]any)
	if res["version"] != 3 || res["current"] != 3 || res["previous_version"] != 2 {
		t.Fatalf("result = %#v, want version/current 3 and previous 2", res)
	}
}

// list reports `current: null` when nothing is released, passes draft_changed through and explains the empty history.
func TestListCustomToolVersionsShape(t *testing.T) {
	mgr := &stubCustomToolVersions{draft: true}
	out, err := (&listCustomToolVersionsTool{}).Execute(context.Background(), newCustomToolVersionCtx(mgr), map[string]any{"name": "sum"})
	if err != nil {
		t.Fatal(err)
	}
	res := out.(map[string]any)
	if res["current"] != nil {
		t.Fatalf("current = %#v, want nil when nothing is released", res["current"])
	}
	if res["draft_changed"] != true {
		t.Fatalf("draft_changed = %#v, want true", res["draft_changed"])
	}
	if _, ok := res["notes"]; !ok {
		t.Fatal("an empty history should carry the one-line explanation")
	}
}

// apply must forward the warnings the manager produced (missing files in the snapshot).
func TestApplyCustomToolVersionForwardsWarnings(t *testing.T) {
	allowVersions(t, true)
	mgr := &stubCustomToolVersions{warnings: []string{"missing file in the snapshot: main.py"}}
	out, err := (&applyCustomToolVersionTool{}).Execute(context.Background(), newCustomToolVersionCtx(mgr),
		map[string]any{"name": "sum", "version": 4})
	if err != nil {
		t.Fatal(err)
	}
	res := out.(map[string]any)
	warnings, ok := res["warnings"].([]string)
	if !ok || len(warnings) != 1 {
		t.Fatalf("warnings = %#v, want the manager's list", res["warnings"])
	}
	if mgr.gotVersion != 4 || res["applied"] != 4 {
		t.Fatalf("version forwarded = %d, applied = %#v", mgr.gotVersion, res["applied"])
	}
}

// v0 is never a real version: the argument must be refused before the manager is reached.
func TestCustomToolVersionRequiresPositiveVersion(t *testing.T) {
	allowVersions(t, true)
	mgr := &stubCustomToolVersions{}
	for _, tool := range []Tool{&rollbackCustomToolVersionTool{}, &applyCustomToolVersionTool{}, &deleteCustomToolVersionTool{}} {
		_, err := tool.Execute(context.Background(), newCustomToolVersionCtx(mgr), map[string]any{"name": "sum", "version": 0})
		if err == nil || !strings.Contains(err.Error(), "positive") {
			t.Fatalf("%T: err = %v, want a positive-version error", tool, err)
		}
	}
	if mgr.called != "" {
		t.Fatalf("a refused call reached the manager (%q)", mgr.called)
	}
}

// read_custom_tool_version returns the frozen contract and body, and says nothing about `configs` (they are runtime
// values, not definition).
func TestReadCustomToolVersionReturnsFrozenDefinition(t *testing.T) {
	allowVersions(t, false) // neither switch: this is a read
	mgr := &stubCustomToolVersions{def: &CustomToolVersionDefinition{
		Version: 3, Current: true, Note: "live", Name: "sum", DisplayName: "Sum",
		Entry: "main.py", TimeoutMS: 60000,
		Files: []VersionFile{{Path: "TOOL.json", Size: 120}, {Path: "main.py", Size: 300}},
		File:  "TOOL.json", Content: `{"name":"sum"}`,
	}}
	out, err := (&readCustomToolVersionTool{}).Execute(context.Background(), newCustomToolVersionCtx(mgr),
		map[string]any{"name": "sum", "version": 3})
	if err != nil {
		t.Fatal(err)
	}
	res := out.(map[string]any)
	def, ok := res["definition"].(*CustomToolVersionDefinition)
	if !ok {
		t.Fatalf("definition = %#v, want the frozen version", res["definition"])
	}
	if def.Version != 3 || def.File != "TOOL.json" || def.Content != `{"name":"sum"}` || def.Entry != "main.py" {
		t.Errorf("definition = %+v, want the whole frozen contract and body", def)
	}
	if len(def.Files) != 2 {
		t.Errorf("files = %v, want the manifest", def.Files)
	}
	if mgr.gotVersion != 3 || mgr.gotFile != "" {
		t.Errorf("forwarded version/file = %d/%q, want 3 and the default entry", mgr.gotVersion, mgr.gotFile)
	}

	if _, err := (&readCustomToolVersionTool{}).Execute(context.Background(), newCustomToolVersionCtx(mgr),
		map[string]any{"name": "sum", "version": 3, "file": "main.py"}); err != nil {
		t.Fatal(err)
	}
	if mgr.gotFile != "main.py" {
		t.Errorf("file forwarded as %q, want it passed through", mgr.gotFile)
	}
}

// A missing version is reported as itself, and v0 is refused before the manager is reached.
func TestReadCustomToolVersionMissingVersion(t *testing.T) {
	allowVersions(t, false)
	mgr := &stubCustomToolVersions{}
	_, err := (&readCustomToolVersionTool{}).Execute(context.Background(), newCustomToolVersionCtx(mgr),
		map[string]any{"name": "sum", "version": 7})
	if err == nil || !strings.Contains(err.Error(), "v7") {
		t.Fatalf("err = %v, want an error naming v7", err)
	}
	mgr.called = ""
	if _, err := (&readCustomToolVersionTool{}).Execute(context.Background(), newCustomToolVersionCtx(mgr),
		map[string]any{"name": "sum"}); err == nil || !strings.Contains(err.Error(), "list_custom_tool_versions") {
		t.Fatalf("err = %v, want a version-required error", err)
	}
	if mgr.called != "" {
		t.Errorf("a refused call reached the manager (%q)", mgr.called)
	}
}

// The read tools are an ordinary group; the five write tools stay supervisor-only.
func TestCustomToolVersionToolsSplitReadAndWrite(t *testing.T) {
	for _, name := range []string{"list_custom_tool_versions", "read_custom_tool_version"} {
		tool, ok := Get(name)
		if !ok || tool.Meta().Category != CategoryCustomToolVersionRead || IsSupervisorOnlyTool(name) {
			t.Errorf("%q must be in ordinary read group %q", name, CategoryCustomToolVersionRead)
		}
	}
	for _, name := range []string{
		"release_custom_tool_version", "rollback_custom_tool_version", "unrelease_custom_tool_version",
		"apply_custom_tool_version", "delete_custom_tool_version",
	} {
		if !IsSupervisorOnlyTool(name) {
			t.Errorf("%q must be super-agent only", name)
		}
	}
}

// A missing manager must be an explicit error, not an empty result.
func TestCustomToolVersionToolsWithoutManager(t *testing.T) {
	allowVersions(t, true)
	c := &Context{}
	for _, tool := range []Tool{&listCustomToolVersionsTool{}, &releaseCustomToolVersionTool{}} {
		_, err := tool.Execute(context.Background(), c, map[string]any{"name": "sum"})
		if err == nil || !strings.Contains(err.Error(), "not available") {
			t.Fatalf("%T: err = %v, want a not-available error", tool, err)
		}
	}
}

// The manager's error must reach the model unchanged (it already carries the "do this next" sentence).
func TestCustomToolVersionToolsPropagateManagerError(t *testing.T) {
	allowVersions(t, true)
	want := errors.New("v9 does not exist on custom tool \"sum\": call list_custom_tool_versions for the real numbers")
	mgr := &stubCustomToolVersions{err: want}
	_, err := (&rollbackCustomToolVersionTool{}).Execute(context.Background(), newCustomToolVersionCtx(mgr),
		map[string]any{"name": "sum", "version": 9})
	if !errors.Is(err, want) {
		t.Fatalf("err = %v, want the manager's error", err)
	}
}
