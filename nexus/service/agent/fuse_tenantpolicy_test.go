package agent

import (
	"testing"

	"flame/nexus/service/agent/toolgrant"
	"flame/nexus/shared/tenantpolicy"
)

// The fuse (supervisor with no grant rows / an unreadable grant table) is the one binding path that does not go through
// the resolver. It therefore has to apply the tenant switches itself: they are a tenant permission, not a grant, so "no
// grant rows" is not a reason to hand the supervisor a class the tenant switched off.
func TestBuiltinToolDefsHonoursTenantPolicy(t *testing.T) {
	caps := map[string]bool{} // no platform capability: exec / browser drop out either way, versions do not
	off := func(key string) bool { return key != tenantpolicy.AgentsPublishVersions }

	namesWithGate := func(policy func(string) bool) map[string]bool {
		t.Helper()
		defs, _ := builtinToolDefs(caps, policy)
		out := make(map[string]bool, len(defs))
		for _, d := range defs {
			out[d.Name] = true
		}
		return out
	}

	blocked := namesWithGate(off)
	if blocked["release_flow_version"] {
		t.Error("release_flow_version was injected although the tenant switched publishing off")
	}
	if blocked["rollback_agent_version"] || blocked["unrelease_skill_version"] {
		t.Error("the whole publishing class must drop out, not just the tool that happened to be checked")
	}
	// Neither the read next to it nor a different class is touched.
	if !blocked["list_flow_versions"] {
		t.Error("list_flow_versions disappeared: reading has no tenant switch")
	}
	if !blocked["apply_flow_version"] {
		t.Error("apply_flow_version disappeared: it is the draft switch, not the publishing one")
	}

	// No policy source (unreadable settings row) = no gate: the fuse keeps its old behaviour, and the tools themselves
	// still refuse the write.
	open := namesWithGate(nil)
	if !open["release_flow_version"] {
		t.Error("with no policy source the fuse must keep binding (the call-time gate still refuses)")
	}
	if len(open) <= len(blocked) {
		t.Errorf("the policy gate removed nothing: open=%d blocked=%d", len(open), len(blocked))
	}
}

// The mapping itself is what makes the fuse filter correct: a built-in tool with no switch must never be dropped by it.
func TestBuiltinToolDefsKeepsUnswitchedTools(t *testing.T) {
	defs, _ := builtinToolDefs(map[string]bool{"exec": true}, func(string) bool { return false })
	if len(defs) == 0 {
		t.Fatal("everything was dropped: the gate must only apply to tools that carry a switch")
	}
	for _, d := range defs {
		for _, ti := range toolgrant.BuiltinTools() {
			if ti.Name == d.Name && ti.TenantPolicy != "" {
				t.Errorf("%s carries a switch and should have been dropped", d.Name)
			}
		}
	}
}
