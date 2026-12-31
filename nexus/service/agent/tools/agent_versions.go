package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// ===== agent versions =====
//
// The six write operations mirror flow_versions.go and the version domain in nexus/docs/terminology.md, and
// read_agent_version is the read next to them (a released copy, no side effect):
//
//	release   new version, is_current moves        (production changes)
//	rollback  is_current moves only                (production changes, draft untouched)
//	unrelease is_current cleared                   (production goes offline; row / draft / endpoints stay)
//	apply     draft overwritten                    (production untouched)
//	delete    history row removed                  (production untouched; the current one is refused)
//
// What is different from flow versions: an agent version also freezes its **private skills** (body + metadata), so a
// release is the only way a change to agents/<name>/skills/** becomes what production reads. The switches are the same
// two tenant settings, because they are about the pointer, not about the entity type.

// AgentVersionInfo is one history row, projected for a tool result (no file bodies, no config).
type AgentVersionInfo struct {
	Version       int    `json:"version"`
	Current       bool   `json:"current"`
	Note          string `json:"note,omitempty"`
	CreatedByName string `json:"created_by_name,omitempty"`
	CreatedAt     string `json:"created_at,omitempty"`
	FilesCount    int    `json:"files_count"`
	TotalBytes    int64  `json:"total_bytes"`
	PrivateSkills int    `json:"private_skills"`
}

// AgentVersionDefinition is the body of read_agent_version: one frozen version whole - the header, the definition columns
// as they were frozen, the file manifest, and the content of one file (the entry by default).
//
// Why it exists: `draft_changed` only says the draft moved on, and apply_agent_version can load the old content - but
// loading it overwrites the draft (and, for an agent, its private skills are kept rather than restored). Reading the
// released copy has to be possible without that side effect.
type AgentVersionDefinition struct {
	Version       int    `json:"version"`
	Current       bool   `json:"current"`
	Note          string `json:"note,omitempty"`
	CreatedByName string `json:"created_by_name,omitempty"`
	CreatedAt     string `json:"created_at,omitempty"`

	// The frozen name, not the entity's current one: a rename after the release does not rewrite history.
	Name              string `json:"name"`
	Description       string `json:"description,omitempty"`
	ToolsUnrestricted bool   `json:"tools_unrestricted"`
	SkillDiscovery    bool   `json:"skill_discovery"`
	DefaultLanguage   string `json:"default_language,omitempty"`
	// PrivateSkills is the metadata snapshot of the agent's private skills (description / switches / tool deps). Their
	// bodies are in Files, under skills/<name>/.
	PrivateSkills []AgentVersionSkill `json:"private_skills,omitempty"`

	Files []VersionFile `json:"files"`
	// File is which file Content holds: the entry file by default, or the `file` argument when one was given.
	File      string `json:"file"`
	Content   string `json:"content,omitempty"`
	Truncated bool   `json:"truncated,omitempty"`
}

// AgentVersionSkill is one private skill as frozen in an agent version.
type AgentVersionSkill struct {
	Name            string           `json:"name"`
	Description     string           `json:"description,omitempty"`
	Metadata        json.RawMessage  `json:"metadata,omitempty"`
	UserInvocable   bool             `json:"user_invocable"`
	CommandDispatch string           `json:"command_dispatch,omitempty"`
	CommandTool     string           `json:"command_tool,omitempty"`
	Restricted      bool             `json:"restricted"`
	ToolDeps        []VersionToolDep `json:"tool_deps,omitempty"`
}

