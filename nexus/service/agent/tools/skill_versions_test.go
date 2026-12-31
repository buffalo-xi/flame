package tools

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
)

// stubSkillVersions records what the tools forwarded and returns canned results, so the cases below only test the tool layer
// (argument handling, switches, result shape) - the snapshot transaction has its own tests.
type stubSkillVersions struct {
	list       []SkillVersionInfo
	current    int
	draft      bool
	released   SkillVersionInfo
	previous   int
	unreleaseV int
	warnings   []string
	def        *SkillVersionDefinition
	err        error
	called     string
	gotSkill   string
	gotNote    string
	gotVersion int
	gotFile    string
}

func (s *stubSkillVersions) List(_ context.Context, skillID string) ([]SkillVersionInfo, int, bool, error) {
	s.called, s.gotSkill = "list", skillID
	return s.list, s.current, s.draft, s.err
}

// ReadVersion records which version / file was asked for; a nil definition stands for "that version does not exist".
func (s *stubSkillVersions) ReadVersion(_ context.Context, skillID string, version int, file string) (*SkillVersionDefinition, error) {
	s.called, s.gotSkill, s.gotVersion, s.gotFile = "read", skillID, version, file
	if s.err != nil {
		return nil, s.err
	}
	if s.def == nil {
		return nil, fmt.Errorf("v%d does not exist on skill %q: call list_skill_versions for the real numbers", version, skillID)
	}
	return s.def, nil
}

func (s *stubSkillVersions) Release(_ context.Context, skillID, note string) (*SkillVersionInfo, int, error) {
	s.called, s.gotSkill, s.gotNote = "release", skillID, note
	return &s.released, s.previous, s.err
}

func (s *stubSkillVersions) Rollback(_ context.Context, skillID string, version int) (*SkillVersionInfo, error) {
	s.called, s.gotSkill, s.gotVersion = "rollback", skillID, version
	return &SkillVersionInfo{Version: version, Current: true}, s.err
}

func (s *stubSkillVersions) Unrelease(_ context.Context, skillID string) (int, error) {
	s.called, s.gotSkill = "unrelease", skillID
	return s.unreleaseV, s.err
}

func (s *stubSkillVersions) Apply(_ context.Context, skillID string, version int) ([]string, error) {
	s.called, s.gotSkill, s.gotVersion = "apply", skillID, version
	return s.warnings, s.err
}

func (s *stubSkillVersions) Delete(_ context.Context, skillID string, version int) error {
	s.called, s.gotSkill, s.gotVersion = "delete", skillID, version
	return s.err
}

// stubSkillLookup answers FindForWrite with a canned skill (nil = the name is not a tenant-level skill) and records the owner
// the tool layer asked for: an empty owner is the whole contract (a private skill must never be reachable from here).
type stubSkillLookup struct {
	SkillsManager
	info  *SkillInfo
	err   error
	owner string
	name  string
}

func (s *stubSkillLookup) FindForWrite(_ context.Context, ownerAgentID, skillName string) (*SkillInfo, error) {
	s.owner, s.name = ownerAgentID, skillName
	return s.info, s.err
}

// newSkillVersionCtx is the smallest usable Context: the skill lookup resolves any name to "sid", and the version manager is
// injected per case.
func newSkillVersionCtx(mgr SkillVersionsManager) *Context {
	return &Context{
		Schema:        "t0",
		AgentName:     "main",
		AgentID:       "aid",
		IsSupervisor:  true,
		Skills:        &stubSkillLookup{info: &SkillInfo{ID: "sid", Name: "poem-format", Scope: SkillScopeTenant}},
		SkillVersions: mgr,
	}
}

