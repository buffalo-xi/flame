package tools

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"flame/nexus/shared/tenantpolicy"
)

// ===== flow versions =====
//
// Five write actions and two reads. The writes stay separate because each moves a different thing:
//
//	release   new version, is_current moves        (production changes)
//	rollback  is_current moves only                (production changes, draft untouched)
//	unrelease is_current cleared                   (production goes offline; row / draft / endpoints stay)
//	apply     draft overwritten                    (production untouched)
//	delete    history row removed                  (production untouched; the current one is refused)
//
// The tenant switch is split the same way: agents_publish_versions covers the three that move the production pointer,
// agents_write_versions the two that touch the draft / history. Neither read has a switch: list_flow_versions is the index
// the other five need to name a version at all, and read_flow_version is what lets the model see a released copy without
// loading it into the draft (apply_flow_version is the call that does that).

// writeVersionsAllowed / publishVersionsAllowed are seams: a unit test flips them instead of standing up
// platform.tenant_settings.
var (
	writeVersionsAllowed   = tenantpolicy.WriteVersionsAllowed
	publishVersionsAllowed = tenantpolicy.PublishVersionsAllowed
)

// resolveVersionFlow resolves the workflow once for every tool below; a missing one is an error in the caller's words.
func resolveVersionFlow(ctx context.Context, c *Context, args map[string]any) (*FlowInfo, error) {
	ref := strings.TrimSpace(argString(args, "flow"))
	if ref == "" {
		return nil, errors.New("flow must not be empty (workflow id or name)")
	}
	if c.Flows == nil {
		return nil, errors.New("flow manager not available")
	}
	info, err := c.Flows.Find(ctx, ref, ref)
	if err != nil {
		return nil, err
	}
	if info == nil {
		return nil, fmt.Errorf("workflow %q does not exist: confirm the name with list_flows first", ref)
	}
	return info, nil
}

// requirePublish / requireVersionWrite report the switch in one sentence, with where to turn it back on.
func requirePublish(c *Context) error {
	if publishVersionsAllowed(c.Schema) {
		return nil
	}
	return errors.New("the tenant has not allowed agents to publish versions: ask the user to turn on Settings → Agent permissions → \"allow releasing versions\", or do the release / rollback in the console")
}

func requireVersionWrite(c *Context) error {
	if writeVersionsAllowed(c.Schema) {
		return nil
	}
	return errors.New("the tenant has not allowed agents to edit versions: ask the user to turn on Settings → Agent permissions → \"allow editing version drafts\", or do it in the console")
}

// versionArg reads the required version number; v0 is never a real version, so 0 means "not given".
func versionArg(args map[string]any) (int, error) {
	version := argInt(args, "version")
	if version <= 0 {
		return 0, errors.New("version must be a positive number from list_flow_versions")
	}
	return version, nil
}

// ===== list_flow_versions =====

type listFlowVersionsTool struct{}

func (t *listFlowVersionsTool) Meta() ToolMeta {
	return ToolMeta{
		Name:     "list_flow_versions",
		Category: CategoryFlowVersionRead,
		Description: "List a workflow's versions, newest first: the number, whether it is the one **production runs** (`current`), the note, who released it and when. " +
			"Read-only and always available (no tenant switch). " +
			"`draft_changed` says whether the draft differs from the current version, i.e. whether release_flow_version would produce a new definition at all. " +
			"This is where the numbers for rollback_flow_version / apply_flow_version / delete_flow_version come from - do not guess them. " +
			"`current` is null when nothing is released: production entry points then answer \"no released version yet\".",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"flow": map[string]any{"type": "string", "description": flowRefHint},
			},
			"required": []any{"flow"},
		},
	}
}

func (t *listFlowVersionsTool) Execute(ctx context.Context, c *Context, args map[string]any) (any, error) {
	info, err := resolveVersionFlow(ctx, c, args)
	if err != nil {
		return nil, err
	}
	list, err := c.Flows.ListVersions(ctx, info.ID)
	if err != nil {
		return nil, err
	}
	// One source of truth for "what production runs" and "is the draft ahead of it": the same query behind the console's
	// "has unreleased changes" badge, so the tool and the UI cannot disagree.
	current, draftChanged, err := c.Flows.VersionState(ctx, info.ID)
	if err != nil {
		return nil, err
	}
	var currentOut any
	if current > 0 {
		currentOut = current
	}
	out := map[string]any{
		"flow_id":       info.ID,
		"flow_name":     info.Name,
		"versions":      list,
		"current":       currentOut,
		"draft_changed": draftChanged,
	}
	if len(list) == 0 {
		out["notes"] = []string{"No version yet: production cannot run this workflow until release_flow_version is called (the draft only serves editor debug runs and run_flow trial runs)"}
	}
	return out, nil
}

// ===== read_flow_version =====

type readFlowVersionTool struct{}

