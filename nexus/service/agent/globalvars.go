package agent

import (
	"context"
	"fmt"

	"flame/nexus/service/agent/tools"
	varsvc "flame/nexus/shared/globalvars"
	globalvarsrepo "flame/nexus/shared/repository/globalvars"
	"flame/tools/xsql"
)

// globalVarsManager is the write surface behind update_global_var: the console handler and this manager must apply the same
// rules, so both go through shared/globalvars (ValidateValue) and the same repository.
//
// It is deliberately small: list / read are read through the repository directly by the tools, only writes need the
// tenant policy, the secret-keep rule and the reference scan in one place.
type globalVarsManager struct {
	schema string
	userID string
	repo   globalvarsrepo.Repository
}

// NewGlobalVarsManager returns the manager injected into tools.Context.
func NewGlobalVarsManager(schema, userID string) tools.GlobalVarsManager {
	return &globalVarsManager{schema: schema, userID: userID, repo: globalvarsrepo.NewRepository()}
}

// Upsert writes one variable, applying the console's rules: a secret submitted with an empty value keeps the stored
// plaintext (the editor never echoes it back), and a kind mismatch is refused before it is stored.
func (m *globalVarsManager) Upsert(ctx context.Context, in tools.GlobalVarInput) (*tools.GlobalVarInfo, error) {
	prev, err := m.repo.Get(m.schema, in.Name)
	if err != nil {
		return nil, fmt.Errorf("failed to read the current global variables: %w", err)
	}
	// An omitted kind keeps the stored one: the kind decides how the value is parsed at run time, so editing a description
	// must not demote a number to text.
	kind := in.Kind
	if kind == "" {
		if prev != nil && prev.Kind != "" {
			kind = prev.Kind
		} else {
			kind = globalvarsrepo.KindText
		}
	}
	if !varsvc.ValidKind(kind) {
		return nil, fmt.Errorf("kind %q is not one the runtime knows: use text / secret / number / bool", kind)
	}
	value := ""
	if in.Value != nil {
		value = *in.Value
	}
	if kind == globalvarsrepo.KindSecret && value == "" && prev != nil && prev.Kind == globalvarsrepo.KindSecret {
		value = prev.Value
	}
	if err := varsvc.ValidateValue(in.Name, kind, value); err != nil {
		return nil, err
	}

	row := &globalvarsrepo.GlobalVar{
		Name:        in.Name,
		Value:       value,
		Kind:        kind,
		Description: in.Description,
		UpdatedBy:   xsql.UUID(m.userID),
	}
	if err := m.repo.Upsert(m.schema, row); err != nil {
		return nil, fmt.Errorf("failed to save global variable %q: %w", in.Name, err)
	}
	varsvc.Invalidate(m.schema)
	return &tools.GlobalVarInfo{
		Name:        in.Name,
		Kind:        kind,
		Description: in.Description,
		HasValue:    value != "",
	}, nil
}

// Delete removes one variable unless something still references it. The scan failure is an error, not a "no references":
// an incomplete scan's "safe to delete" is exactly the answer that breaks a run days later.
func (m *globalVarsManager) Delete(ctx context.Context, name string, force bool) (*tools.GlobalVarDeleteResult, error) {
	prev, err := m.repo.Get(m.schema, name)
	if err != nil {
		return nil, fmt.Errorf("failed to read the current global variables: %w", err)
	}
	if prev == nil {
		return &tools.GlobalVarDeleteResult{Missing: true}, nil
	}
	if !force {
		hits, serr := varsvc.ScanUsage(m.schema, name)
		if serr != nil {
			return nil, fmt.Errorf("cannot determine the reference surface, deletion refused (pass force=true to delete anyway): %w", serr)
		}
		if len(hits) > 0 {
			return &tools.GlobalVarDeleteResult{References: hits}, nil
		}
	}
	deleted, err := m.repo.Delete(m.schema, name)
	if err != nil {
		return nil, fmt.Errorf("failed to delete global variable %q: %w", name, err)
	}
	varsvc.Invalidate(m.schema)
	return &tools.GlobalVarDeleteResult{Deleted: deleted}, nil
}
