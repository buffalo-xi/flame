package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// ===== tenant-level skill versions =====
//
// The six write operations mirror agent_versions.go / flow_versions.go and the version domain in nexus/docs/terminology.md,
// and read_skill_version is the read next to them (a released copy, no side effect):
//
//	release   new version, is_current moves        (production changes)
//	rollback  is_current moves only                (production changes, draft untouched)
//	unrelease is_current cleared                   (production goes offline; row / draft / bindings stay)
//	apply     draft overwritten                    (production untouched)
//	delete    history row removed                  (production untouched; the current one is refused)
//
// What is different from agent versions: only **tenant-level** skills have a version of their own. A private skill lives inside
// its owning agent's root, so its version number is the agent's - the tools below refuse it and point at the agent-version
// family instead. The switches are the same two tenant settings as the other two domains, because they are about the pointer,
// not about the entity type.

// SkillVersionInfo is one history row, projected for a tool result (no file bodies, no config).
type SkillVersionInfo struct {
	Version       int    `json:"version"`
	Current       bool   `json:"current"`
	Note          string `json:"note,omitempty"`
	CreatedByName string `json:"created_by_name,omitempty"`
	CreatedAt     string `json:"created_at,omitempty"`
	FilesCount    int    `json:"files_count"`
	TotalBytes    int64  `json:"total_bytes"`
}

// SkillVersionDefinition is the body of read_skill_version: one frozen version whole - the header, the definition columns as
// they were frozen (name / description / metadata / the user-command declaration / visibility and the tool deps), the file
// manifest and the content of one file (SKILL.md by default).
//
// The reason it exists is the same as for agents: apply_skill_version is the only other way to see the old content, and it
// overwrites the draft.
type SkillVersionDefinition struct {
	Version       int    `json:"version"`
	Current       bool   `json:"current"`
	Note          string `json:"note,omitempty"`
	CreatedByName string `json:"created_by_name,omitempty"`
	CreatedAt     string `json:"created_at,omitempty"`

	Name            string          `json:"name"`
	Description     string          `json:"description,omitempty"`
	Metadata        json.RawMessage `json:"metadata,omitempty"`
	UserInvocable   bool            `json:"user_invocable"`
	CommandDispatch string          `json:"command_dispatch,omitempty"`
	CommandTool     string          `json:"command_tool,omitempty"`
	// Restricted is the visibility declaration as frozen (true = allowlist only). The allowlist itself is a grant and is
	// always the current one, so it is not part of this answer.
	Restricted bool             `json:"restricted"`
	ToolDeps   []VersionToolDep `json:"tool_deps,omitempty"`

	Files     []VersionFile `json:"files"`
	File      string        `json:"file"`
	Content   string        `json:"content,omitempty"`
	Truncated bool          `json:"truncated,omitempty"`
}

// SkillVersionsManager registers and queries tenant-level skill versions (injected by service/agent; it carries the tenant
// schema and the storage backend). The same convention as AgentVersionsManager: identity and schema are pinned inside the
// implementation and cannot be passed in from the tool layer.
type SkillVersionsManager interface {
	// List returns the history (newest first), the current version (0 = nothing released) and whether the draft differs from
	// that current version. A private skill is an error here (it has no version of its own).
	List(ctx context.Context, skillID string) ([]SkillVersionInfo, int, bool, error)
	// ReadVersion reads one frozen version whole; a missing version is an error naming it. Read-only: never touches the
	// draft (apply_skill_version is the call that overwrites it). file is a manifest path; empty reads SKILL.md.
	ReadVersion(ctx context.Context, skillID string, version int, file string) (*SkillVersionDefinition, error)
	// Release freezes the draft into a new version and makes it current; previous is the version production ran before
	// (0 = none).
	Release(ctx context.Context, skillID, note string) (v *SkillVersionInfo, previous int, err error)
	// Rollback moves only the production pointer.
	Rollback(ctx context.Context, skillID string, version int) (*SkillVersionInfo, error)
	// Unrelease clears only the production pointer and returns the version that went offline.
	Unrelease(ctx context.Context, skillID string) (int, error)
	// Apply writes a version back into the draft; production is untouched. Returns the warnings to surface.
	Apply(ctx context.Context, skillID string, version int) ([]string, error)
	// Delete prunes one historical version (the current one and the only remaining one are refused).
	Delete(ctx context.Context, skillID string, version int) error
}