func (t *readFlowVersionTool) Meta() ToolMeta {
	return ToolMeta{
		Name:     "read_flow_version",
		Category: CategoryFlowVersionRead,
		Description: "Read one existing version **whole**: the header (which version, whether production runs it, note, who released it and when) plus the definition as it was frozen - name, description, diagram, flow / env variables, entry arguments and limits. " +
			"**Read-only: the draft is not touched.** That is what makes it the way to compare \"what production runs\" against \"what I am editing\". " +
			"Use this when you only need to see an old version: apply_flow_version loads the same content but overwrites the draft. " +
			"The name is the frozen one, so a rename after the release does not change what this version carries. " +
			"Env variables come back by name / type / description only - their values never reach a tool result. " +
			"Numbers come from list_flow_versions; a version that does not exist is an error naming it. " +
			"No tenant switch: this reads, it moves nothing.",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"flow":    map[string]any{"type": "string", "description": flowRefHint},
				"version": map[string]any{"type": "integer", "description": "Version number from list_flow_versions"},
			},
			"required": []any{"flow", "version"},
		},
	}
}

func (t *readFlowVersionTool) Execute(ctx context.Context, c *Context, args map[string]any) (any, error) {
	version, err := versionArg(args)
	if err != nil {
		return nil, err
	}
	info, err := resolveVersionFlow(ctx, c, args)
	if err != nil {
		return nil, err
	}
	def, err := c.Flows.ReadVersion(ctx, info.ID, version)
	if err != nil {
		return nil, err
	}
	// flow_name is the entity's current name; definition.name is the frozen one. Both are sent on purpose: they differ
	// exactly when the flow was renamed after this release, which is the case this tool exists to make visible.
	return map[string]any{
		"flow_id":    info.ID,
		"flow_name":  info.Name,
		"definition": def,
	}, nil
}

// ===== release_flow_version =====

type releaseFlowVersionTool struct{}

func (t *releaseFlowVersionTool) Meta() ToolMeta {
	return ToolMeta{
		Name:     "release_flow_version",
		Category: CategoryFlowVersion,
		Description: "Freeze the current draft into a new version and make it the one production runs. " +
			"**Release is a go-live, not a record**: every production caller (endpoint / MCP / RPC / another flow) runs the new version from its next call. The draft and older versions are untouched. " +
			"The returned version number is the new one; the answer also says which version production was on before. " +
			"Requires the tenant switch `agents_publish_versions`.",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"flow": map[string]any{"type": "string", "description": flowRefHint},
				"note": map[string]any{"type": "string", "description": "Optional short note for the history (what this release changes)"},
			},
			"required": []any{"flow"},
		},
	}
}

func (t *releaseFlowVersionTool) Execute(ctx context.Context, c *Context, args map[string]any) (any, error) {
	if err := requirePublish(c); err != nil {
		return nil, err
	}
	info, err := resolveVersionFlow(ctx, c, args)
	if err != nil {
		return nil, err
	}
	// Best effort: the previous pointer only enriches the answer, never blocks the release.
	previous := 0
	if list, lerr := c.Flows.ListVersions(ctx, info.ID); lerr == nil {
		for _, v := range list {
			if v.Current {
				previous = v.Version
			}
		}
	}
	v, err := c.Flows.ReleaseVersion(ctx, info.ID, strings.TrimSpace(argString(args, "note")))
	if err != nil {
		return nil, err
	}
	out := map[string]any{
		"flow_id":   info.ID,
		"flow_name": info.Name,
		"version":   v.Version,
		"current":   v.Version,
		"notes": []string{
			"Production now runs v" + fmt.Sprint(v.Version) + ": callers that entered through an endpoint / MCP / RPC / another flow use it on their next call",
		},
	}
	if previous > 0 && previous != v.Version {
		out["previous_version"] = previous
	} else if previous == 0 {
		out["previous_version"] = nil
	}
	return out, nil
}

// ===== rollback_flow_version =====

type rollbackFlowVersionTool struct{}

func (t *rollbackFlowVersionTool) Meta() ToolMeta {
	return ToolMeta{
		Name:     "rollback_flow_version",
		Category: CategoryFlowVersion,
		Description: "Switch production to an existing version (the console calls this \"release / rollback\"). " +
			"**A pure pointer change**: no new version is created and the draft is untouched - use apply_flow_version to keep editing from an old version instead. Production callers switch on their next call. " +
			"Requires the tenant switch `agents_publish_versions`.",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"flow":    map[string]any{"type": "string", "description": flowRefHint},
				"version": map[string]any{"type": "integer", "description": "Version number from list_flow_versions"},
			},
			"required": []any{"flow", "version"},
		},
	}
}

func (t *rollbackFlowVersionTool) Execute(ctx context.Context, c *Context, args map[string]any) (any, error) {
	if err := requirePublish(c); err != nil {
		return nil, err
	}
	version, err := versionArg(args)
	if err != nil {
		return nil, err
	}
	info, err := resolveVersionFlow(ctx, c, args)
	if err != nil {
		return nil, err
	}
	v, err := c.Flows.RollbackVersion(ctx, info.ID, version)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"flow_id":   info.ID,
		"flow_name": info.Name,
		"version":   v.Version,
		"current":   v.Version,
		"notes": []string{
			"Production now runs v" + fmt.Sprint(v.Version) + "; the draft is unchanged (release_flow_version would publish the draft as a new version)",
		},
	}, nil
}

