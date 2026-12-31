package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// ===== custom tool versions =====
//
// The six write operations mirror agent_versions.go / flow_versions.go / skill_versions.go and the version domain in
// nexus/docs/terminology.md, and read_custom_tool_version is the read next to them (a released copy, no side effect):
//
//	release   new version, is_current moves        (production changes)
//	rollback  is_current moves only                (production changes, draft untouched)
//	unrelease is_current cleared                   (production goes offline; row / draft / grants stay)
//	apply     draft overwritten                    (production untouched)
//	delete    history row removed                  (production untouched; the current one is refused)
//
// What is different from the other three domains: a custom tool is "the directory is the entity, TOOL.json is the definition",
// so a version also freezes a valid TOOL.json (written from the merged view when the draft lacks one). What is **not** frozen
// is `configs`: those are runtime secrets, not definition, and applying an old version must not restore somebody else's values.
//
// Custom tools are always tenant-level, so - unlike skills - there is no ownership split to redirect here.

// CustomToolVersionInfo is one history row, projected for a tool result (no file bodies, no config).
type CustomToolVersionInfo struct {
	Version       int    `json:"version"`
	Current       bool   `json:"current"`
	Note          string `json:"note,omitempty"`
	CreatedByName string `json:"created_by_name,omitempty"`
	CreatedAt     string `json:"created_at,omitempty"`
	FilesCount    int    `json:"files_count"`
	TotalBytes    int64  `json:"total_bytes"`
}

// CustomToolVersionDefinition is the body of read_custom_tool_version: one frozen version whole - the header, the contract
// columns as they were frozen (display name / description / parameter schema / output / language / entry / limits / egress /
// the declared config fields), the file manifest and the content of one file (TOOL.json by default).
//
// `configs` are **not** here, by design: they are runtime values, a version stores '{}' and applying one never restores
// somebody else's values (see the file header). A reader must not mistake that for a missing field.
type CustomToolVersionDefinition struct {
	Version       int    `json:"version"`
	Current       bool   `json:"current"`
	Note          string `json:"note,omitempty"`
	CreatedByName string `json:"created_by_name,omitempty"`
	CreatedAt     string `json:"created_at,omitempty"`

	Name           string          `json:"name"`
	DisplayName    string          `json:"display_name,omitempty"`
	Description    string          `json:"description,omitempty"`
	Parameters     json.RawMessage `json:"parameters,omitempty"`
	Output         json.RawMessage `json:"output,omitempty"`
	Lang           string          `json:"lang"`
	Entry          string          `json:"entry"`
	TimeoutMS      int             `json:"timeout_ms"`
	MaxOutputBytes int             `json:"max_output_bytes"`
	Egress         bool            `json:"egress"`
	// ConfigFields is the *declaration* of the runtime config (names / types / descriptions), never their values.
	ConfigFields json.RawMessage `json:"config_fields,omitempty"`

	Files     []VersionFile `json:"files"`
	File      string        `json:"file"`
	Content   string        `json:"content,omitempty"`
	Truncated bool          `json:"truncated,omitempty"`
}

// CustomToolVersionsManager registers and queries custom tool versions (injected by service/agent; it carries the tenant schema
// and the storage backend). The same convention as AgentVersionsManager: identity and schema are pinned inside the
// implementation and cannot be passed in from the tool layer.
type CustomToolVersionsManager interface {
	// List returns the history (newest first), the current version (0 = nothing released) and whether the draft differs from
	// that current version.
	List(ctx context.Context, name string) ([]CustomToolVersionInfo, int, bool, error)
	// ReadVersion reads one frozen version whole; a missing version is an error naming it. Read-only: never touches the
	// draft (apply_custom_tool_version is the call that overwrites it). file is a manifest path; empty reads TOOL.json.
	ReadVersion(ctx context.Context, name string, version int, file string) (*CustomToolVersionDefinition, error)
	// Release freezes the draft into a new version and makes it current; previous is the version production ran before
	// (0 = none).
	Release(ctx context.Context, name, note string) (v *CustomToolVersionInfo, previous int, err error)
	// Rollback moves only the production pointer.
	Rollback(ctx context.Context, name string, version int) (*CustomToolVersionInfo, error)
	// Unrelease clears only the production pointer and returns the version that went offline.
	Unrelease(ctx context.Context, name string) (int, error)
	// Apply writes a version back into the draft; production is untouched. Returns the warnings to surface.
	Apply(ctx context.Context, name string, version int) ([]string, error)
	// Delete prunes one historical version (the current one and the only remaining one are refused).
	Delete(ctx context.Context, name string, version int) error
}