// AgentVersionsManager registers and queries agent versions (injected by service/agent; it carries the tenant schema
// and the storage backend). The same convention as FlowsManager: identity and schema are pinned inside the
// implementation and cannot be passed in from the tool layer.
type AgentVersionsManager interface {
	// List returns the history (newest first), the current version (0 = nothing released) and whether the draft differs
	// from that current version.
	List(ctx context.Context, agentID string) ([]AgentVersionInfo, int, bool, error)
	// ReadVersion reads one frozen version whole; a missing version is an error naming it. Read-only: never touches the
	// draft (apply_agent_version is the call that overwrites it). file is a manifest path; empty reads the entry file.
	ReadVersion(ctx context.Context, agentID string, version int, file string) (*AgentVersionDefinition, error)
	// Release freezes the draft into a new version and makes it current; previous is the version production ran before
	// (0 = none).
	Release(ctx context.Context, agentID, note string) (v *AgentVersionInfo, previous int, err error)
	// Rollback moves only the production pointer.
	Rollback(ctx context.Context, agentID string, version int) (*AgentVersionInfo, error)
	// Unrelease clears only the production pointer and returns the version that went offline.
	Unrelease(ctx context.Context, agentID string) (int, error)
	// Apply writes a version back into the draft; production is untouched. Returns the warnings to surface.
	Apply(ctx context.Context, agentID string, version int) ([]string, error)
	// Delete prunes one historical version (the current one and the only remaining one are refused).
	Delete(ctx context.Context, agentID string, version int) error
}

// resolveVersionAgent resolves the target agent once for every tool below; a missing one is an error in the caller's words.
func resolveVersionAgent(ctx context.Context, c *Context, args map[string]any) (*AgentInfo, error) {
	name := strings.TrimSpace(argString(args, "agent"))
	if name == "" {
		return nil, errors.New("agent must not be empty (agent name)")
	}
	if c.Agents == nil {
		return nil, errors.New("agent manager not available")
	}
	if c.AgentVersions == nil {
		return nil, errors.New("agent version manager not available")
	}
	info, err := c.Agents.Get(ctx, name)
	if err != nil {
		return nil, err
	}
	if info == nil {
		return nil, fmt.Errorf("agent %q does not exist: confirm the name with list_agents first", name)
	}
	return info, nil
}

// agentVersionArg reads the required version number; v0 is never a real version, so 0 means "not given".
func agentVersionArg(args map[string]any) (int, error) {
	version := argInt(args, "version")
	if version <= 0 {
		return 0, errors.New("version must be a positive number from list_agent_versions")
	}
	return version, nil
}

// agentVersionSelfNote explains the one thing a self-release does not do: this run keeps reading the definition it
// started with, so the release only changes what the next run / call sees.
func agentVersionSelfNote(c *Context, target *AgentInfo) []string {
	if target.ID != c.AgentID {
		return nil
	}
	return []string{
		"This run still uses the definition it started with (draft or version, fixed at run start); the release applies to new runs and to production callers",
	}
}

// ===== list_agent_versions =====

type listAgentVersionsTool struct{}

func (t *listAgentVersionsTool) Meta() ToolMeta {
	return ToolMeta{
		Name:     "list_agent_versions",
		Category: CategoryAgentVersionRead,
		Description: "List an agent's versions, newest first: the number, whether it is the one **production runs** (`current`), the note, who released it, when, how many files and private skills it froze. " +
			"Read-only and always available (no tenant switch). " +
			"`draft_changed` says whether the draft differs from the current version, i.e. whether release_agent_version would produce a new definition at all. " +
			"This is where the numbers for rollback_agent_version / apply_agent_version / delete_agent_version come from - do not guess them.",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"agent": map[string]any{"type": "string", "description": "Agent name (as shown by list_agents)"},
			},
			"required": []any{"agent"},
		},
	}
}

func (t *listAgentVersionsTool) Execute(ctx context.Context, c *Context, args map[string]any) (any, error) {
	info, err := resolveVersionAgent(ctx, c, args)
	if err != nil {
		return nil, err
	}
	list, current, draftChanged, err := c.AgentVersions.List(ctx, info.ID)
	if err != nil {
		return nil, err
	}
	var currentOut any
	if current > 0 {
		currentOut = current
	}
	out := map[string]any{
		"agent":         info.Name,
		"agent_id":      info.ID,
		"versions":      list,
		"current":       currentOut,
		"draft_changed": draftChanged,
	}
	if len(list) == 0 {
		out["notes"] = []string{"No version yet: production entry points cannot run this agent until release_agent_version is called (the draft only serves the editor and runs that follow drafts)"}
	}
	return out, nil
}

