package tools

import (
	"strings"
	"testing"
)

// A leaf node keeps no locals and the containers do: the policy has to strip one and leave the other alone.
func TestApplyIgnoredConfigDropsLocalsOnLeaf(t *testing.T) {
	leaf := map[string]any{"locals": map[string]any{"x": map[string]any{"type": "string"}}}
	warns := applyIgnoredConfig(leaf, "llm", "new node")
	if _, ok := leaf["locals"]; ok {
		t.Error("config.locals must be dropped on a leaf node")
	}
	if len(warns) != 1 || !strings.Contains(warns[0], "config.locals removed") {
		t.Fatalf("warnings = %v, want one saying config.locals removed", warns)
	}

	container := map[string]any{"locals": map[string]any{"acc": map[string]any{"type": "string"}}}
	if warns := applyIgnoredConfig(container, "loop", "new node"); len(warns) != 0 {
		t.Errorf("warnings = %v, want none for a container", warns)
	}
	if _, ok := container["locals"]; !ok {
		t.Error("a loop keeps its locals")
	}
}

// The two blocks are independent: a process reads no inputs but does keep locals.
func TestApplyIgnoredConfigDropsInputsAndKeepsContainerLocals(t *testing.T) {
	cfg := map[string]any{
		"inputs": map[string]any{"x": map[string]any{"type": "string"}},
		"locals": map[string]any{"y": map[string]any{"type": "string"}},
	}
	warns := applyIgnoredConfig(cfg, "process", "new node")
	if _, ok := cfg["inputs"]; ok {
		t.Error("a process reads no inputs")
	}
	if _, ok := cfg["locals"]; !ok {
		t.Error("a process keeps its locals")
	}
	if len(warns) != 1 {
		t.Fatalf("warnings = %v, want exactly the inputs one", warns)
	}
}