// resolveCustomToolVersionArgs reads the tool name and requires the manager once for every tool below.
func resolveCustomToolVersionArgs(c *Context, args map[string]any) (string, error) {
	name := strings.TrimSpace(argString(args, "name"))
	if name == "" {
		return "", errors.New("name must not be empty (custom tool name)")
	}
	if c.CustomToolVersions == nil {
		return "", errors.New("custom tool version manager not available")
	}
	return name, nil
}

// customToolVersionArg reads the required version number; v0 is never a real version, so 0 means "not given".
func customToolVersionArg(args map[string]any) (int, error) {
	version := argInt(args, "version")
	if version <= 0 {
		return 0, errors.New("version must be a positive number from list_custom_tool_versions")
	}
	return version, nil
}

// ===== list_custom_tool_versions =====

type listCustomToolVersionsTool struct{}

func (t *listCustomToolVersionsTool) Meta() ToolMeta {
	return ToolMeta{
		Name:     "list_custom_tool_versions",
		Category: CategoryCustomToolVersionRead,
		Description: "List a custom tool's versions, newest first: the number, whether it is the one **production runs** (`current`), the note, who released it, when, how many files it froze. " +
			"Read-only and always available (no tenant switch). " +
			"`draft_changed` says whether the draft differs from the current version, i.e. whether release_custom_tool_version would produce a new definition at all. " +
			"This is where the numbers for rollback_custom_tool_version / apply_custom_tool_version / delete_custom_tool_version come from - do not guess them.",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"name": map[string]any{"type": "string", "description": "Custom tool name (as shown by list_custom_tools; the `custom__` prefix is not part of it)"},
			},
			"required": []any{"name"},
		},
	}
}

func (t *listCustomToolVersionsTool) Execute(ctx context.Context, c *Context, args map[string]any) (any, error) {
	name, err := resolveCustomToolVersionArgs(c, args)
	if err != nil {
		return nil, err
	}
	list, current, draftChanged, err := c.CustomToolVersions.List(ctx, name)
	if err != nil {
		return nil, err
	}
	var currentOut any
	if current > 0 {
		currentOut = current
	}
	out := map[string]any{
		"name":          name,
		"versions":      list,
		"current":       currentOut,
		"draft_changed": draftChanged,
	}
	if len(list) == 0 {
		out["notes"] = []string{"No version yet: a production call has no released definition to run until release_custom_tool_version is called (the draft only serves the editor and trial runs)"}
	}
	return out, nil
}

// ===== read_custom_tool_version =====

type readCustomToolVersionTool struct{}

func (t *readCustomToolVersionTool) Meta() ToolMeta {
	return ToolMeta{
		Name:     "read_custom_tool_version",
		Category: CategoryCustomToolVersionRead,
		Description: "Read one existing version of a custom tool **whole**: the header (which version, whether production runs it, note, who released it and when), the frozen contract (display name, description, parameter schema, output, language, entry, timeout, max output, egress, the declared config fields) and the file manifest. " +
			"By default the content of `TOOL.json` comes back; pass `file` with a path from `files` (e.g. `main.py`) to read another one, capped at " + fmt.Sprint(MaxVersionFileBytes) + " bytes (`truncated: true` says it was cut). " +
			"**Read-only: the draft is not touched**, so this is how to see what production runs without losing the draft (apply_custom_tool_version would overwrite it). " +
			"`configs` are **not** part of a version: they are runtime values and stay as they are, so do not read their absence as a missing field. " +
			"No tenant switch: this reads, it moves nothing.",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"name":    map[string]any{"type": "string", "description": "Custom tool name (as shown by list_custom_tools; the `custom__` prefix is not part of it)"},
				"version": map[string]any{"type": "integer", "description": "Version number from list_custom_tool_versions"},
				"file":    map[string]any{"type": "string", "description": "Optional: a path from the returned `files` manifest; empty reads TOOL.json"},
			},
			"required": []any{"name", "version"},
		},
	}
}

func (t *readCustomToolVersionTool) Execute(ctx context.Context, c *Context, args map[string]any) (any, error) {
	version, err := customToolVersionArg(args)
	if err != nil {
		return nil, err
	}
	name, err := resolveCustomToolVersionArgs(c, args)
	if err != nil {
		return nil, err
	}
	def, err := c.CustomToolVersions.ReadVersion(ctx, name, version, strings.TrimSpace(argString(args, "file")))
	if err != nil {
		return nil, err
	}
	out := map[string]any{
		"name":       name,
		"definition": def,
	}
	if def.Truncated {
		out["notes"] = []string{"The content was cut at " + fmt.Sprint(MaxVersionFileBytes) + " bytes: `files` has the rest of the manifest, and the body can be read from the draft after apply_custom_tool_version (which overwrites it)"}
	}
	return out, nil
}

