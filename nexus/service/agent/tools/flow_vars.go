package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"flame/nexus/shared/flowcheck"
)

// ===== update_flow_vars =====
//
// flow_vars is a declaration, not a bag: the run initialises exactly these names with their type's zero value, and a targets
// row may only write one of them - the executor refuses any other name with `var` (a target never creates a flow variable).
// Before this tool the agent could write a flow variable but had no way to declare one: the only declaration path was the
// console's flow settings, so an agent-built flow that used a flow variable either failed at run time or, before the write was
// refused, created a name that nothing could see in the declaration panel.
//
// One tool rather than a create / update / delete trio, for the same reason as update_flow_arguments: the declaration is a
// single JSON column with no id of its own, so "add one and change another" is one upsert.

type updateFlowVarsTool struct{}

// flowVarTypes is the vocabulary service/flow/core.InitFlowVars understands; anything else would be initialised as a string
// zero value while reading as a different type on the canvas.
var flowVarTypes = map[string]bool{
	"string": true, "number": true, "boolean": true, "object": true,
	"array[string]": true, "array[number]": true, "array[boolean]": true, "array[object]": true,
}

func (t *updateFlowVarsTool) Meta() ToolMeta {
	return ToolMeta{
		Name:     "update_flow_vars",
		Category: CategoryFlowAdmin,
		Description: "Add, change or remove a workflow's flow-variable declaration (flows.flow_vars): set replaces one variable's declaration wholesale by name (adds it when absent), remove deletes by name. " +
			"A `source_type: \"flow\"` targets row may only write a declared name - the run fails with `var` otherwise - so declare the variable (or change its type) **before** the step that writes it, then run_flow to check. " +
			"**Only flow_vars is touched**: name / description / diagram / arguments / limits are never changed (use the node tools for structure). " +
			"Declared variables start each run at their type's zero value, and production calls read the released version, so a formal run only sees this after the user releases again.",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"flow": map[string]any{"type": "string", "description": flowRefHint},
				"set": map[string]any{
					"type": "object",
					"description": "Replace that flow variable's declaration wholesale by name (adds it when the name is absent): " +
						`{"total":{"type":"number","default":"0","description":"running total"}}. ` +
						"type supports string / number / boolean / object / array[string] / array[number] / array[boolean] / array[object]; " +
						"default is the string the console stores (\"0\", \"[]\", or a JSON document), and a declared variable starts each run at its type's zero value when it is empty.",
				},
				"remove": map[string]any{
					"type":  "array",
					"items": map[string]any{"type": "string"},
					"description": "Variable names to delete. Node config is not changed, so a targets row that still writes one of them " +
						"starts failing with `var` - read_flow first and fix those rows too",
				},
			},
			"required": []any{"flow"},
		},
	}
}

func (t *updateFlowVarsTool) Execute(ctx context.Context, c *Context, args map[string]any) (any, error) {
	ref := strings.TrimSpace(argString(args, "flow"))
	if ref == "" {
		return nil, errors.New("flow must not be empty (workflow id or name)")
	}
	if c.Flows == nil {
		return nil, errors.New("flow manager not available")
	}
	setRaw, _ := args["set"].(map[string]any)
	remove, _ := argStringSlice(args, "remove")
	if len(setRaw) == 0 && len(remove) == 0 {
		return nil, errors.New("give at least one of set / remove; use read_flow to inspect the current declaration")
	}
	// The same name in both is incoherent: refuse instead of letting the execution order decide.
	for _, name := range remove {
		if _, both := setRaw[name]; both {
			return nil, fmt.Errorf("flow variable %q is in both set and remove: change it or delete it in one call, not both", name)
		}
	}

	detail, err := c.Flows.Get(ctx, ref, ref)
	if err != nil {
		return nil, err
	}
	if detail == nil {
		return nil, fmt.Errorf("workflow %q does not exist: confirm the name with list_flows first", ref)
	}

	// Decode and change a part: hand-written fields (description, default) must survive an edit that only touches one name.
	vars := map[string]any{}
	if len(detail.FlowVars) > 0 {
		if err := json.Unmarshal(detail.FlowVars, &vars); err != nil {
			return nil, fmt.Errorf("the existing flow_vars declaration is not valid JSON: %w", err)
		}
		if vars == nil {
			vars = map[string]any{}
		}
	}

	for _, name := range remove {
		delete(vars, name)
	}
	for name, spec := range setRaw {
		clean, err := cleanFlowVarDecl(name, spec)
		if err != nil {
			return nil, err
		}
		vars[name] = clean
	}

	merged, err := json.Marshal(vars)
	if err != nil {
		return nil, fmt.Errorf("failed to serialize flow_vars: %w", err)
	}
	if _, err := c.Flows.UpdateFlowVars(ctx, ref, ref, json.RawMessage(merged)); err != nil {
		return nil, err
	}

	// Report what the diagram still does wrong against the new declaration: a targets row writing a name that is not here
	// fails the run with `var`, and this is the only moment the two are visible together. Reported, not refused - the
	// declaration is written, and the caller is usually about to add the row that uses it.
	var warnings []string
	if fs, ferr := flowcheck.DiagramWithDeclarations(detail.Diagram, nil, flowcheck.Declarations{FlowVars: vars}); ferr == nil {
		for _, f := range fs {
			if f.Code == flowcheck.CodeTargetVar {
				warnings = append(warnings, f.Message)
			}
		}
	}

	names := make([]string, 0, len(vars))
	for name := range vars {
		names = append(names, name)
	}
	sort.Strings(names)

	changed := make([]string, 0, len(setRaw)+len(remove))
	for name := range setRaw {
		changed = append(changed, name)
	}
	changed = append(changed, remove...)
	sort.Strings(changed)

	out := map[string]any{
		"flow_id":   detail.ID,
		"flow_name": detail.Name,
		"flow_vars": names,
		"changed":   changed,
	}
	if len(warnings) > 0 {
		out["warnings"] = warnings
	}
	return out, nil
}

// cleanFlowVarDecl validates one declaration and returns the copy that gets stored. The type is the only field the runtime
// reads structurally, so it is checked against InitFlowVars' vocabulary; everything else is carried through untouched.
func cleanFlowVarDecl(name string, spec any) (map[string]any, error) {
	decl, ok := spec.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("flow variable %q must be an object like {\"type\":\"number\",\"default\":\"0\"}, got %T", name, spec)
	}
	clean := make(map[string]any, len(decl))
	for k, v := range decl {
		clean[k] = v
	}
	typ, _ := clean["type"].(string)
	typ = strings.TrimSpace(typ)
	if typ == "" {
		typ = "string" // the console's default; an absent type reads as a string zero value
	}
	if !flowVarTypes[typ] {
		return nil, fmt.Errorf("flow variable %q has type %q, which the runtime does not know: use one of %s",
			name, typ, strings.Join(sortedFlowVarTypes(), " / "))
	}
	clean["type"] = typ
	if def, ok := clean["default"]; ok {
		if _, isString := def.(string); !isString {
			return nil, fmt.Errorf("flow variable %q: default must be a string (the value the console stores, e.g. \"0\" or \"[]\"), got %T", name, def)
		}
	}
	return clean, nil
}

func sortedFlowVarTypes() []string {
	names := make([]string, 0, len(flowVarTypes))
	for name := range flowVarTypes {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}
