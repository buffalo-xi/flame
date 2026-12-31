package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"flame/nexus/shared/globalvars"
	globalvarsrepo "flame/nexus/shared/repository/globalvars"
	"flame/nexus/shared/tenantpolicy"
)

// ===== list_global_vars / read_global_var =====
//
// Why these tools exist: global variables are referenced in workflows through node inputs (source_type: "global") and in
// AGENT.md / SKILL.md as `${global_vars.X}`, but the model cannot know their names on its own. Without the list it can only
// guess, and a wrong guess is a hard failure at run time (the error does carry the variable name, but only after a run has
// failed). The skill docs teach "how to use them"; these tools supply "which ones exist" and "what this one is".
//
// Security stance:
//   - list_global_vars **never returns a value**, only name / kind / description / has_value: the common case is a reference
//     by name, and a value in the model context lands in session records and SSE;
//   - read_global_var is the point read, and a secret needs an explicit include_secret=true: the caller has to decide that
//     the value is needed for this turn, instead of every secret being swept into the context by a list call;
//   - include_secret=true stays supervisor-only: the flow-read category is an ordinary grantable group, so an ordinary
//     agent granted it can read names / descriptions / non-secret values, but never a secret value.

type listGlobalVarsTool struct{}

func (t *listGlobalVarsTool) Meta() ToolMeta {
	return ToolMeta{
		Name:     "list_global_vars",
		Category: CategoryFlowRead,
		Description: "List this tenant's global variable names and types (**values are not included**; read_global_var returns the value of one when you really need it, update_global_var writes one when the tenant allows agent writes). Check it before writing node config so the names you use are exact. " +
			"Usage in workflows: add an entry to the node's config.inputs — " +
			"`{\"source_type\": \"global\", \"source_key\": \"<name>\"}` — and reference it in templates as `{{ .input.<name> }}`, " +
			"not `{{.global_vars.<name>}}` (that form is retired; leaving it in a config makes the flow fail to load). " +
			"In AGENT.md / SKILL.md keep using `${global_vars.<name>}`. " +
			"kind has four values: text / number / bool / secret. " +
			"**Never put secret variables into prompts**: using them in llm messages or an intent system_prompt is not blocked but logs a warning, " +
			"and the value ends up in the model context and run records; secrets belong in connection / tool config (http headers, mcp/rpc connection params). " +
			"A misspelled name fails hard at run time — it does not silently run empty.",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"kind": map[string]any{
					"type":        "string",
					"description": "Optional: only list one kind — text / number / bool / secret. Omit for all",
				},
				"keyword": map[string]any{
					"type":        "string",
					"description": "Optional: case-insensitive substring filter on name or description",
				},
			},
			"required": []any{},
		},
	}
}

func (t *listGlobalVarsTool) Execute(ctx context.Context, c *Context, args map[string]any) (any, error) {
	if c == nil || c.Schema == "" {
		return nil, errors.New("missing tenant context (schema is empty)")
	}

	kind := strings.ToLower(strings.TrimSpace(argString(args, "kind")))
	keyword := strings.ToLower(strings.TrimSpace(argString(args, "keyword")))

	rows, err := globalvarsrepo.NewRepository().List(c.Schema)
	if err != nil {
		return nil, err
	}

	items := make([]map[string]any, 0, len(rows))
	for _, r := range rows {
		if kind != "" && strings.ToLower(r.Kind) != kind {
			continue
		}
		if keyword != "" &&
			!strings.Contains(strings.ToLower(r.Name), keyword) &&
			!strings.Contains(strings.ToLower(r.Description), keyword) {
			continue
		}
		items = append(items, map[string]any{
			"name":        r.Name,
			"kind":        r.Kind,
			"description": r.Description,
			// Only "does it have a value": the model does not need the value itself (references go by name), and a value
			// in the context is a leak
			"has_value": r.Value != "",
		})
	}
	sort.Slice(items, func(i, j int) bool {
		return items[i]["name"].(string) < items[j]["name"].(string)
	})

	notes := []string{
		"Values are not returned here: references go by name, and the value is resolved per tenant at run time. read_global_var returns the value of one variable when the name alone is not enough",
		"Workflows: write {\"source_type\": \"global\", \"source_key\": \"<name>\"} into the node's config.inputs, and `{{ .input.<name> }}` in templates; " +
			"AGENT.md / SKILL.md use `${global_vars.<name>}`",
	}
	if len(items) == 0 {
		notes = append(notes, "This tenant has no global variables yet (create them under Settings → Global variables); for configuration use environment variables or ask the user to create one first")
	}

	return map[string]any{
		"total": len(items),
		"items": items,
		"notes": notes,
	}, nil
}