// resolveVersionSkill resolves the target skill once for every tool below. A missing name is an error in the caller's words;
// a private skill is a redirect to the agent-version family, not a bare "not found".
func resolveVersionSkill(ctx context.Context, c *Context, args map[string]any) (*SkillInfo, error) {
	name := strings.TrimSpace(argString(args, "skill"))
	if name == "" {
		return nil, errors.New("skill must not be empty (skill name)")
	}
	if c.Skills == nil {
		return nil, errors.New("skill manager not available")
	}
	if c.SkillVersions == nil {
		return nil, errors.New("skill version manager not available")
	}
	// Tenant level only: an empty owner id means "the shared skill with this name".
	info, err := c.Skills.FindForWrite(ctx, "", name)
	if err != nil {
		return nil, err
	}
	if info == nil {
		return nil, fmt.Errorf("tenant-level skill %q does not exist: confirm the name with list_skills (a private skill has no version of its own - release the owning agent with release_agent_version)", name)
	}
	if info.Scope != SkillScopeTenant {
		return nil, fmt.Errorf("skill %q is private: its version is the version of the agent that owns it, so use release_agent_version / rollback_agent_version on that agent instead", name)
	}
	return info, nil
}

// skillVersionArg reads the required version number; v0 is never a real version, so 0 means "not given".
func skillVersionArg(args map[string]any) (int, error) {
	version := argInt(args, "version")
	if version <= 0 {
		return 0, errors.New("version must be a positive number from list_skill_versions")
	}
	return version, nil
}

// ===== list_skill_versions =====

type listSkillVersionsTool struct{}

func (t *listSkillVersionsTool) Meta() ToolMeta {
	return ToolMeta{
		Name:     "list_skill_versions",
		Category: CategorySkillVersionRead,
		Description: "List a tenant-level skill's versions, newest first: the number, whether it is the one **production runs** (`current`), the note, who released it, when, how many files it froze. " +
			"Read-only and always available (no tenant switch). " +
			"`draft_changed` says whether the draft differs from the current version, i.e. whether release_skill_version would produce a new definition at all. " +
			"This is where the numbers for rollback_skill_version / apply_skill_version / delete_skill_version come from - do not guess them. " +
			"A private skill is refused here: it is frozen with its owning agent, so read the agent's history with list_agent_versions.",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"skill": map[string]any{"type": "string", "description": "Skill name (as shown by list_skills; tenant-level skills only)"},
			},
			"required": []any{"skill"},
		},
	}
}

func (t *listSkillVersionsTool) Execute(ctx context.Context, c *Context, args map[string]any) (any, error) {
	info, err := resolveVersionSkill(ctx, c, args)
	if err != nil {
		return nil, err
	}
	list, current, draftChanged, err := c.SkillVersions.List(ctx, info.ID)
	if err != nil {
		return nil, err
	}
	var currentOut any
	if current > 0 {
		currentOut = current
	}
	out := map[string]any{
		"skill":         info.Name,
		"skill_id":      info.ID,
		"versions":      list,
		"current":       currentOut,
		"draft_changed": draftChanged,
	}
	if len(list) == 0 {
		out["notes"] = []string{"No version yet: production runs cannot inject this skill until release_skill_version is called (the draft only serves the editor and runs that follow drafts)"}
	}
	return out, nil
}

// ===== read_skill_version =====

type readSkillVersionTool struct{}

func (t *readSkillVersionTool) Meta() ToolMeta {
	return ToolMeta{
		Name:     "read_skill_version",
		Category: CategorySkillVersionRead,
		Description: "Read one existing version of a tenant-level skill **whole**: the header (which version, whether production runs it, note, who released it and when), the definition as it was frozen (name, description, metadata, the user-command declaration, the visibility declaration and the `tool_deps` it declares) and the file manifest. " +
			"By default the content of `SKILL.md` comes back; pass `file` with a path from `files` (e.g. `references/style.md`) to read another one, capped at " + fmt.Sprint(MaxVersionFileBytes) + " bytes (`truncated: true` says it was cut). " +
			"**Read-only: the draft is not touched.** That is what makes it the way to compare \"what production reads\" against \"what I am editing\". " +
			"Use this when you only need to see an old version: apply_skill_version loads the same content but overwrites the draft. " +
			"A private skill is refused here: it is frozen with its owning agent, so use read_agent_version on that agent. " +
			"No tenant switch: this reads, it moves nothing.",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"skill":   map[string]any{"type": "string", "description": "Skill name (as shown by list_skills; tenant-level skills only)"},
				"version": map[string]any{"type": "integer", "description": "Version number from list_skill_versions"},
				"file":    map[string]any{"type": "string", "description": "Optional: a path from the returned `files` manifest; empty reads SKILL.md"},
			},
			"required": []any{"skill", "version"},
		},
	}
}

