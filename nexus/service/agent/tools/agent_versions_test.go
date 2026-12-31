package tools

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"flame/nexus/shared/models"
)

// stubAgentVersions records what the tools forwarded and returns canned results, so the cases below only test the
// tool layer (argument handling, switches, result shape) - the snapshot transaction has its own tests.
type stubAgentVersions struct {
	list        []AgentVersionInfo
	current     int
	draft       bool
	released    AgentVersionInfo
	previous    int
	unreleaseV  int
	warnings    []string
	def         *AgentVersionDefinition
	err         error
	called      string
	gotAgent    string
	gotNote     string
	gotVersion  int
	gotFile     string
	releaseOnce bool
}

func (s *stubAgentVersions) List(_ context.Context, agentID string) ([]AgentVersionInfo, int, bool, error) {
	s.called, s.gotAgent = "list", agentID
	return s.list, s.current, s.draft, s.err
}

// ReadVersion records which version / file was asked for and returns the preset definition; a nil definition stands for
// "that version does not exist", the way the manager reports it.
func (s *stubAgentVersions) ReadVersion(_ context.Context, agentID string, version int, file string) (*AgentVersionDefinition, error) {
	s.called, s.gotAgent, s.gotVersion, s.gotFile = "read", agentID, version, file
	if s.err != nil {
		return nil, s.err
	}
	if s.def == nil {
		return nil, fmt.Errorf("v%d does not exist on agent %q: call list_agent_versions for the real numbers", version, agentID)
	}
	return s.def, nil
}

func (s *stubAgentVersions) Release(_ context.Context, agentID, note string) (*AgentVersionInfo, int, error) {
	s.called, s.gotAgent, s.gotNote = "release", agentID, note
	return &s.released, s.previous, s.err
}

func (s *stubAgentVersions) Rollback(_ context.Context, agentID string, version int) (*AgentVersionInfo, error) {
	s.called, s.gotAgent, s.gotVersion = "rollback", agentID, version
	return &AgentVersionInfo{Version: version, Current: true}, s.err
}

func (s *stubAgentVersions) Unrelease(_ context.Context, agentID string) (int, error) {
	s.called, s.gotAgent = "unrelease", agentID
	return s.unreleaseV, s.err
}

func (s *stubAgentVersions) Apply(_ context.Context, agentID string, version int) ([]string, error) {
	s.called, s.gotAgent, s.gotVersion = "apply", agentID, version
	return s.warnings, s.err
}

func (s *stubAgentVersions) Delete(_ context.Context, agentID string, version int) error {
	s.called, s.gotAgent, s.gotVersion = "delete", agentID, version
	return s.err
}

// newVersionCtx is the smallest usable Context: the agent stub resolves any name to "aid", and the version manager is
// injected per case.
func newVersionCtx(mgr AgentVersionsManager) *Context {
	return &Context{
		Schema:        "t0",
		AgentName:     "main",
		AgentID:       "aid",
		IsSupervisor:  true,
		Agents:        stubAgents{status: models.StatusNormal},
		AgentVersions: mgr,
	}
}

// allowVersions flips both tenant switches for the duration of one test.
func allowVersions(t *testing.T, allowed bool) {
	t.Helper()
	prevWrite, prevPublish := writeVersionsAllowed, publishVersionsAllowed
	writeVersionsAllowed = func(string) bool { return allowed }
	publishVersionsAllowed = func(string) bool { return allowed }
	t.Cleanup(func() {
		writeVersionsAllowed, publishVersionsAllowed = prevWrite, prevPublish
	})
}