// ===== read_global_var =====
//
// The point read: the list answers "which names exist", this answers "what is the value" for the one case where the name
// alone is not enough - checking the endpoint a run will actually call, comparing an environment before editing a flow,
// explaining a run that resolved to something unexpected.
//
// A secret needs an explicit opt-in (include_secret). The list deliberately withholds values so a routine "what is
// configured" turn does not sweep every credential into the context; a single named read is a decision, and the flag makes
// that decision visible in the arguments that get recorded.

type readGlobalVarTool struct{}

func (t *readGlobalVarTool) Meta() ToolMeta {
	return ToolMeta{
		Name:     "read_global_var",
		Category: CategoryFlowRead,
		Description: "Read one tenant global variable by its exact name, including its value (use list_global_vars first for the names and descriptions). " +
			"value is the stored string, even for kind number / bool. " +
			"A kind=secret variable is withheld unless include_secret=true (supervisor only); the value then enters this conversation and the session record, so read one only when the user asked for it - " +
			"and never copy it into a prompt, a flow config or a document; reference it by name instead (`{\"source_type\":\"global\",\"source_key\":\"<name>\"}` in a flow, `${global_vars.<name>}` in AGENT.md / SKILL.md). " +
			"A misspelled name is an error, not an empty value.",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"name": map[string]any{
					"type":        "string",
					"description": "Exact variable name (case-sensitive); list_global_vars returns the real ones",
				},
				"include_secret": map[string]any{
					"type":        "boolean",
					"description": "Also return the value of a kind=secret variable. Default false: the answer then carries has_value only",
				},
			},
			"required": []any{"name"},
		},
	}
}

func (t *readGlobalVarTool) Execute(ctx context.Context, c *Context, args map[string]any) (any, error) {
	if c == nil || c.Schema == "" {
		return nil, errors.New("missing tenant context (schema is empty)")
	}
	name := strings.TrimSpace(argString(args, "name"))
	if name == "" {
		return nil, errors.New("name must not be empty; use list_global_vars to see the exact names")
	}
	includeSecret := argBool(args, "include_secret")
	if includeSecret && !c.IsSupervisor {
		return nil, errors.New("include_secret is restricted to supervisor agents; ask a supervisor or the user for a secret value, or reference the variable by name")
	}

	row, err := globalvarsrepo.NewRepository().Get(c.Schema, name)
	if err != nil {
		return nil, err
	}
	if row == nil {
		return nil, fmt.Errorf("global variable %q does not exist: confirm the exact name with list_global_vars first", name)
	}
	return globalVarView(row, includeSecret), nil
}

// globalVarView builds the answer for read_global_var. A secret is withheld unless the caller opted in, and the note says
// where the value is about to end up, so the caller can undo that decision in the next turn if it was a mistake.
func globalVarView(row *globalvarsrepo.GlobalVar, includeSecret bool) map[string]any {
	out := map[string]any{
		"name":        row.Name,
		"kind":        row.Kind,
		"description": row.Description,
		"has_value":   row.Value != "",
	}
	notes := []string{
		"In a flow reference the name, do not paste the value: {\"source_type\": \"global\", \"source_key\": \"" + row.Name + "\"}; in AGENT.md / SKILL.md use ${global_vars." + row.Name + "}",
	}
	if row.Kind == globalvarsrepo.KindSecret && !includeSecret {
		notes = append(notes, "This is a secret, so the value is not returned. Pass include_secret=true if this turn really needs it - it then enters this conversation and the session record")
		out["withheld"] = true
		out["notes"] = notes
		return out
	}
	out["value"] = row.Value
	if row.Kind == globalvarsrepo.KindSecret {
		notes = append(notes, "The value of a secret is now in this conversation and in the session record: do not repeat it in prompts, flow configs or documents")
	}
	out["notes"] = notes
	return out
}