func (t *readSkillVersionTool) Execute(ctx context.Context, c *Context, args map[string]any) (any, error) {
	version, err := skillVersionArg(args)
	if err != nil {
		return nil, err
	}
	info, err := resolveVersionSkill(ctx, c, args)
	if err != nil {
		return nil, err
	}
	def, err := c.SkillVersions.ReadVersion(ctx, info.ID, version, strings.TrimSpace(argString(args, "file")))
	if err != nil {
		return nil, err
	}
	out := map[string]any{
		"skill":      info.Name,
		"skill_id":   info.ID,
		"definition": def,
	}
	if def.Truncated {
		out["notes"] = []string{"The content was cut at " + fmt.Sprint(MaxVersionFileBytes) + " bytes: `files` has the rest of the manifest, and the body can be read from the draft after apply_skill_version (which overwrites it)"}
	}
	return out, nil
}

// ===== release_skill_version =====

type releaseSkillVersionTool struct{}

func (t *releaseSkillVersionTool) Meta() ToolMeta {
	return ToolMeta{
		Name:     "release_skill_version",
		Category: CategorySkillVersion,
		Description: "Freeze the skill's current draft into a new version and make it the one production runs. " +
			"**Release is a go-live, not a record**: from the next run, agents reading the released definition get the new body, description, visibility and tool dependencies. The draft and older versions are untouched. " +
			"The version also freezes the tool dependencies the skill declares (`tool_deps`), which is what decides whether binding it brings any tools. " +
			"The returned number is the new version; `previous_version` says what production ran before. " +
			"Requires the tenant switch `agents_publish_versions`.",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"skill": map[string]any{"type": "string", "description": "Skill name (as shown by list_skills; tenant-level skills only)"},
				"note":  map[string]any{"type": "string", "description": "Optional short note for the history (what this release changes)"},
			},
			"required": []any{"skill"},
		},
	}
}

func (t *releaseSkillVersionTool) Execute(ctx context.Context, c *Context, args map[string]any) (any, error) {
	if err := requirePublish(c); err != nil {
		return nil, err
	}
	info, err := resolveVersionSkill(ctx, c, args)
	if err != nil {
		return nil, err
	}
	v, previous, err := c.SkillVersions.Release(ctx, info.ID, strings.TrimSpace(argString(args, "note")))
	if err != nil {
		return nil, err
	}
	out := map[string]any{
		"skill":    info.Name,
		"skill_id": info.ID,
		"version":  v.Version,
		"current":  v.Version,
		"notes": []string{
			"Production now runs v" + fmt.Sprint(v.Version) + ": agents that inject this skill read the new definition from their next run",
		},
	}
	if previous > 0 && previous != v.Version {
		out["previous_version"] = previous
	} else {
		out["previous_version"] = nil
	}
	return out, nil
}

// ===== rollback_skill_version =====

type rollbackSkillVersionTool struct{}

func (t *rollbackSkillVersionTool) Meta() ToolMeta {
	return ToolMeta{
		Name:     "rollback_skill_version",
		Category: CategorySkillVersion,
		Description: "Switch production to an existing version of a tenant-level skill (the console's \"switch production\"). " +
			"**A pure pointer change**: no new version is created and the draft is untouched - use apply_skill_version to keep editing from an old version instead. Production readers switch on their next run. " +
			"Requires the tenant switch `agents_publish_versions`.",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"skill":   map[string]any{"type": "string", "description": "Skill name (as shown by list_skills; tenant-level skills only)"},
				"version": map[string]any{"type": "integer", "description": "Version number from list_skill_versions"},
			},
			"required": []any{"skill", "version"},
		},
	}
}

func (t *rollbackSkillVersionTool) Execute(ctx context.Context, c *Context, args map[string]any) (any, error) {
	if err := requirePublish(c); err != nil {
		return nil, err
	}
	version, err := skillVersionArg(args)
	if err != nil {
		return nil, err
	}
	info, err := resolveVersionSkill(ctx, c, args)
	if err != nil {
		return nil, err
	}
	if _, err := c.SkillVersions.Rollback(ctx, info.ID, version); err != nil {
		return nil, err
	}
	return map[string]any{
		"skill":    info.Name,
		"skill_id": info.ID,
		"version":  version,
		"current":  version,
		"notes": []string{
			"Production now runs v" + fmt.Sprint(version) + "; the draft is unchanged (release_skill_version would publish the draft as a new version)",
		},
	}, nil
}

// ===== unrelease_skill_version =====

type unreleaseSkillVersionTool struct{}

func (t *unreleaseSkillVersionTool) Meta() ToolMeta {
	return ToolMeta{
		Name:     "unrelease_skill_version",
		Category: CategorySkillVersion,
		Description: "Take a tenant-level skill's current version off production: **only the \"current\" flag is cleared** - the version row, its files, the draft and the agent bindings all stay. " +
			"Agents that inject the released definition then simply have no body to inject for this skill; the draft keeps serving the editor. " +
			"It is also the prerequisite for deleting the skill itself or its only version. " +
			"Requires the tenant switch `agents_publish_versions`.",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"skill": map[string]any{"type": "string", "description": "Skill name (as shown by list_skills; tenant-level skills only)"},
			},
			"required": []any{"skill"},
		},
	}
}

