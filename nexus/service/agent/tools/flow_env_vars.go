package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"flame/nexus/shared/flowcheck"
)

// ===== update_flow_env_vars =====
//
// env_vars is the flow's external configuration: a person creates it in the canvas "Variables" panel, and an `env` input row
// reads it by name. Before this tool the only way to write it was that panel, so an agent-built flow that needed a token had
// to stop and ask the user to add one - and a name that was guessed but never declared fails the run with `config`, which
// bypasses on_error.
//
// What the tool must NOT become: a read path for values. read_flow returns the projection (name / type / description /
// has_value), never a value; this tool only writes, and its receipt repeats the projection.
//
// set merges field by field instead of replacing the entry, because the caller cannot see what it would overwrite: a
// description edit that silently cleared a string value could never be detected afterwards.

type updateFlowEnvVarsTool struct{}

// envVarTypes is the vocabulary service/flow/core.convertEnvVar understands; an unknown type is only reported when the run
// reaches the node, which is exactly the invisible failure this tool exists to prevent.
var envVarTypes = map[string]bool{"string": true, "number": true, "secret": true}

func (t *updateFlowEnvVarsTool) Meta() ToolMeta {
	return ToolMeta{
		Name:     "update_flow_env_vars",
		Category: CategoryFlowAdmin,
		Description: "Add, change or remove a workflow's environment variables (flows.env_vars): set merges one variable by name (adds it when absent), remove deletes by name. " +
			"An `env` input row may only read a declared name - the run fails with a `config` error otherwise, and that bypasses on_error - so declare the variable before wiring `source_type: \"env\"`; read_flow lists the names that exist. " +
			"set merges field by field: a missing `value` keeps the stored one (changing a description never clears a value), `value: \"\"` clears a non-secret, and for a `secret` an empty value means \"unchanged\" (delete and re-add to clear it). " +
			"A `secret` value is stored encrypted and never returned by read_flow (`has_value` only tells whether it is set), so do not invent a credential: leave `value` out and let the user fill it in the canvas. " +
			"**Only env_vars is touched**: name / description / diagram / arguments / flow_vars / limits are never changed. Production calls read the released version, so a formal run only sees the change after the user releases again.",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"flow": map[string]any{"type": "string", "description": flowRefHint},
				"set": map[string]any{
					"type": "object",
					"description": "Merge these variables by name: " +
						`{"API_TOKEN":{"type":"secret","description":"ci token"},"REGION":{"type":"string","value":"eu"}}. ` +
						"type is string / number / secret (default string, and a number's value must parse); value is an optional string (numbers as strings) and omitting it keeps whatever is stored. has_value from read_flow is output-only and ignored.",
				},
				"remove": map[string]any{
					"type":  "array",
					"items": map[string]any{"type": "string"},
					"description": "Variable names to delete. Node config is not changed, so an input row that still reads one of them " +
						"starts failing with a `config` error (which bypasses on_error) - the answer lists those rows as warnings",
				},
			},
			"required": []any{"flow"},
		},
	}
}