// ===== read_agent_version =====

type readAgentVersionTool struct{}

func (t *readAgentVersionTool) Meta() ToolMeta {
	return ToolMeta{
		Name:     "read_agent_version",
		Category: CategoryAgentVersionRead,
		Description: "Read one existing version **whole**: the header (which version, whether production runs it, note, who released it and when), the definition as it was frozen (name, description, the two switches, the default reply language and the private skills' metadata) and the file manifest it froze. " +
			"By default the content of `AGENT.md` comes back; pass `file` with a path from `files` (e.g. `skills/verse/SKILL.md`) to read another one, capped at " + fmt.Sprint(MaxVersionFileBytes) + " bytes (`truncated: true` says it was cut). " +
			"**Read-only: the draft is not touched.** That is what makes it the way to compare \"what production runs\" against \"what I am editing\". " +
			"Use this when you only need to see an old version: apply_agent_version loads the same content but overwrites the draft. " +
			"The name is the frozen one, so a rename after the release does not change what this version carries. " +
			"No tenant switch: this reads, it moves nothing.",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"agent":   map[string]any{"type": "string", "description": "Agent name (as shown by list_agents)"},
				"version": map[string]any{"type": "integer", "description": "Version number from list_agent_versions"},
				"file":    map[string]any{"type": "string", "description": "Optional: a path from the returned `files` manifest; empty reads AGENT.md"},
			},
			"required": []any{"agent", "version"},
		},
	}
}

func (t *readAgentVersionTool) Execute(ctx context.Context, c *Context, args map[string]any) (any, error) {
	version, err := agentVersionArg(args)
	if err != nil {
		return nil, err
	}
	info, err := resolveVersionAgent(ctx, c, args)
	if err != nil {
		return nil, err
	}
	def, err := c.AgentVersions.ReadVersion(ctx, info.ID, version, strings.TrimSpace(argString(args, "file")))
	if err != nil {
		return nil, err
	}
	out := map[string]any{
		"agent":    info.Name,
		"agent_id": info.ID,
		// agent/agent_id is the entity as it is now; definition.name is the frozen one. Both are sent on purpose: they
		// differ exactly when the agent was renamed after this release.
		"definition": def,
	}
	if def.Truncated {
		out["notes"] = []string{"The content was cut at " + fmt.Sprint(MaxVersionFileBytes) + " bytes: `files` has the rest of the manifest, and the body can be read from the draft after apply_agent_version (which overwrites it)"}
	}
	return out, nil
}

// ===== release_agent_version =====

type releaseAgentVersionTool struct{}

func (t *releaseAgentVersionTool) Meta() ToolMeta {
	return ToolMeta{
		Name:     "release_agent_version",
		Category: CategoryAgentVersion,
		Description: "Freeze the agent's current draft into a new version and make it the one production runs. " +
			"**Release is a go-live, not a record**: production entry points (MCP / RPC / endpoints / a flow outside a debug run) run the new definition from the next call, and the version also freezes `AGENT.md`, the two switches, the default reply language and the agent's **private skills** (body + metadata). The draft and older versions are untouched. " +
			"The returned number is the new version; `previous_version` says what production ran before. " +
			"Requires the tenant switch `agents_publish_versions`.",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"agent": map[string]any{"type": "string", "description": "Agent name (as shown by list_agents)"},
				"note":  map[string]any{"type": "string", "description": "Optional short note for the history (what this release changes)"},
			},
			"required": []any{"agent"},
		},
	}
}