// A tenant switch that is off must stop the call before the manager is reached, and the sentence must name the switch.
func TestAgentVersionToolsRespectTenantSwitches(t *testing.T) {
	allowVersions(t, false)
	mgr := &stubAgentVersions{}

	cases := []struct {
		name string
		tool Tool
		args map[string]any
		want string
	}{
		{"release", &releaseAgentVersionTool{}, map[string]any{"agent": "poet"}, "publish versions"},
		{"rollback", &rollbackAgentVersionTool{}, map[string]any{"agent": "poet", "version": 1}, "publish versions"},
		{"unrelease", &unreleaseAgentVersionTool{}, map[string]any{"agent": "poet"}, "publish versions"},
		{"apply", &applyAgentVersionTool{}, map[string]any{"agent": "poet", "version": 1}, "edit versions"},
		{"delete", &deleteAgentVersionTool{}, map[string]any{"agent": "poet", "version": 1}, "edit versions"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mgr.called = ""
			_, err := tc.tool.Execute(context.Background(), newVersionCtx(mgr), tc.args)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want a message containing %q", err, tc.want)
			}
			if mgr.called != "" {
				t.Fatalf("a refused call reached the manager (%q)", mgr.called)
			}
		})
	}

	// Reading has no switch: list and read must still go through.
	mgr = &stubAgentVersions{}
	if _, err := (&listAgentVersionsTool{}).Execute(context.Background(), newVersionCtx(mgr), map[string]any{"agent": "poet"}); err != nil {
		t.Fatalf("list should not be gated by a tenant switch: %v", err)
	}
	if mgr.called != "list" {
		t.Fatalf("list did not reach the manager (%q)", mgr.called)
	}
	mgr = &stubAgentVersions{def: &AgentVersionDefinition{Version: 1}}
	if _, err := (&readAgentVersionTool{}).Execute(context.Background(), newVersionCtx(mgr), map[string]any{"agent": "poet", "version": 1}); err != nil {
		t.Fatalf("read should not be gated by a tenant switch: %v", err)
	}
	if mgr.called != "read" {
		t.Fatalf("read did not reach the manager (%q)", mgr.called)
	}
}

// read_agent_version returns the frozen copy whole and forwards the optional file: it exists next to apply_agent_version
// precisely because applying would overwrite the draft.
func TestReadAgentVersionReturnsFrozenDefinition(t *testing.T) {
	allowVersions(t, false) // neither switch: this is a read
	mgr := &stubAgentVersions{def: &AgentVersionDefinition{
		Version: 2, Current: true, Note: "live", Name: "poet", Description: "frozen",
		PrivateSkills: []AgentVersionSkill{{Name: "verse", ToolDeps: []VersionToolDep{{Type: "group", Ref: "builtin:file"}}}},
		Files:         []VersionFile{{Path: "AGENT.md", Size: 9}, {Path: "skills/verse/SKILL.md", Size: 12}},
		File:          "AGENT.md",
		Content:       "# poet v2",
	}}
	out, err := (&readAgentVersionTool{}).Execute(context.Background(), newVersionCtx(mgr),
		map[string]any{"agent": "poet", "version": 2})
	if err != nil {
		t.Fatal(err)
	}
	res := out.(map[string]any)
	def, ok := res["definition"].(*AgentVersionDefinition)
	if !ok {
		t.Fatalf("definition = %#v, want the frozen version", res["definition"])
	}
	if def.Version != 2 || def.Note != "live" || def.Content != "# poet v2" {
		t.Errorf("definition = %+v, want the whole frozen header and body", def)
	}
	if len(def.PrivateSkills) != 1 || len(def.Files) != 2 {
		t.Errorf("definition = %+v, want the private skill metadata and the manifest", def)
	}
	if mgr.gotVersion != 2 || mgr.gotFile != "" {
		t.Errorf("forwarded version/file = %d/%q, want 2 and the default entry", mgr.gotVersion, mgr.gotFile)
	}
	if _, ok := res["notes"]; ok {
		t.Errorf("notes = %v, want none for an untruncated read", res["notes"])
	}

	// A file argument is forwarded untouched; the tool layer does not second-guess the manifest (the manager owns that).
	if _, err := (&readAgentVersionTool{}).Execute(context.Background(), newVersionCtx(mgr),
		map[string]any{"agent": "poet", "version": 2, "file": "skills/verse/SKILL.md"}); err != nil {
		t.Fatal(err)
	}
	if mgr.gotFile != "skills/verse/SKILL.md" {
		t.Errorf("file forwarded as %q, want it passed through", mgr.gotFile)
	}

	// A cut body has to say so, or the model reads half a definition as the whole one.
	mgr.def.Truncated = true
	out, err = (&readAgentVersionTool{}).Execute(context.Background(), newVersionCtx(mgr),
		map[string]any{"agent": "poet", "version": 2})
	if err != nil {
		t.Fatal(err)
	}
	if len(notesOf(t, out)) == 0 {
		t.Error("a truncated read must carry a note")
	}
}