// ===== release_custom_tool_version =====

type releaseCustomToolVersionTool struct{}

func (t *releaseCustomToolVersionTool) Meta() ToolMeta {
	return ToolMeta{
		Name:     "release_custom_tool_version",
		Category: CategoryCustomToolVersion,
		Description: "Freeze the custom tool's current draft directory into a new version and make it the one production runs. " +
			"**Release is a go-live, not a record**: calls to `custom__<name>` from outside a debug run run the new script from the next call. " +
			"The version freezes the scripts, `TOOL.json` (argument / output schema, entry, timeout, egress) - but **not** `configs`, which are runtime values and keep their current content. " +
			"The returned number is the new version; `previous_version` says what production ran before. " +
			"Requires the tenant switch `agents_publish_versions`.",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"name": map[string]any{"type": "string", "description": "Custom tool name (as shown by list_custom_tools; the `custom__` prefix is not part of it)"},
				"note": map[string]any{"type": "string", "description": "Optional short note for the history (what this release changes)"},
			},
			"required": []any{"name"},
		},
	}
}

func (t *releaseCustomToolVersionTool) Execute(ctx context.Context, c *Context, args map[string]any) (any, error) {
	if err := requirePublish(c); err != nil {
		return nil, err
	}
	name, err := resolveCustomToolVersionArgs(c, args)
	if err != nil {
		return nil, err
	}
	v, previous, err := c.CustomToolVersions.Release(ctx, name, strings.TrimSpace(argString(args, "note")))
	if err != nil {
		return nil, err
	}
	out := map[string]any{
		"name":    name,
		"version": v.Version,
		"current": v.Version,
		"notes": []string{
			"Production now runs v" + fmt.Sprint(v.Version) + ": `custom__" + name + "` runs the new definition from the next call",
		},
	}
	if previous > 0 && previous != v.Version {
		out["previous_version"] = previous
	} else {
		out["previous_version"] = nil
	}
	return out, nil
}

// ===== rollback_custom_tool_version =====

type rollbackCustomToolVersionTool struct{}

func (t *rollbackCustomToolVersionTool) Meta() ToolMeta {
	return ToolMeta{
		Name:     "rollback_custom_tool_version",
		Category: CategoryCustomToolVersion,
		Description: "Switch production to an existing version of a custom tool (the console's \"switch production\"). " +
			"**A pure pointer change**: no new version is created and the draft is untouched - use apply_custom_tool_version to keep editing from an old version instead. Production calls switch on their next call. " +
			"Requires the tenant switch `agents_publish_versions`.",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"name":    map[string]any{"type": "string", "description": "Custom tool name (as shown by list_custom_tools; the `custom__` prefix is not part of it)"},
				"version": map[string]any{"type": "integer", "description": "Version number from list_custom_tool_versions"},
			},
			"required": []any{"name", "version"},
		},
	}
}

func (t *rollbackCustomToolVersionTool) Execute(ctx context.Context, c *Context, args map[string]any) (any, error) {
	if err := requirePublish(c); err != nil {
		return nil, err
	}
	version, err := customToolVersionArg(args)
	if err != nil {
		return nil, err
	}
	name, err := resolveCustomToolVersionArgs(c, args)
	if err != nil {
		return nil, err
	}
	if _, err := c.CustomToolVersions.Rollback(ctx, name, version); err != nil {
		return nil, err
	}
	return map[string]any{
		"name":    name,
		"version": version,
		"current": version,
		"notes": []string{
			"Production now runs v" + fmt.Sprint(version) + "; the draft is unchanged (release_custom_tool_version would publish the draft as a new version)",
		},
	}, nil
}

// ===== unrelease_custom_tool_version =====

type unreleaseCustomToolVersionTool struct{}

func (t *unreleaseCustomToolVersionTool) Meta() ToolMeta {
	return ToolMeta{
		Name:     "unrelease_custom_tool_version",
		Category: CategoryCustomToolVersion,
		Description: "Take a custom tool's current version off production: **only the \"current\" flag is cleared** - the version row and its files stay, the draft stays, and the grant rows stay. " +
			"Production calls to `custom__<name>` then have no released definition to run (the explicit offline state, not an error to work around). " +
			"It is also the prerequisite for deleting the tool itself or its only version. " +
			"Requires the tenant switch `agents_publish_versions`.",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"name": map[string]any{"type": "string", "description": "Custom tool name (as shown by list_custom_tools; the `custom__` prefix is not part of it)"},
			},
			"required": []any{"name"},
		},
	}
}