func (t *releaseAgentVersionTool) Execute(ctx context.Context, c *Context, args map[string]any) (any, error) {
	if err := requirePublish(c); err != nil {
		return nil, err
	}
	info, err := resolveVersionAgent(ctx, c, args)
	if err != nil {
		return nil, err
	}
	v, previous, err := c.AgentVersions.Release(ctx, info.ID, strings.TrimSpace(argString(args, "note")))
	if err != nil {
		return nil, err
	}
	notes := []string{
		"Production now runs v" + fmt.Sprint(v.Version) + ": callers entering through an endpoint / MCP / RPC / another flow use it on their next call",
	}
	notes = append(notes, agentVersionSelfNote(c, info)...)
	out := map[string]any{
		"agent":    info.Name,
		"agent_id": info.ID,
		"version":  v.Version,
		"current":  v.Version,
		"notes":    notes,
	}
	if previous > 0 && previous != v.Version {
		out["previous_version"] = previous
	} else {
		out["previous_version"] = nil
	}
	return out, nil
}

// ===== rollback_agent_version =====

type rollbackAgentVersionTool struct{}

func (t *rollbackAgentVersionTool) Meta() ToolMeta {
	return ToolMeta{
		Name:     "rollback_agent_version",
		Category: CategoryAgentVersion,
		Description: "Switch production to an existing version (the drawer's \"switch production\"). " +
			"**A pure pointer change**: no new version is created and the draft is untouched - use apply_agent_version to keep editing from an old version instead. Production callers switch on their next call. " +
			"Requires the tenant switch `agents_publish_versions`.",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"agent":   map[string]any{"type": "string", "description": "Agent name (as shown by list_agents)"},
				"version": map[string]any{"type": "integer", "description": "Version number from list_agent_versions"},
			},
			"required": []any{"agent", "version"},
		},
	}
}

func (t *rollbackAgentVersionTool) Execute(ctx context.Context, c *Context, args map[string]any) (any, error) {
	if err := requirePublish(c); err != nil {
		return nil, err
	}
	version, err := agentVersionArg(args)
	if err != nil {
		return nil, err
	}
	info, err := resolveVersionAgent(ctx, c, args)
	if err != nil {
		return nil, err
	}
	if _, err := c.AgentVersions.Rollback(ctx, info.ID, version); err != nil {
		return nil, err
	}
	notes := []string{
		"Production now runs v" + fmt.Sprint(version) + "; the draft is unchanged (release_agent_version would publish the draft as a new version)",
	}
	notes = append(notes, agentVersionSelfNote(c, info)...)
	return map[string]any{
		"agent":    info.Name,
		"agent_id": info.ID,
		"version":  version,
		"current":  version,
		"notes":    notes,
	}, nil
}

// ===== unrelease_agent_version =====

type unreleaseAgentVersionTool struct{}

func (t *unreleaseAgentVersionTool) Meta() ToolMeta {
	return ToolMeta{
		Name:     "unrelease_agent_version",
		Category: CategoryAgentVersion,
		Description: "Take the current version off production: **only the \"current\" flag is cleared** - the version row, its files, the draft, endpoints and grants all stay. " +
			"Production entry points then answer \"no released version\", which is the explicit offline state (not an error to work around). " +
			"It is also the prerequisite for deleting the agent itself or its only version. " +
			"Requires the tenant switch `agents_publish_versions`.",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"agent": map[string]any{"type": "string", "description": "Agent name (as shown by list_agents)"},
			},
			"required": []any{"agent"},
		},
	}
}

func (t *unreleaseAgentVersionTool) Execute(ctx context.Context, c *Context, args map[string]any) (any, error) {
	if err := requirePublish(c); err != nil {
		return nil, err
	}
	info, err := resolveVersionAgent(ctx, c, args)
	if err != nil {
		return nil, err
	}
	version, err := c.AgentVersions.Unrelease(ctx, info.ID)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"agent":      info.Name,
		"agent_id":   info.ID,
		"unreleased": version,
		"current":    nil,
		"notes": []string{
			"v" + fmt.Sprint(version) + " is still in the history and can be brought back with rollback_agent_version; production now answers \"no released version\"",
		},
	}, nil
}