// A missing version is reported as itself, and v0 is refused before the manager is reached.
func TestReadAgentVersionMissingVersion(t *testing.T) {
	allowVersions(t, false)
	mgr := &stubAgentVersions{}
	_, err := (&readAgentVersionTool{}).Execute(context.Background(), newVersionCtx(mgr),
		map[string]any{"agent": "poet", "version": 7})
	if err == nil || !strings.Contains(err.Error(), "v7") {
		t.Fatalf("err = %v, want an error naming v7", err)
	}
	mgr.called = ""
	if _, err := (&readAgentVersionTool{}).Execute(context.Background(), newVersionCtx(mgr),
		map[string]any{"agent": "poet"}); err == nil || !strings.Contains(err.Error(), "list_agent_versions") {
		t.Fatalf("err = %v, want a version-required error", err)
	}
	if mgr.called != "" {
		t.Errorf("a refused call reached the manager (%q)", mgr.called)
	}
}

// Release must report the new version, the pointer before it and the note it forwarded (trimmed).
func TestReleaseAgentVersionReportsPreviousAndNote(t *testing.T) {
	allowVersions(t, true)
	mgr := &stubAgentVersions{released: AgentVersionInfo{Version: 3}, previous: 2}

	out, err := (&releaseAgentVersionTool{}).Execute(context.Background(), newVersionCtx(mgr),
		map[string]any{"agent": "poet", "note": "  add the poem format  "})
	if err != nil {
		t.Fatal(err)
	}
	if mgr.gotNote != "add the poem format" {
		t.Fatalf("note forwarded as %q, want it trimmed", mgr.gotNote)
	}
	res := out.(map[string]any)
	if res["version"] != 3 || res["current"] != 3 || res["previous_version"] != 2 {
		t.Fatalf("result = %#v, want version/current 3 and previous 2", res)
	}
}

