package executors

import (
	"flame/nexus/service/flow/core"
	"flame/tools/xjson"
)

var _ Executor = (*CodeExecutor)(nil)

type CodeExecutor struct{}

func (e *CodeExecutor) Execute(node *flow.Node, ctx *flow.ExecContext, processID string, nr *flow.NodeResult) error {
	// Set CodeResult
	nr.CodeResult = &flow.CodeResult{}

	// Initialise the output variables (they must be in place before the config is parsed: landing
	// the script's return value depends on these declarations)
	if node.Data != nil && node.Data.Config != nil {
		if outputs, ok := node.Data.Config["outputs"].(map[string]interface{}); ok {
			nr.InitOutputVars(outputs)
			nr.InitOutputBindings(outputs)
		}
		// No config.locals: locals belong to the containers, so a returned key named after one is undeclared here (the
		// tools drop the block, validate_flow reports ignored_locals).
	}

	cfg, err := parseScriptNode(node, ctx, processID, nr)
	if err != nil {
		return err
	}

	scriptResult, err := runScript(ctx, nr, cfg, false)
	if err != nil {
		return err
	}

	if scriptResult == nil {
		// Nothing was returned: no `return` at all, `__return__` left at None, JS undefined / null, a bare lua return.
		// By contract that succeeds (a script may legitimately write nothing), but for a step that declares outputs it is
		// almost always a missing return - the run then reports success with every output at its zero value, which reads
		// as "the value is empty" rather than "the script never returned". One log line makes that visible in the run
		// detail without changing the verdict.
		if len(nr.OutputVars) > 0 {
			nr.AddLogf("script returned no value: every declared output stays at its zero value")
		}
		nr.Finish(flow.StatusSuccess, "", "")
		return nil
	}

	mapResult, ok := scriptResult.(map[string]interface{})
	if !ok {
		return failf(nr, flow.ErrCodeScript, "unexpected return type: "+xjson.MarshalJSON(scriptResult))
	}

	if err := applyScriptResult(nr, mapResult); err != nil {
		return failf(nr, flow.ErrCodeVar, err.Error())
	}

	nr.Finish(flow.StatusSuccess, "", "")
	return nil
}

func (e *CodeExecutor) Capabilities() NodeCapabilities {
	return NodeCapabilities{
		ErrorCodes: []string{flow.ErrCodeScript, flow.ErrCodeCapability, flow.ErrCodeVar, flow.ErrCodeTimeout, flow.ErrCodeBusy, flow.ErrCodeOther},
		Actions:    []flow.ErrorAction{flow.ErrorActionSkip, flow.ErrorActionRetry, flow.ErrorActionHandler},
		HasPost:    true,
	}
}

func NewCodeExecutor() *CodeExecutor {
	return &CodeExecutor{}
}

func init() {
	RegisterExecutor("code", NewCodeExecutor())
}