// ===== apply_agent_version =====

type applyAgentVersionTool struct{}

func (t *applyAgentVersionTool) Meta() ToolMeta {
	return ToolMeta{
		Name:     "apply_agent_version",
		Category: CategoryAgentVersion,
		Description: "Load an existing version back into the **draft** (the drawer's \"load into draft\"): production is untouched, afterwards the draft differs from the current version and nothing takes effect until the next release. " +
			"It restores `AGENT.md`, the description, the two switches, the default reply language and the private skill metadata of that version. " +
			"Private skills created **after** that release are kept (they are entities of their own) and named in the returned warnings. " +
			"Use this to keep editing from an old version; use rollback_agent_version to change what production runs. " +
			"Requires the tenant switch `agents_write_versions`.",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"agent":   map[string]any{"type": "string", "description": "Agent name (as shown by list_agents)"},
				"version": map[string]any{"type": "integer", "description": "Version number from list_agent_versions"},
			},
			"required": []any{"agent", "version"},
		},
	}
}

func (t *applyAgentVersionTool) Execute(ctx context.Context, c *Context, args map[string]any) (any, error) {
	if err := requireVersionWrite(c); err != nil {
		return nil, err
	}
	version, err := agentVersionArg(args)
	if err != nil {
		return nil, err
	}
	info, err := resolveVersionAgent(ctx, c, args)
	if err != nil {
		return nil, err
	}
	warnings, err := c.AgentVersions.Apply(ctx, info.ID, version)
	if err != nil {
		return nil, err
	}
	out := map[string]any{
		"agent":    info.Name,
		"agent_id": info.ID,
		"applied":  version,
		"notes": []string{
			"The draft now holds v" + fmt.Sprint(version) + "; production did not change. Read it with read_agent before editing, and release_agent_version to publish",
		},
	}
	if len(warnings) > 0 {
		out["warnings"] = warnings
	}
	return out, nil
}

// ===== delete_agent_version =====

type deleteAgentVersionTool struct{}

func (t *deleteAgentVersionTool) Meta() ToolMeta {
	return ToolMeta{
		Name:     "delete_agent_version",
		Category: CategoryAgentVersion,
		Description: "Delete one **historical** version. The current version is refused (switch production to another version or unrelease first: taking a service offline is not a side effect of pruning history), and so is the last remaining version - the history is never emptied while the agent stays (call `delete_agent` to remove the agent and its whole history). " +
			"Version numbers are never reused: the next release takes the entity's high-water mark + 1, so a deleted version's number is not handed to different content later - `vN` keeps naming exactly one release. " +
			"Requires the tenant switch `agents_write_versions`.",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"agent":   map[string]any{"type": "string", "description": "Agent name (as shown by list_agents)"},
				"version": map[string]any{"type": "integer", "description": "Version number from list_agent_versions"},
			},
			"required": []any{"agent", "version"},
		},
	}
}

func (t *deleteAgentVersionTool) Execute(ctx context.Context, c *Context, args map[string]any) (any, error) {
	if err := requireVersionWrite(c); err != nil {
		return nil, err
	}
	version, err := agentVersionArg(args)
	if err != nil {
		return nil, err
	}
	info, err := resolveVersionAgent(ctx, c, args)
	if err != nil {
		return nil, err
	}
	if err := c.AgentVersions.Delete(ctx, info.ID, version); err != nil {
		return nil, err
	}
	return map[string]any{
		"agent":    info.Name,
		"agent_id": info.ID,
		"deleted":  version,
	}, nil
}

func init() {
	Register(&listAgentVersionsTool{})
	Register(&readAgentVersionTool{})
	Register(&releaseAgentVersionTool{})
	Register(&rollbackAgentVersionTool{})
	Register(&unreleaseAgentVersionTool{})
	Register(&applyAgentVersionTool{})
	Register(&deleteAgentVersionTool{})
}