// Releasing the caller itself must add the "this run keeps its definition" note; releasing another agent must not.
func TestReleaseAgentVersionSelfNote(t *testing.T) {
	allowVersions(t, true)
	self := &stubAgentVersions{released: AgentVersionInfo{Version: 2}}
	out, err := (&releaseAgentVersionTool{}).Execute(context.Background(), newVersionCtx(self), map[string]any{"agent": "poet"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(notesOf(t, out), " "), "still uses the definition it started with") {
		t.Fatalf("self-release notes = %v, want the run-bound explanation", notesOf(t, out))
	}

	c := newVersionCtx(self)
	c.AgentID = "another-id"
	out, err = (&releaseAgentVersionTool{}).Execute(context.Background(), c, map[string]any{"agent": "poet"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.Join(notesOf(t, out), " "), "started with") {
		t.Fatalf("releasing another agent must not talk about this run: %v", notesOf(t, out))
	}
}

// list reports `current: null` when nothing is released, and passes draft_changed through.
func TestListAgentVersionsShape(t *testing.T) {
	mgr := &stubAgentVersions{draft: true}
	out, err := (&listAgentVersionsTool{}).Execute(context.Background(), newVersionCtx(mgr), map[string]any{"agent": "poet"})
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

// apply must forward the warnings the repository produced (kept private skills, missing files).
func TestApplyAgentVersionForwardsWarnings(t *testing.T) {
	allowVersions(t, true)
	mgr := &stubAgentVersions{warnings: []string{"private skill \"poem-format\" is not part of this version; the draft copy was kept (not deleted)"}}
	out, err := (&applyAgentVersionTool{}).Execute(context.Background(), newVersionCtx(mgr),
		map[string]any{"agent": "poet", "version": 4})
	if err != nil {
		t.Fatal(err)
	}
	res := out.(map[string]any)
	warnings, ok := res["warnings"].([]string)
	if !ok || len(warnings) != 1 {
		t.Fatalf("warnings = %#v, want the repository's list", res["warnings"])
	}
	if mgr.gotVersion != 4 || res["applied"] != 4 {
		t.Fatalf("version forwarded = %d, applied = %#v", mgr.gotVersion, res["applied"])
	}
}

// v0 is never a real version: the argument must be refused before the manager is reached.
func TestAgentVersionRequiresPositiveVersion(t *testing.T) {
	allowVersions(t, true)
	mgr := &stubAgentVersions{}
	for _, tool := range []Tool{&rollbackAgentVersionTool{}, &applyAgentVersionTool{}, &deleteAgentVersionTool{}} {
		_, err := tool.Execute(context.Background(), newVersionCtx(mgr), map[string]any{"agent": "poet", "version": 0})
		if err == nil || !strings.Contains(err.Error(), "positive") {
			t.Fatalf("%T: err = %v, want a positive-version error", tool, err)
		}
	}
	if mgr.called != "" {
		t.Fatalf("a refused call reached the manager (%q)", mgr.called)
	}
}

// The read tools are an ordinary group; the five write tools stay supervisor-only.
func TestAgentVersionToolsSplitReadAndWrite(t *testing.T) {
	for _, name := range []string{"list_agent_versions", "read_agent_version"} {
		tool, ok := Get(name)
		if !ok || tool.Meta().Category != CategoryAgentVersionRead || IsSupervisorOnlyTool(name) {
			t.Errorf("%q must be in ordinary read group %q", name, CategoryAgentVersionRead)
		}
	}
	for _, name := range []string{
		"release_agent_version", "rollback_agent_version",
		"unrelease_agent_version", "apply_agent_version", "delete_agent_version",
	} {
		if !IsSupervisorOnlyTool(name) {
			t.Errorf("%q must be super-agent only", name)
		}
	}
}

// A missing manager must be an explicit error, not an empty result.
func TestAgentVersionToolsWithoutManager(t *testing.T) {
	// The publish switch would otherwise be read from a database this unit test does not have.
	allowVersions(t, true)
	c := &Context{Agents: stubAgents{status: models.StatusNormal}}
	for _, tool := range []Tool{&listAgentVersionsTool{}, &releaseAgentVersionTool{}} {
		_, err := tool.Execute(context.Background(), c, map[string]any{"agent": "poet"})
		if err == nil || !strings.Contains(err.Error(), "not available") {
			t.Fatalf("%T: err = %v, want a not-available error", tool, err)
		}
	}
}

// The manager's error must reach the model unchanged (it already carries the "do this next" sentence).
func TestAgentVersionToolsPropagateManagerError(t *testing.T) {
	allowVersions(t, true)
	want := errors.New("v9 does not exist on agent \"poet\": call list_agent_versions for the real numbers")
	mgr := &stubAgentVersions{err: want}
	_, err := (&rollbackAgentVersionTool{}).Execute(context.Background(), newVersionCtx(mgr),
		map[string]any{"agent": "poet", "version": 9})
	if !errors.Is(err, want) {
		t.Fatalf("err = %v, want the manager's error", err)
	}
}

func notesOf(t *testing.T, out any) []string {
	t.Helper()
	res, ok := out.(map[string]any)
	if !ok {
		t.Fatalf("result is not a map: %#v", out)
	}
	notes, ok := res["notes"].([]string)
	if !ok {
		t.Fatalf("notes = %#v, want []string", res["notes"])
	}
	return notes
}
