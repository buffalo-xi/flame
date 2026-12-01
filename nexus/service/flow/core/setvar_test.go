package flow

import (
	"strings"
	"testing"
)

// Run-context variables (builtin / env / argument) are read-only inputs of this run; a node must not
// use them as an assignment target. That has to be rejected explicitly instead of falling through to
// "unsupported target type".
func TestSetVariableRejectsReadOnlySources(t *testing.T) {
	ctx := &ExecContext{RunFlowVars: map[string]interface{}{}}

	for _, src := range []string{"builtin", "env", "argument"} {
		err := ctx.SetVariable(map[string]interface{}{
			"source_type": src,
			"source_key":  "session_id",
		}, "rewritten", "")
		if err == nil {
			t.Fatalf("writing through the %s source must be rejected", src)
		}
		if !strings.Contains(err.Error(), "read-only") {
			t.Errorf("the %s error should say read-only, got: %v", src, err)
		}
	}
}

// Without a selected target, say so explicitly instead of an obscure error about an empty source_type.
func TestSetVariableRejectsEmptyTargetType(t *testing.T) {
	ctx := &ExecContext{RunFlowVars: map[string]interface{}{}}
	err := ctx.SetVariable(map[string]interface{}{"source_key": "somewhere"}, "v", "")
	if err == nil || !strings.Contains(err.Error(), "not selected") {
		t.Fatalf("err = %v, want one containing \"not selected\"", err)
	}
}

// A node inside a container body is a different scope: reading its result from outside fails, and the error has to name
// the boundary. "node result not found for id 10" sent the author hunting for a typo when the node existed all along.
func TestNodeReferenceAcrossContainerBoundaryExplainsIt(t *testing.T) {
	inner := &NodeResult{NodeID: "10"}
	ctx := &ExecContext{RunFlowVars: map[string]interface{}{}, ExecutedNodeMap: NewNodeExecMap()}
	ctx.ExecutedNodeMap.Set("3_10", inner) // node 10 runs inside container 3

	_, err := ctx.GetVariable(map[string]interface{}{
		"source_type": "node",
		"source_ref":  "10",
		"source_key":  "inner",
	}, "")
	if err == nil {
		t.Fatal("reading a node inside a container from outside must fail")
	}
	if !strings.Contains(err.Error(), "container") || !strings.Contains(err.Error(), "10") {
		t.Errorf("err = %v, want it to name the node and the container boundary", err)
	}

	// The same reference from inside the body resolves: the lookup walks up, never down.
	value, err := ctx.GetVariable(map[string]interface{}{
		"source_type": "node",
		"source_ref":  "10",
		"source_key":  "inner",
	}, "3")
	if err == nil {
		t.Fatalf("value = %v, want an error: node 10 has no output %q", value, "inner")
	}
	if strings.Contains(err.Error(), "container") {
		t.Errorf("inside the body the node is found; err should be about the missing variable, got %v", err)
	}
}

// A genuinely missing id keeps the short message: pointing at a container boundary that does not exist would be a lie.
func TestNodeReferenceToMissingNodeStaysShort(t *testing.T) {
	ctx := &ExecContext{RunFlowVars: map[string]interface{}{}, ExecutedNodeMap: NewNodeExecMap()}
	_, err := ctx.GetVariable(map[string]interface{}{
		"source_type": "node",
		"source_ref":  "99",
		"source_key":  "x",
	}, "")
	if err == nil || !strings.Contains(err.Error(), "node result not found for id 99") {
		t.Fatalf("err = %v, want the plain not-found message", err)
	}
}

// Flow variables are writable at run time and must not be caught by the two rules above.
func TestSetVariableWritesFlowVar(t *testing.T) {
	ctx := &ExecContext{RunFlowVars: map[string]interface{}{"k": "old"}}
	if err := ctx.SetVariable(map[string]interface{}{
		"source_type": "flow",
		"source_key":  "k",
	}, "new", ""); err != nil {
		t.Fatalf("SetVariable: %v", err)
	}
	if v, _ := GetVarByPath(ctx.RunFlowVars, "k"); v != "new" {
		t.Errorf("k = %v, want new", v)
	}
}