// A tenant switch that is off must stop the call before the manager is reached, and the sentence must name the switch.
func TestSkillVersionToolsRespectTenantSwitches(t *testing.T) {
	allowVersions(t, false)
	mgr := &stubSkillVersions{}

	cases := []struct {
		name string
		tool Tool
		args map[string]any
		want string
	}{
		{"release", &releaseSkillVersionTool{}, map[string]any{"skill": "poem-format"}, "publish versions"},
		{"rollback", &rollbackSkillVersionTool{}, map[string]any{"skill": "poem-format", "version": 1}, "publish versions"},
		{"unrelease", &unreleaseSkillVersionTool{}, map[string]any{"skill": "poem-format"}, "publish versions"},
		{"apply", &applySkillVersionTool{}, map[string]any{"skill": "poem-format", "version": 1}, "edit versions"},
		{"delete", &deleteSkillVersionTool{}, map[string]any{"skill": "poem-format", "version": 1}, "edit versions"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mgr.called = ""
			_, err := tc.tool.Execute(context.Background(), newSkillVersionCtx(mgr), tc.args)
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
	mgr = &stubSkillVersions{}
	if _, err := (&listSkillVersionsTool{}).Execute(context.Background(), newSkillVersionCtx(mgr), map[string]any{"skill": "poem-format"}); err != nil {
		t.Fatalf("list should not be gated by a tenant switch: %v", err)
	}
	if mgr.called != "list" {
		t.Fatalf("list did not reach the manager (%q)", mgr.called)
	}
	mgr = &stubSkillVersions{def: &SkillVersionDefinition{Version: 1}}
	if _, err := (&readSkillVersionTool{}).Execute(context.Background(), newSkillVersionCtx(mgr), map[string]any{"skill": "poem-format", "version": 1}); err != nil {
		t.Fatalf("read should not be gated by a tenant switch: %v", err)
	}
	if mgr.called != "read" {
		t.Fatalf("read did not reach the manager (%q)", mgr.called)
	}
}

// The lookup is always "tenant level" (owner = "") and a missing name must spell out the way out for a private skill.
func TestSkillVersionResolverIsTenantLevel(t *testing.T) {
	allowVersions(t, true)
	mgr := &stubSkillVersions{}
	c := newSkillVersionCtx(mgr)

	if _, err := (&listSkillVersionsTool{}).Execute(context.Background(), c, map[string]any{"skill": "poem-format"}); err != nil {
		t.Fatal(err)
	}
	lookup := c.Skills.(*stubSkillLookup)
	if lookup.owner != "" || lookup.name != "poem-format" {
		t.Fatalf("lookup = (%q, %q), want tenant level for poem-format", lookup.owner, lookup.name)
	}
	if mgr.gotSkill != "sid" {
		t.Fatalf("manager got skill %q, want the resolved id", mgr.gotSkill)
	}

	// Not a tenant-level skill: the sentence must point at the agent-version family.
	c.Skills = &stubSkillLookup{}
	_, err := (&listSkillVersionsTool{}).Execute(context.Background(), c, map[string]any{"skill": "my-notes"})
	if err == nil || !strings.Contains(err.Error(), "release_agent_version") {
		t.Fatalf("err = %v, want a redirect to release_agent_version", err)
	}

	// A lookup that claims a private scope is refused too (defence in depth).
	c.Skills = &stubSkillLookup{info: &SkillInfo{ID: "sid", Name: "my-notes", Scope: SkillScopeAgent}}
	_, err = (&listSkillVersionsTool{}).Execute(context.Background(), c, map[string]any{"skill": "my-notes"})
	if err == nil || !strings.Contains(err.Error(), "private") {
		t.Fatalf("err = %v, want a private-skill refusal", err)
	}
}

// Release must report the new version, the pointer before it and the note it forwarded (trimmed).
func TestReleaseSkillVersionReportsPreviousAndNote(t *testing.T) {
	allowVersions(t, true)
	mgr := &stubSkillVersions{released: SkillVersionInfo{Version: 3}, previous: 2}

	out, err := (&releaseSkillVersionTool{}).Execute(context.Background(), newSkillVersionCtx(mgr),
		map[string]any{"skill": "poem-format", "note": "  add the rhyme rules  "})
	if err != nil {
		t.Fatal(err)
	}
	if mgr.gotNote != "add the rhyme rules" {
		t.Fatalf("note forwarded as %q, want it trimmed", mgr.gotNote)
	}
	res := out.(map[string]any)
	if res["version"] != 3 || res["current"] != 3 || res["previous_version"] != 2 {
		t.Fatalf("result = %#v, want version/current 3 and previous 2", res)
	}
}

// list reports `current: null` when nothing is released, passes draft_changed through and explains the empty history.
func TestListSkillVersionsShape(t *testing.T) {
	mgr := &stubSkillVersions{draft: true}
	out, err := (&listSkillVersionsTool{}).Execute(context.Background(), newSkillVersionCtx(mgr), map[string]any{"skill": "poem-format"})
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

// apply must forward the warnings the manager produced (missing files, healed visibility).
func TestApplySkillVersionForwardsWarnings(t *testing.T) {
	allowVersions(t, true)
	mgr := &stubSkillVersions{warnings: []string{"this version's visibility is \"allow-list\", but the current allow-list is empty"}}
	out, err := (&applySkillVersionTool{}).Execute(context.Background(), newSkillVersionCtx(mgr),
		map[string]any{"skill": "poem-format", "version": 4})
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
func TestSkillVersionRequiresPositiveVersion(t *testing.T) {
	allowVersions(t, true)
	mgr := &stubSkillVersions{}
	for _, tool := range []Tool{&rollbackSkillVersionTool{}, &applySkillVersionTool{}, &deleteSkillVersionTool{}} {
		_, err := tool.Execute(context.Background(), newSkillVersionCtx(mgr), map[string]any{"skill": "poem-format", "version": 0})
		if err == nil || !strings.Contains(err.Error(), "positive") {
			t.Fatalf("%T: err = %v, want a positive-version error", tool, err)
		}
	}
	if mgr.called != "" {
		t.Fatalf("a refused call reached the manager (%q)", mgr.called)
	}
}

// read_skill_version returns the frozen copy whole - the tool deps included, because a release freezes them and loading a
// version writes them back - and forwards the optional file.
func TestReadSkillVersionReturnsFrozenDefinition(t *testing.T) {
	allowVersions(t, false) // neither switch: this is a read
	mgr := &stubSkillVersions{def: &SkillVersionDefinition{
		Version: 2, Current: true, Note: "live", Name: "poem-format", Description: "frozen",
		Restricted: true, ToolDeps: []VersionToolDep{{Type: "group", Ref: "builtin:file"}},
		Files:   []VersionFile{{Path: "SKILL.md", Size: 10}, {Path: "references/style.md", Size: 40}},
		File:    "SKILL.md",
		Content: "# poem format v2",
	}}
	out, err := (&readSkillVersionTool{}).Execute(context.Background(), newSkillVersionCtx(mgr),
		map[string]any{"skill": "poem-format", "version": 2})
	if err != nil {
		t.Fatal(err)
	}
	res := out.(map[string]any)
	def, ok := res["definition"].(*SkillVersionDefinition)
	if !ok {
		t.Fatalf("definition = %#v, want the frozen version", res["definition"])
	}
	if def.Version != 2 || def.Note != "live" || def.Content != "# poem format v2" {
		t.Errorf("definition = %+v, want the whole frozen header and body", def)
	}
	if !def.Restricted || len(def.ToolDeps) != 1 || len(def.Files) != 2 {
		t.Errorf("definition = %+v, want the visibility declaration, tool deps and manifest", def)
	}
	if mgr.gotVersion != 2 || mgr.gotFile != "" {
		t.Errorf("forwarded version/file = %d/%q, want 2 and the default entry", mgr.gotVersion, mgr.gotFile)
	}

	if _, err := (&readSkillVersionTool{}).Execute(context.Background(), newSkillVersionCtx(mgr),
		map[string]any{"skill": "poem-format", "version": 2, "file": "references/style.md"}); err != nil {
		t.Fatal(err)
	}
	if mgr.gotFile != "references/style.md" {
		t.Errorf("file forwarded as %q, want it passed through", mgr.gotFile)
	}

	mgr.def.Truncated = true
	out, err = (&readSkillVersionTool{}).Execute(context.Background(), newSkillVersionCtx(mgr),
		map[string]any{"skill": "poem-format", "version": 2})
	if err != nil {
		t.Fatal(err)
	}
	if len(notesOf(t, out)) == 0 {
		t.Error("a truncated read must carry a note")
	}
}

// A missing version is reported as itself, and v0 is refused before the manager is reached.
func TestReadSkillVersionMissingVersion(t *testing.T) {
	allowVersions(t, false)
	mgr := &stubSkillVersions{}
	_, err := (&readSkillVersionTool{}).Execute(context.Background(), newSkillVersionCtx(mgr),
		map[string]any{"skill": "poem-format", "version": 7})
	if err == nil || !strings.Contains(err.Error(), "v7") {
		t.Fatalf("err = %v, want an error naming v7", err)
	}
	mgr.called = ""
	if _, err := (&readSkillVersionTool{}).Execute(context.Background(), newSkillVersionCtx(mgr),
		map[string]any{"skill": "poem-format"}); err == nil || !strings.Contains(err.Error(), "list_skill_versions") {
		t.Fatalf("err = %v, want a version-required error", err)
	}
	if mgr.called != "" {
		t.Errorf("a refused call reached the manager (%q)", mgr.called)
	}
}

// The read tools are an ordinary group; the five write tools stay supervisor-only.
func TestSkillVersionToolsSplitReadAndWrite(t *testing.T) {
	for _, name := range []string{"list_skill_versions", "read_skill_version"} {
		tool, ok := Get(name)
		if !ok || tool.Meta().Category != CategorySkillVersionRead || IsSupervisorOnlyTool(name) {
			t.Errorf("%q must be in ordinary read group %q", name, CategorySkillVersionRead)
		}
	}
	for _, name := range []string{
		"release_skill_version", "rollback_skill_version",
		"unrelease_skill_version", "apply_skill_version", "delete_skill_version",
	} {
		if !IsSupervisorOnlyTool(name) {
			t.Errorf("%q must be super-agent only", name)
		}
	}
}

// A missing manager must be an explicit error, not an empty result.
func TestSkillVersionToolsWithoutManager(t *testing.T) {
	allowVersions(t, true)
	c := &Context{Skills: &stubSkillLookup{info: &SkillInfo{ID: "sid", Name: "poem-format", Scope: SkillScopeTenant}}}
	for _, tool := range []Tool{&listSkillVersionsTool{}, &releaseSkillVersionTool{}} {
		_, err := tool.Execute(context.Background(), c, map[string]any{"skill": "poem-format"})
		if err == nil || !strings.Contains(err.Error(), "not available") {
			t.Fatalf("%T: err = %v, want a not-available error", tool, err)
		}
	}
}

// The manager's error must reach the model unchanged (it already carries the "do this next" sentence).
func TestSkillVersionToolsPropagateManagerError(t *testing.T) {
	allowVersions(t, true)
	want := errors.New("v9 does not exist on skill \"poem-format\": call list_skill_versions for the real numbers")
	mgr := &stubSkillVersions{err: want}
	_, err := (&rollbackSkillVersionTool{}).Execute(context.Background(), newSkillVersionCtx(mgr),
		map[string]any{"skill": "poem-format", "version": 9})
	if !errors.Is(err, want) {
		t.Fatalf("err = %v, want the manager's error", err)
	}
}