func (t *updateFlowEnvVarsTool) Execute(ctx context.Context, c *Context, args map[string]any) (any, error) {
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
		return nil, errors.New("give at least one of set / remove; use read_flow to inspect the current variables")
	}
	removed := make(map[string]bool, len(remove))
	for _, name := range remove {
		name = strings.TrimSpace(name)
		if name == "" {
			return nil, errors.New("remove contains an empty name")
		}
		removed[name] = true
	}

	detail, err := c.Flows.Get(ctx, ref, ref)
	if err != nil {
		return nil, err
	}
	if detail == nil {
		return nil, fmt.Errorf("workflow %q does not exist: confirm the name with list_flows first", ref)
	}

	// The current declaration arrives projected (no values); it is what decides the default type of a partial entry and the
	// has_value in the receipt.
	current := map[string]map[string]any{}
	if len(detail.EnvVars) > 0 {
		if err := json.Unmarshal(detail.EnvVars, &current); err != nil {
			return nil, fmt.Errorf("the existing env_vars declaration is not valid JSON: %w", err)
		}
	}

	set := make(map[string]map[string]any, len(setRaw))
	for rawName, spec := range setRaw {
		name := strings.TrimSpace(rawName)
		if err := validateEnvVarName(name); err != nil {
			return nil, err
		}
		// The same name in both is incoherent: refuse instead of letting the execution order decide (the repository applies
		// remove first, then set, so it would silently mean "set").
		if removed[name] {
			return nil, fmt.Errorf("environment variable %q is in both set and remove: change it or delete it in one call, not both", name)
		}
		oldType := ""
		if entry, ok := current[name]; ok {
			oldType, _ = entry["type"].(string)
		}
		clean, err := cleanEnvVarDecl(name, spec, oldType)
		if err != nil {
			return nil, err
		}
		set[name] = clean
	}
	removes := make([]string, 0, len(removed))
	for name := range removed {
		removes = append(removes, name)
	}
	sort.Strings(removes)

	payload, err := json.Marshal(set)
	if err != nil {
		return nil, fmt.Errorf("failed to serialize env_vars: %w", err)
	}
	if _, err := c.Flows.UpdateEnvVars(ctx, ref, ref, json.RawMessage(payload), removes); err != nil {
		return nil, err
	}

	// Receipt: the projection after the write, built from what was sent plus what was already there (values are never read
	// back, so nothing else is available - and nothing else is needed).
	decl := make(map[string]map[string]any, len(current)+len(set))
	for name, entry := range current {
		decl[name] = entry
	}
	for name := range removed {
		delete(decl, name)
	}
	for name, spec := range set {
		entry := map[string]any{"type": spec["type"], "has_value": false}
		if desc, _ := spec["description"].(string); desc != "" {
			entry["description"] = desc
		}
		value, hasValue := spec["value"].(string)
		old, hadOld := current[name]
		switch {
		case hasValue && value != "":
			entry["has_value"] = true
		case !hasValue:
			// No value key at all: the stored one is kept, whatever the type.
			if oldHas, ok := old["has_value"].(bool); ok && hadOld {
				entry["has_value"] = oldHas
			}
		case spec["type"] == "secret":
			// An empty secret means "unchanged" (the console rule).
			if oldHas, ok := old["has_value"].(bool); ok && hadOld {
				entry["has_value"] = oldHas
			}
		}
		decl[name] = entry
	}
	names := make([]string, 0, len(decl))
	nameSet := make(map[string]bool, len(decl))
	for name := range decl {
		names = append(names, name)
		nameSet[name] = true
	}
	sort.Strings(names)

	changed := make([]string, 0, len(set)+len(removes))
	for name := range set {
		changed = append(changed, name)
	}
	changed = append(changed, removes...)
	sort.Strings(changed)

	// Report what the diagram still does wrong against the new declaration, but only after a removal: adding a name can only
	// fix a row, while deleting one leaves `input row reads env var X, which flows.env_vars does not declare` behind - the run
	// then fails with `config`, past on_error. Reported, not refused: the caller is usually about to fix the row.
	var warnings []string
	if len(removes) > 0 {
		if fs, ferr := flowcheck.DiagramWithDeclarations(detail.Diagram, nil, flowcheck.Declarations{
			FlowVars: flowVarsDecl(detail.FlowVars),
			EnvVars:  nameSet,
		}); ferr == nil {
			for _, f := range fs {
				if f.Code == flowcheck.CodeInputSource {
					warnings = append(warnings, f.Message)
				}
			}
		}
	}

	out := map[string]any{
		"flow_id":   detail.ID,
		"flow_name": detail.Name,
		"env_vars":  decl,
		"names":     names,
		"changed":   changed,
	}
	if len(warnings) > 0 {
		out["warnings"] = warnings
	}
	return out, nil
}

// validateEnvVarName keeps names readable and referenceable: the runtime looks a name up as one exact key, so an empty or
// whitespace-carrying name is a mistake that would only surface as "envVar path X not found" at run time.
func validateEnvVarName(name string) error {
	if name == "" {
		return errors.New("environment variable name must not be empty")
	}
	if strings.IndexFunc(name, unicode.IsSpace) >= 0 {
		return fmt.Errorf("environment variable %q must not contain whitespace (it is looked up as one exact key)", name)
	}
	return nil
}

// cleanEnvVarDecl validates one declaration and returns the copy that gets stored: only type / description / value, because
// the projection the caller saw also carries has_value, which is derived output and must never be written.
//
// A missing type keeps the stored one (set merges by field), falling back to string as the console's default.
func cleanEnvVarDecl(name string, spec any, oldType string) (map[string]any, error) {
	decl, ok := spec.(map[string]any)
	if !ok {
		return nil, fmt.Errorf(`environment variable %q must be an object like {"type":"secret","description":"ci token"}, got %T`, name, spec)
	}
	typ := oldType
	if raw, ok := decl["type"]; ok {
		s, isString := raw.(string)
		if !isString {
			return nil, fmt.Errorf("environment variable %q: type must be a string, got %T", name, raw)
		}
		typ = strings.TrimSpace(s)
	}
	if typ == "" {
		typ = "string"
	}
	if !envVarTypes[typ] {
		return nil, fmt.Errorf("environment variable %q has type %q, which the runtime does not know: use one of string / number / secret", name, typ)
	}

	clean := map[string]any{"type": typ}
	if raw, ok := decl["description"]; ok {
		desc, isString := raw.(string)
		if !isString {
			return nil, fmt.Errorf("environment variable %q: description must be a string, got %T", name, raw)
		}
		clean["description"] = desc
	}
	if raw, ok := decl["value"]; ok {
		value, err := envVarValue(name, raw)
		if err != nil {
			return nil, err
		}
		if typ == "number" && value != "" {
			if _, err := strconv.ParseFloat(value, 64); err != nil {
				return nil, fmt.Errorf("environment variable %q has type number but value %q does not parse: the run would fail with a config error", name, value)
			}
		}
		clean["value"] = value
	}
	return clean, nil
}

// envVarValue accepts a string or a JSON number and returns the stored form (env_vars keeps every value as a string, and
// "0" is what the console writes).
func envVarValue(name string, raw any) (string, error) {
	switch v := raw.(type) {
	case string:
		return v, nil
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64), nil
	case json.Number:
		return v.String(), nil
	case int:
		return strconv.Itoa(v), nil
	case int64:
		return strconv.FormatInt(v, 10), nil
	default:
		return "", fmt.Errorf("environment variable %q: value must be a string (numbers as strings), got %T", name, raw)
	}
}