// ===== unrelease_flow_version =====

type unreleaseFlowVersionTool struct{}

func (t *unreleaseFlowVersionTool) Meta() ToolMeta {
	return ToolMeta{
		Name:     "unrelease_flow_version",
		Category: CategoryFlowVersion,
		Description: "Take the current version off production: **only the \"current\" flag is cleared** - the version row, its files, the draft, endpoints and grants all stay. " +
			"Production entry points then answer \"no released version yet\", which is the explicit offline state (not an error to work around). " +
			"It is also the prerequisite for deleting the workflow itself (a delete must not be what takes a service down). " +
			"Requires the tenant switch `agents_publish_versions`.",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"flow": map[string]any{"type": "string", "description": flowRefHint},
			},
			"required": []any{"flow"},
		},
	}
}

func (t *unreleaseFlowVersionTool) Execute(ctx context.Context, c *Context, args map[string]any) (any, error) {
	if err := requirePublish(c); err != nil {
		return nil, err
	}
	info, err := resolveVersionFlow(ctx, c, args)
	if err != nil {
		return nil, err
	}
	version, err := c.Flows.UnreleaseVersion(ctx, info.ID)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"flow_id":    info.ID,
		"flow_name":  info.Name,
		"unreleased": version,
		"current":    nil,
		"notes": []string{
			"v" + fmt.Sprint(version) + " is still in the history and can be brought back with rollback_flow_version; production now answers \"no released version yet\"",
		},
	}, nil
}

// ===== apply_flow_version =====

type applyFlowVersionTool struct{}

func (t *applyFlowVersionTool) Meta() ToolMeta {
	return ToolMeta{
		Name:     "apply_flow_version",
		Category: CategoryFlowVersion,
		Description: "Load an existing version back into the **draft** (the console calls this \"use as draft\"): production is untouched, afterwards the draft differs from the current version and nothing takes effect until the next release. " +
			"Use this to keep editing from an old version; use rollback_flow_version to change what production runs. " +
			"Requires the tenant switch `agents_write_versions`.",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"flow":    map[string]any{"type": "string", "description": flowRefHint},
				"version": map[string]any{"type": "integer", "description": "Version number from list_flow_versions"},
			},
			"required": []any{"flow", "version"},
		},
	}
}

func (t *applyFlowVersionTool) Execute(ctx context.Context, c *Context, args map[string]any) (any, error) {
	if err := requireVersionWrite(c); err != nil {
		return nil, err
	}
	version, err := versionArg(args)
	if err != nil {
		return nil, err
	}
	info, err := resolveVersionFlow(ctx, c, args)
	if err != nil {
		return nil, err
	}
	if err := c.Flows.ApplyVersion(ctx, info.ID, version); err != nil {
		return nil, err
	}
	return map[string]any{
		"flow_id":   info.ID,
		"flow_name": info.Name,
		"applied":   version,
		"notes": []string{
			"The draft now holds v" + fmt.Sprint(version) + "; production did not change. Read it with read_flow before editing, and release_flow_version to publish",
		},
	}, nil
}

// ===== delete_flow_version =====

type deleteFlowVersionTool struct{}

func (t *deleteFlowVersionTool) Meta() ToolMeta {
	return ToolMeta{
		Name:     "delete_flow_version",
		Category: CategoryFlowVersion,
		Description: "Delete one **historical** version. The current version is refused (switch production to another version or unrelease first: taking a service offline is not a side effect of pruning history), and so is the last remaining version - the history is never emptied while the flow stays (call `delete_flow` to remove the flow and its whole history). " +
			"Version numbers are never reused: the next release takes the entity's high-water mark + 1, so a deleted version's number is not handed to different content later - `vN` keeps naming exactly one release. " +
			"Requires the tenant switch `agents_write_versions`.",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"flow":    map[string]any{"type": "string", "description": flowRefHint},
				"version": map[string]any{"type": "integer", "description": "Version number from list_flow_versions"},
			},
			"required": []any{"flow", "version"},
		},
	}
}

func (t *deleteFlowVersionTool) Execute(ctx context.Context, c *Context, args map[string]any) (any, error) {
	if err := requireVersionWrite(c); err != nil {
		return nil, err
	}
	version, err := versionArg(args)
	if err != nil {
		return nil, err
	}
	info, err := resolveVersionFlow(ctx, c, args)
	if err != nil {
		return nil, err
	}
	if err := c.Flows.DeleteVersion(ctx, info.ID, version); err != nil {
		return nil, err
	}
	return map[string]any{
		"flow_id":   info.ID,
		"flow_name": info.Name,
		"deleted":   version,
	}, nil
}

func init() {
	Register(&listFlowVersionsTool{})
	Register(&readFlowVersionTool{})
	Register(&releaseFlowVersionTool{})
	Register(&rollbackFlowVersionTool{})
	Register(&unreleaseFlowVersionTool{})
	Register(&applyFlowVersionTool{})
	Register(&deleteFlowVersionTool{})
}