func (t *unreleaseSkillVersionTool) Execute(ctx context.Context, c *Context, args map[string]any) (any, error) {
	if err := requirePublish(c); err != nil {
		return nil, err
	}
	info, err := resolveVersionSkill(ctx, c, args)
	if err != nil {
		return nil, err
	}
	version, err := c.SkillVersions.Unrelease(ctx, info.ID)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"skill":      info.Name,
		"skill_id":   info.ID,
		"unreleased": version,
		"current":    nil,
		"notes": []string{
			"v" + fmt.Sprint(version) + " is still in the history and can be brought back with rollback_skill_version; production now has no released version of this skill",
		},
	}, nil
}

// ===== apply_skill_version =====

type applySkillVersionTool struct{}

func (t *applySkillVersionTool) Meta() ToolMeta {
	return ToolMeta{
		Name:     "apply_skill_version",
		Category: CategorySkillVersion,
		Description: "Load an existing version of a tenant-level skill back into the **draft** (the console's \"load into draft\"): production is untouched, afterwards the draft differs from the current version and nothing takes effect until the next release. " +
			"It restores the body, the description, the visibility declaration and the `tool_deps` declaration of that version; the allow-list of agents (bindings) and the grant rows do not roll back. " +
			"If the restored visibility is \"allow-list\" while the current allow-list is empty, it is healed to \"visible to everyone\" and named in the returned warnings. " +
			"Use this to keep editing from an old version; use rollback_skill_version to change what production runs. " +
			"Requires the tenant switch `agents_write_versions`.",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"skill":   map[string]any{"type": "string", "description": "Skill name (as shown by list_skills; tenant-level skills only)"},
				"version": map[string]any{"type": "integer", "description": "Version number from list_skill_versions"},
			},
			"required": []any{"skill", "version"},
		},
	}
}

func (t *applySkillVersionTool) Execute(ctx context.Context, c *Context, args map[string]any) (any, error) {
	if err := requireVersionWrite(c); err != nil {
		return nil, err
	}
	version, err := skillVersionArg(args)
	if err != nil {
		return nil, err
	}
	info, err := resolveVersionSkill(ctx, c, args)
	if err != nil {
		return nil, err
	}
	warnings, err := c.SkillVersions.Apply(ctx, info.ID, version)
	if err != nil {
		return nil, err
	}
	out := map[string]any{
		"skill":    info.Name,
		"skill_id": info.ID,
		"applied":  version,
		"notes": []string{
			"The draft now holds v" + fmt.Sprint(version) + "; production did not change. Read it with read_skill before editing, and release_skill_version to publish",
		},
	}
	if len(warnings) > 0 {
		out["warnings"] = warnings
	}
	return out, nil
}

// ===== delete_skill_version =====

type deleteSkillVersionTool struct{}

func (t *deleteSkillVersionTool) Meta() ToolMeta {
	return ToolMeta{
		Name:     "delete_skill_version",
		Category: CategorySkillVersion,
		Description: "Delete one **historical** version of a tenant-level skill. The current version is refused (switch production to another version or unrelease first: taking something offline is not a side effect of pruning history), and so is the last remaining version - the history is never emptied while the skill stays (call `delete_skill` to remove the skill and its whole history). " +
			"The draft and the version in production are untouched. Version numbers are never reused: the next release takes the entity's high-water mark + 1, so a deleted version's number is not handed to different content later - `vN` keeps naming exactly one release. " +
			"Requires the tenant switch `agents_write_versions`.",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"skill":   map[string]any{"type": "string", "description": "Skill name (as shown by list_skills; tenant-level skills only)"},
				"version": map[string]any{"type": "integer", "description": "Version number from list_skill_versions"},
			},
			"required": []any{"skill", "version"},
		},
	}
}

func (t *deleteSkillVersionTool) Execute(ctx context.Context, c *Context, args map[string]any) (any, error) {
	if err := requireVersionWrite(c); err != nil {
		return nil, err
	}
	version, err := skillVersionArg(args)
	if err != nil {
		return nil, err
	}
	info, err := resolveVersionSkill(ctx, c, args)
	if err != nil {
		return nil, err
	}
	if err := c.SkillVersions.Delete(ctx, info.ID, version); err != nil {
		return nil, err
	}
	return map[string]any{
		"skill":    info.Name,
		"skill_id": info.ID,
		"deleted":  version,
	}, nil
}

func init() {
	Register(&listSkillVersionsTool{})
	Register(&readSkillVersionTool{})
	Register(&releaseSkillVersionTool{})
	Register(&rollbackSkillVersionTool{})
	Register(&unreleaseSkillVersionTool{})
	Register(&applySkillVersionTool{})
	Register(&deleteSkillVersionTool{})
}