func (t *unreleaseCustomToolVersionTool) Execute(ctx context.Context, c *Context, args map[string]any) (any, error) {
	if err := requirePublish(c); err != nil {
		return nil, err
	}
	name, err := resolveCustomToolVersionArgs(c, args)
	if err != nil {
		return nil, err
	}
	version, err := c.CustomToolVersions.Unrelease(ctx, name)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"name":       name,
		"unreleased": version,
		"current":    nil,
		"notes": []string{
			"v" + fmt.Sprint(version) + " is still in the history and can be brought back with rollback_custom_tool_version; production now has no released version of this tool",
		},
	}, nil
}

// ===== apply_custom_tool_version =====

type applyCustomToolVersionTool struct{}

func (t *applyCustomToolVersionTool) Meta() ToolMeta {
	return ToolMeta{
		Name:     "apply_custom_tool_version",
		Category: CategoryCustomToolVersion,
		Description: "Load an existing version of a custom tool back into the **draft** (the console's \"load into draft\"): production is untouched, afterwards the draft differs from the current version and nothing takes effect until the next release. " +
			"It restores the script directory and the contract metadata (argument schema / output / entry / timeout / max output / egress) of that version. `configs` are **not** restored - they are runtime values, and an old version must not bring back somebody else's secrets. " +
			"Use this to keep editing from an old version; use rollback_custom_tool_version to change what production runs. " +
			"Requires the tenant switch `agents_write_versions`.",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"name":    map[string]any{"type": "string", "description": "Custom tool name (as shown by list_custom_tools; the `custom__` prefix is not part of it)"},
				"version": map[string]any{"type": "integer", "description": "Version number from list_custom_tool_versions"},
			},
			"required": []any{"name", "version"},
		},
	}
}

func (t *applyCustomToolVersionTool) Execute(ctx context.Context, c *Context, args map[string]any) (any, error) {
	if err := requireVersionWrite(c); err != nil {
		return nil, err
	}
	version, err := customToolVersionArg(args)
	if err != nil {
		return nil, err
	}
	name, err := resolveCustomToolVersionArgs(c, args)
	if err != nil {
		return nil, err
	}
	warnings, err := c.CustomToolVersions.Apply(ctx, name, version)
	if err != nil {
		return nil, err
	}
	out := map[string]any{
		"name":    name,
		"applied": version,
		"notes": []string{
			"The draft now holds v" + fmt.Sprint(version) + "; production did not change. Read it with list_files / read_file or list_custom_tools before editing, and release_custom_tool_version to publish",
		},
	}
	if len(warnings) > 0 {
		out["warnings"] = warnings
	}
	return out, nil
}

// ===== delete_custom_tool_version =====

type deleteCustomToolVersionTool struct{}

func (t *deleteCustomToolVersionTool) Meta() ToolMeta {
	return ToolMeta{
		Name:     "delete_custom_tool_version",
		Category: CategoryCustomToolVersion,
		Description: "Delete one **historical** version of a custom tool. The current version is refused (switch production to another version or unrelease first: taking a tool offline is not a side effect of pruning history), and so is the last remaining version - the history is never emptied while the tool stays (call `delete_custom_tool` to remove the tool and its whole history). " +
			"The draft and the version in production are untouched. Version numbers are never reused: the next release takes the entity's high-water mark + 1, so a deleted version's number is not handed to different content later - `vN` keeps naming exactly one release. " +
			"Requires the tenant switch `agents_write_versions`.",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"name":    map[string]any{"type": "string", "description": "Custom tool name (as shown by list_custom_tools; the `custom__` prefix is not part of it)"},
				"version": map[string]any{"type": "integer", "description": "Version number from list_custom_tool_versions"},
			},
			"required": []any{"name", "version"},
		},
	}
}

func (t *deleteCustomToolVersionTool) Execute(ctx context.Context, c *Context, args map[string]any) (any, error) {
	if err := requireVersionWrite(c); err != nil {
		return nil, err
	}
	version, err := customToolVersionArg(args)
	if err != nil {
		return nil, err
	}
	name, err := resolveCustomToolVersionArgs(c, args)
	if err != nil {
		return nil, err
	}
	if err := c.CustomToolVersions.Delete(ctx, name, version); err != nil {
		return nil, err
	}
	return map[string]any{
		"name":    name,
		"deleted": version,
	}, nil
}

func init() {
	Register(&listCustomToolVersionsTool{})
	Register(&readCustomToolVersionTool{})
	Register(&releaseCustomToolVersionTool{})
	Register(&rollbackCustomToolVersionTool{})
	Register(&unreleaseCustomToolVersionTool{})
	Register(&applyCustomToolVersionTool{})
	Register(&deleteCustomToolVersionTool{})
}