// ===== update_global_var =====
//
// The write path. A global variable is tenant-wide: every flow node input, agent document and skill that references the
// name resolves the new value on its next run, with no release step in between. That is why the tool exists only behind a
// tenant switch (platform.tenant_settings.agents_write_global_vars, default on) and why a delete without force is refused
// while anything still references the name.

// GlobalVarInput is one upsert of a global variable.
type GlobalVarInput struct {
	Name        string
	Kind        string
	Description string
	Value       *string // nil = not sent; a secret with an empty value keeps the stored plaintext
}

// GlobalVarInfo is the write receipt: a projection, never the value.
type GlobalVarInfo struct {
	Name        string
	Kind        string
	Description string
	HasValue    bool
}

// GlobalVarDeleteResult reports what a delete did, or what blocks it.
type GlobalVarDeleteResult struct {
	Deleted    bool
	Missing    bool
	References []globalvars.UsageHit // non-empty = refused, these are the sites that would break
}

// GlobalVarsManager is the write surface of {schema}.global_vars, implemented in service/agent.
type GlobalVarsManager interface {
	Upsert(ctx context.Context, in GlobalVarInput) (*GlobalVarInfo, error)
	Delete(ctx context.Context, name string, force bool) (*GlobalVarDeleteResult, error)
}

type updateGlobalVarTool struct{}

func (t *updateGlobalVarTool) Meta() ToolMeta {
	return ToolMeta{
		Name:     "update_global_var",
		Category: CategoryFlowAdmin,
		Description: "Set or delete one tenant global variable ({schema}.global_vars). " +
			"**A global variable is tenant-wide and immediate**: every flow node input, agent document and skill that references the name resolves the new value on its next run, and there is no release step to undo it - prefer a flow environment variable when the value belongs to one flow. " +
			"Use list_global_vars / read_global_var before writing so the name and kind are exact. " +
			"A written `secret` value is stored encrypted and never returned; leaving `value` out (or empty) keeps the stored plaintext, so changing a description never wipes a secret. " +
			"Deleting is refused while anything still references the name (the answer lists the sites); pass force=true only after the user confirmed those references should be fixed. " +
			"Requires the tenant switch `agents_write_global_vars` (Settings → Agent permissions, on by default) - when it is off the call is refused.",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"name": map[string]any{
					"type":        "string",
					"description": "Exact variable name: letters, digits and underscores, not starting with a digit (max 64)",
				},
				"kind": map[string]any{
					"type":        "string",
					"enum":        []any{"text", "secret", "number", "bool"},
					"description": "Variable kind; omit to keep the stored one (default text for a new variable). A number / bool value must parse",
				},
				"description": map[string]any{"type": "string", "description": "Optional human description"},
				"value": map[string]any{
					"type":        "string",
					"description": "Optional value (numbers as strings). Omit to keep the stored value; for kind=secret an empty value always means \"keep\"",
				},
				"delete": map[string]any{"type": "boolean", "description": "Delete the variable instead of writing it"},
				"force": map[string]any{
					"type":        "boolean",
					"description": "With delete: skip the reference scan. Only after the user confirmed those sites should be fixed",
				},
			},
			"required": []any{"name"},
		},
	}
}

