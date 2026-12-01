package flowcheck

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// Globals reports inputs that read a global variable this tenant does not have.
//
// It is the one input check that cannot live in Step: global variables are tenant data, not part of the definition, so the
// caller has to hand in the names it read from the database (validate_flow does, from the tenant's schema). A misspelt
// name is a `config` error at run time - GetVariables resolves the whole batch before the step runs - and config bypasses
// on_error, so neither skip nor retry can rescue the node, and the run message reads like a platform fault rather than a
// typo.
//
// names == nil means "could not read the tenant's variables". That is reported as a warning instead of being skipped
// silently: a validation tool whose answer is "no errors" must not quietly drop one of its checks, or a broken read looks
// exactly like a clean definition. An empty, non-nil map means the tenant really has none, and every reference is reported.
func Globals(diagram json.RawMessage, names map[string]struct{}) []Finding {
	if names == nil {
		return []Finding{{
			Severity: SeverityWarning,
			Code:     CodeGlobalCheckSkipped,
			Message: "could not read this tenant's global variables, so global-variable references were not checked: " +
				"a misspelt name still fails the run with a config error that on_error cannot catch",
		}}
	}
	doc, err := parse(diagram)
	if err != nil {
		return nil
	}
	var out []Finding
	for i := range doc.Nodes {
		n := &doc.Nodes[i]
		if IgnoresInputs(n.Type) {
			continue
		}
		inputs := objectOf(n.Data.Config["inputs"])
		rows := make([]string, 0, len(inputs))
		for name := range inputs {
			rows = append(rows, name)
		}
		sort.Strings(rows)
		for _, name := range rows {
			row := objectOf(inputs[name])
			if row == nil {
				continue
			}
			if sourceType, _ := row["source_type"].(string); sourceType != "global" {
				continue
			}
			key, _ := row["source_key"].(string)
			key = strings.TrimSpace(key)
			if key == "" {
				continue // a row without a source key is input_source's finding, not this one
			}
			if _, ok := names[key]; ok {
				continue
			}
			out = append(out, Finding{
				Severity: SeverityError, Code: CodeUnknownGlobalVar, NodeID: n.ID, NodeType: n.Type,
				Path: "inputs." + name,
				Message: fmt.Sprintf("node %s reads global variable %q, which this tenant does not have: the run fails with a config error that on_error cannot catch (list_global_vars has the real names)",
					n.ID, key),
			})
		}
	}
	return out
}