func (t *updateGlobalVarTool) Execute(ctx context.Context, c *Context, args map[string]any) (any, error) {
	if c == nil || c.Schema == "" {
		return nil, errors.New("missing tenant context (schema is empty)")
	}
	if !writeGlobalVarsAllowed(c.Schema) {
		return nil, errors.New("the tenant has not allowed agents to write global variables: ask the user to turn on Settings → Agent permissions → \"allow writing global variables\", or change the value by hand")
	}
	if c.GlobalVars == nil {
		return nil, errors.New("global variable manager not available")
	}
	name := strings.TrimSpace(argString(args, "name"))
	if name == "" {
		return nil, errors.New("name must not be empty; use list_global_vars to see the exact names")
	}

	if argBool(args, "delete") {
		result, err := c.GlobalVars.Delete(ctx, name, argBool(args, "force"))
		if err != nil {
			return nil, err
		}
		if result.Missing {
			return nil, fmt.Errorf("global variable %q does not exist: confirm the exact name with list_global_vars first", name)
		}
		if len(result.References) > 0 {
			return nil, fmt.Errorf("%q is still referenced in %d place(s): %s. Those sites break at run time once it is deleted; fix them, or pass force=true if the user confirmed",
				name, len(result.References), globalvars.DescribeHits(result.References))
		}
		return map[string]any{
			"name":    name,
			"deleted": result.Deleted,
			"notes": []string{
				"A deleted global variable is gone for the whole tenant: anything that still reads the name fails at run time",
			},
		}, nil
	}

	// Set: validate here so the error names the argument, then let the manager apply the console rules (secret keep,
	// type check, invalidate).
	if raw, present := args["kind"]; present {
		kind, isString := raw.(string)
		if !isString {
			return nil, fmt.Errorf("kind must be a string, got %T", raw)
		}
		kind = strings.TrimSpace(kind)
		if kind != "" && !globalvars.ValidKind(kind) {
			return nil, fmt.Errorf("kind %q is not one the runtime knows: use text / secret / number / bool", kind)
		}
	}
	if !globalvars.ValidName(name) {
		return nil, fmt.Errorf("global variable name %q is invalid: letters, digits and underscores only, not starting with a digit (max 64)", name)
	}
	value, err := optionalString(args, "value")
	if err != nil {
		return nil, err
	}
	// An empty kind is resolved by the manager (stored kind, else text): it already read the previous row for the
	// secret-keep rule, so the tool does not need a second read.
	kind := strings.TrimSpace(argString(args, "kind"))

	info, err := c.GlobalVars.Upsert(ctx, GlobalVarInput{
		Name:        name,
		Kind:        kind,
		Description: strings.TrimSpace(argString(args, "description")),
		Value:       value,
	})
	if err != nil {
		return nil, err
	}
	out := map[string]any{
		"name":        info.Name,
		"kind":        info.Kind,
		"description": info.Description,
		"has_value":   info.HasValue,
		"notes": []string{
			"The value applies to the whole tenant on the next run of anything that references this name (no release step)",
		},
	}
	if info.Kind == globalvarsrepo.KindSecret {
		out["notes"] = append(out["notes"].([]string),
			"A secret value is not returned by any tool: read_global_var needs include_secret=true, and the value would then enter the conversation")
	}
	return out, nil
}

// writeGlobalVarsAllowed is a seam for tests: the real check reads platform.tenant_settings, which a unit test does not
// have, and stubbing the database just to flip one boolean would test the SQL rather than the tool.
var writeGlobalVarsAllowed = tenantpolicy.WriteGlobalVarsAllowed

// optionalString reads an optional string argument, accepting a JSON number for convenience (values are stored as strings).
func optionalString(args map[string]any, key string) (*string, error) {
	raw, present := args[key]
	if !present || raw == nil {
		return nil, nil
	}
	switch v := raw.(type) {
	case string:
		return &v, nil
	case float64:
		s := strconv.FormatFloat(v, 'f', -1, 64)
		return &s, nil
	case json.Number:
		s := v.String()
		return &s, nil
	default:
		return nil, fmt.Errorf("%s must be a string (numbers as strings), got %T", key, raw)
	}
}

func init() {
	Register(&listGlobalVarsTool{})
	Register(&readGlobalVarTool{})
	Register(&updateGlobalVarTool{})
}
