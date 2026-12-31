package tools

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

// fakeEndpointsAdmin records what the tools asked for and replays a canned answer.
type fakeEndpointsAdmin struct {
	list    []EndpointState
	listErr error

	createdProtocol string
	createdExposed  bool
	createErr       error
	// exposedErr fails only the exposed=true call, so "create it unexposed instead" can be asserted.
	exposedErr error

	setProtocols []string
	setExposed   bool
	setErr       error

	deletedProtocol string
	deleteErr       error
}

func (f *fakeEndpointsAdmin) List(context.Context, string, string) ([]EndpointState, error) {
	if f.listErr != nil {
		return nil, f.listErr
	}
	return f.list, nil
}

func (f *fakeEndpointsAdmin) Create(_ context.Context, targetType, target, protocol string, exposed bool) (*EndpointState, error) {
	if exposed && f.exposedErr != nil {
		return nil, f.exposedErr
	}
	if f.createErr != nil {
		return nil, f.createErr
	}
	f.createdProtocol = protocol
	f.createdExposed = exposed
	return &EndpointState{TargetType: targetType, Target: target, Protocol: protocol, Exposed: exposed}, nil
}

func (f *fakeEndpointsAdmin) SetExposed(_ context.Context, targetType, target string, protocols []string, exposed bool) ([]EndpointState, error) {
	if f.setErr != nil {
		return nil, f.setErr
	}
	f.setProtocols = protocols
	f.setExposed = exposed
	return f.list, nil
}

func (f *fakeEndpointsAdmin) Delete(_ context.Context, _, target, protocol string) error {
	if f.deleteErr != nil {
		return f.deleteErr
	}
	f.deletedProtocol = protocol
	return nil
}

// withEndpointSwitches stubs both endpoint switches for one test: the real check reads platform.tenant_settings, and an
// unstubbed seam answers false (fail closed), so every test that reaches a write has to say which policy it runs under.
func withEndpointSwitches(t *testing.T, write, expose bool) {
	t.Helper()
	prevWrite, prevExpose := writeEndpointsAllowed, exposeEndpointsAllowed
	writeEndpointsAllowed = func(string) bool { return write }
	exposeEndpointsAllowed = func(string) bool { return expose }
	t.Cleanup(func() { writeEndpointsAllowed, exposeEndpointsAllowed = prevWrite, prevExpose })
}

// The list tools are ordinary read-only groups; the write tools stay supervisor-only.
func TestEndpointToolsSplitReadAndWrite(t *testing.T) {
	read := map[string]string{
		"list_agent_endpoints": CategoryAgentEndpointRead,
		"list_flow_endpoints":  CategoryFlowEndpointRead,
	}
	for name, category := range read {
		tool, ok := Get(name)
		if !ok {
			t.Fatalf("%s is not registered", name)
		}
		if got := tool.Meta().Category; got != category || IsSupervisorOnlyTool(name) {
			t.Errorf("%s category = %q, want ordinary read group %q", name, got, category)
		}
	}
	want := map[string]string{
		"create_agent_endpoint":  CategoryAgentEndpoint,
		"delete_agent_endpoint":  CategoryAgentEndpoint,
		"expose_agent_endpoint":  CategoryAgentEndpoint,
		"retract_agent_endpoint": CategoryAgentEndpoint,
		"create_flow_endpoint":   CategoryFlowEndpoint,
		"delete_flow_endpoint":   CategoryFlowEndpoint,
		"expose_flow_endpoint":   CategoryFlowEndpoint,
		"retract_flow_endpoint":  CategoryFlowEndpoint,
	}
	for name, category := range want {
		tool, ok := Get(name)
		if !ok {
			t.Fatalf("%s is not registered", name)
		}
		if got := tool.Meta().Category; got != category {
			t.Errorf("%s category = %q, want %q", name, got, category)
		}
		if !supervisorOnlyCategories[category] {
			t.Errorf("%s category %q is not supervisor-only", name, category)
		}
	}
}

// The read path must not depend on a switch: with both endpoint switches off, asking "is it exposed?" still has to work -
// otherwise the only way to read the state would be a write, and with the switches off there would be no way at all.
func TestListEndpointToolsNeedNoSwitch(t *testing.T) {
	withEndpointSwitches(t, false, false)
	f := &fakeEndpointsAdmin{list: []EndpointState{
		{TargetType: "agent", Target: "poet", Protocol: "mcp", Exposed: true},
		{TargetType: "agent", Target: "poet", Protocol: "rpc", Exposed: false},
	}}

	got, err := (&listAgentEndpointsTool{}).Execute(context.Background(), &Context{EndpointAdmin: f}, map[string]any{"name": "poet"})
	if err != nil {
		t.Fatalf("list_agent_endpoints = %v, want nil (reading has no tenant switch)", err)
	}
	m := got.(map[string]any)
	if m["count"] != 2 {
		t.Errorf("count = %v, want 2", m["count"])
	}
	if exposed, _ := m["exposed"].([]string); strings.Join(exposed, ",") != "mcp" {
		t.Errorf("exposed = %v, want [mcp] (with the switch off rpc must not be reported as reachable)", m["exposed"])
	}

	// flow goes through the same helper; a name is still required.
	if _, err := (&listFlowEndpointsTool{}).Execute(context.Background(),
		&Context{EndpointAdmin: f}, map[string]any{"name": "weekly-report"}); err != nil {
		t.Fatalf("list_flow_endpoints = %v, want nil", err)
	}
	if _, err := (&listAgentEndpointsTool{}).Execute(context.Background(),
		&Context{EndpointAdmin: f}, map[string]any{}); err == nil {
		t.Error("a missing name must be a tool error, not an empty success")
	}
}

// An unknown target keeps the "check the name first" next step, and a context without the manager does not panic.
func TestListEndpointToolsErrorPaths(t *testing.T) {
	f := &fakeEndpointsAdmin{listErr: ErrTargetNotFound}
	_, err := (&listAgentEndpointsTool{}).Execute(context.Background(), &Context{EndpointAdmin: f}, map[string]any{"name": "nope"})
	if err == nil || !strings.Contains(err.Error(), "list_agents") {
		t.Errorf("err = %v, want the ErrTargetNotFound next step naming list_agents", err)
	}
	if _, err := (&listAgentEndpointsTool{}).Execute(context.Background(), &Context{}, map[string]any{"name": "poet"}); err == nil {
		t.Error("a context without EndpointAdmin must report it, not panic")
	}
}

// protocol=rpc on a flow is a managed slot: the tool reports "nothing created" instead of writing.
func TestCreateFlowEndpointRPCIsManaged(t *testing.T) {
	withEndpointSwitches(t, true, true)
	f := &fakeEndpointsAdmin{}
	got, err := (&createFlowEndpointTool{}).Execute(context.Background(), &Context{EndpointAdmin: f}, map[string]any{
		"name":     "weekly-report",
		"protocol": "rpc",
	})
	if err != nil {
		t.Fatalf("create_flow_endpoint(rpc) = %v", err)
	}
	m := got.(map[string]any)
	if m["created"] != false {
		t.Errorf("created = %v, want false", m["created"])
	}
	if !strings.Contains(fmt.Sprint(m["note"]), "expose_flow_endpoint") {
		t.Errorf("note should point at expose_flow_endpoint, got %v", m["note"])
	}
	if f.createdProtocol != "" {
		t.Errorf("the managed rpc slot must not be created, got %q", f.createdProtocol)
	}
}

// An existing slot is reported, not re-created: the model then goes straight to expose / retract.
func TestCreateAgentEndpointReportsExisting(t *testing.T) {
	withEndpointSwitches(t, true, true)
	f := &fakeEndpointsAdmin{list: []EndpointState{{TargetType: "agent", Target: "writer", Protocol: "mcp", Exposed: true}}}
	got, err := (&createAgentEndpointTool{}).Execute(context.Background(), &Context{EndpointAdmin: f}, map[string]any{
		"name":     "writer",
		"protocol": "mcp",
	})
	if err != nil {
		t.Fatalf("create_agent_endpoint = %v", err)
	}
	m := got.(map[string]any)
	if m["created"] != false {
		t.Errorf("created = %v, want false", m["created"])
	}
	if f.createdProtocol != "" {
		t.Errorf("Create must not be called, got %q", f.createdProtocol)
	}
}

// Deleting an exposed endpoint has to name the next step instead of leaking a storage error.
func TestDeleteAgentEndpointExposedAsksForRetract(t *testing.T) {
	withEndpointSwitches(t, true, true)
	f := &fakeEndpointsAdmin{deleteErr: fmt.Errorf("%w: the endpoint is still exposed", ErrEndpointExposed)}
	_, err := (&deleteAgentEndpointTool{}).Execute(context.Background(), &Context{EndpointAdmin: f}, map[string]any{
		"name":     "writer",
		"protocol": "mcp",
	})
	if err == nil {
		t.Fatal("an exposed endpoint must not be deletable")
	}
	if !strings.Contains(err.Error(), "retract_agent_endpoint") {
		t.Errorf("error should point at retract_agent_endpoint, got %v", err)
	}
}

// The flow RPC slot is refused before reaching storage, with the reason spelled out.
func TestDeleteFlowEndpointRPCIsRefused(t *testing.T) {
	withEndpointSwitches(t, true, true)
	f := &fakeEndpointsAdmin{}
	_, err := (&deleteFlowEndpointTool{}).Execute(context.Background(), &Context{EndpointAdmin: f}, map[string]any{
		"name":     "weekly-report",
		"protocol": "rpc",
	})
	if err == nil {
		t.Fatal("deleting a managed rpc endpoint must be refused")
	}
	if !strings.Contains(err.Error(), "expose_flow_endpoint") {
		t.Errorf("error should point at expose_flow_endpoint / retract_flow_endpoint, got %v", err)
	}
	if f.deletedProtocol != "" {
		t.Errorf("Delete must not be called, got %q", f.deletedProtocol)
	}
}

// Protocols are lowercased and de-duplicated before they reach the manager; expose always names at least one.
func TestExposeAgentEndpointNormalizesProtocols(t *testing.T) {
	withEndpointSwitches(t, true, true)
	f := &fakeEndpointsAdmin{}
	_, err := (&exposeAgentEndpointTool{}).Execute(context.Background(), &Context{EndpointAdmin: f}, map[string]any{
		"name":      "writer",
		"protocols": []any{"MCP", "mcp"},
	})
	if err != nil {
		t.Fatalf("expose_agent_endpoint = %v", err)
	}
	if strings.Join(f.setProtocols, ",") != "mcp" {
		t.Errorf("protocols = %v, want [mcp]", f.setProtocols)
	}
	if !f.setExposed {
		t.Error("expose must flip the switch on")
	}
}

// Retract without protocols means "all of them": the manager receives an empty list, not a single guess.
func TestRetractFlowEndpointWithoutProtocolsMeansAll(t *testing.T) {
	withEndpointSwitches(t, true, true)
	f := &fakeEndpointsAdmin{list: []EndpointState{{Protocol: "mcp", Target: "weekly-report"}, {Protocol: "rpc", Target: "weekly-report"}}}
	_, err := (&retractFlowEndpointTool{}).Execute(context.Background(), &Context{EndpointAdmin: f}, map[string]any{
		"name": "weekly-report",
	})
	if err != nil {
		t.Fatalf("retract_flow_endpoint = %v", err)
	}
	if len(f.setProtocols) != 0 {
		t.Errorf("protocols = %v, want empty (= every endpoint)", f.setProtocols)
	}
	if f.setExposed {
		t.Error("retract must flip the switch off")
	}
}

// A protocol outside mcp / rpc is refused at the tool layer, before any storage call.
func TestEndpointToolsRejectUnknownProtocol(t *testing.T) {
	withEndpointSwitches(t, true, true)
	f := &fakeEndpointsAdmin{}
	_, err := (&createAgentEndpointTool{}).Execute(context.Background(), &Context{EndpointAdmin: f}, map[string]any{
		"name":     "writer",
		"protocol": "llm",
	})
	if err == nil {
		t.Fatal("protocol=llm must be refused")
	}
	if f.createdProtocol != "" {
		t.Errorf("Create must not be called, got %q", f.createdProtocol)
	}
}

// A missing target and a never-released flow both have to be actionable, not raw.
func TestEndpointErrorsCarryNextStep(t *testing.T) {
	withEndpointSwitches(t, true, true)
	cases := []struct {
		err  error
		want string
	}{
		{fmt.Errorf("%w: agent \"nobody\"", ErrTargetNotFound), "list_agents"},
		{fmt.Errorf("%w: no released version", ErrEndpointNotReleased), "release a version"},
	}
	for _, tc := range cases {
		f := &fakeEndpointsAdmin{createErr: tc.err}
		_, err := (&createAgentEndpointTool{}).Execute(context.Background(), &Context{EndpointAdmin: f}, map[string]any{
			"name":     "writer",
			"protocol": "mcp",
		})
		if err == nil {
			t.Fatalf("%v: expected an error", tc.err)
		}
		if !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%v: error %q should mention %q", tc.err, err, tc.want)
		}
	}
}

// A context without the manager must say so rather than panic.
func TestEndpointToolsWithoutManager(t *testing.T) {
	withEndpointSwitches(t, true, true)
	_, err := (&exposeFlowEndpointTool{}).Execute(context.Background(), &Context{}, map[string]any{
		"name":      "weekly-report",
		"protocols": []any{"mcp"},
	})
	if err == nil || !strings.Contains(err.Error(), "unavailable") {
		t.Fatalf("want an 'unavailable' error, got %v", err)
	}
}

// Creating with exposed=true before any release must still leave the slot behind: only the switch needs a version, and
// failing outright forces a second create later - the caller has no way back to this point.
func TestCreateAgentEndpointDefersExposureWithoutRelease(t *testing.T) {
	withEndpointSwitches(t, true, true)
	f := &fakeEndpointsAdmin{exposedErr: fmt.Errorf("%w: no released version", ErrEndpointNotReleased)}
	out, err := (&createAgentEndpointTool{}).Execute(context.Background(), &Context{EndpointAdmin: f}, map[string]any{
		"name":     "writer",
		"protocol": "mcp",
		"exposed":  true,
	})
	if err != nil {
		t.Fatalf("create_agent_endpoint = %v", err)
	}
	res, _ := out.(map[string]any)
	if res["created"] != true {
		t.Errorf("the slot should still be created: %v", res)
	}
	rr, ok := res["release_required"].(map[string]any)
	if !ok {
		t.Fatalf("release_required missing: %v", res)
	}
	if rr["target_type"] != "agent" || rr["target"] != "writer" {
		t.Errorf("release_required does not name the target: %v", rr)
	}
	if f.createdExposed {
		t.Error("the retry must create the slot unexposed")
	}
}

// The write switch is the only thing between the model and a new slot: off must refuse before storage.
func TestEndpointWriteRefusedWhenSwitchOff(t *testing.T) {
	withEndpointSwitches(t, false, true)
	f := &fakeEndpointsAdmin{}
	if _, err := (&createAgentEndpointTool{}).Execute(context.Background(), &Context{Schema: "t0", EndpointAdmin: f}, map[string]any{
		"name": "writer", "protocol": "mcp",
	}); err == nil {
		t.Fatal("creating an endpoint must be refused while agents_write_endpoints is off")
	}
	if _, err := (&deleteAgentEndpointTool{}).Execute(context.Background(), &Context{Schema: "t0", EndpointAdmin: f}, map[string]any{
		"name": "writer", "protocol": "mcp",
	}); err == nil {
		t.Fatal("deleting an endpoint must be refused while agents_write_endpoints is off")
	}
	if f.createdProtocol != "" || f.deletedProtocol != "" {
		t.Errorf("storage must not be touched, created=%q deleted=%q", f.createdProtocol, f.deletedProtocol)
	}
	if _, err := (&exposeAgentEndpointTool{}).Execute(context.Background(), &Context{Schema: "t0", EndpointAdmin: f}, map[string]any{
		"name": "writer", "protocols": []any{"mcp"},
	}); err != nil {
		t.Fatalf("the exposure switch is separate and must stay usable: %v", err)
	}
}

// Expose and retract sit on one switch; the slot itself can still be created, just unexposed.
func TestExposeRefusedWhenSwitchOff(t *testing.T) {
	withEndpointSwitches(t, true, false)
	f := &fakeEndpointsAdmin{}
	if _, err := (&exposeFlowEndpointTool{}).Execute(context.Background(), &Context{Schema: "t0", EndpointAdmin: f}, map[string]any{
		"name": "weekly-report", "protocols": []any{"mcp"},
	}); err == nil {
		t.Fatal("exposing must be refused while agents_expose_endpoints is off")
	}
	if _, err := (&retractFlowEndpointTool{}).Execute(context.Background(), &Context{Schema: "t0", EndpointAdmin: f}, map[string]any{
		"name": "weekly-report",
	}); err == nil {
		t.Fatal("retracting must be refused while agents_expose_endpoints is off")
	}
	if _, err := (&createAgentEndpointTool{}).Execute(context.Background(), &Context{Schema: "t0", EndpointAdmin: f}, map[string]any{
		"name": "writer", "protocol": "mcp", "exposed": true,
	}); err == nil {
		t.Fatal("exposed=true is an exposure action and must be refused with the switch off")
	}
	if _, err := (&createAgentEndpointTool{}).Execute(context.Background(), &Context{Schema: "t0", EndpointAdmin: f}, map[string]any{
		"name": "writer", "protocol": "mcp",
	}); err != nil {
		t.Fatalf("creating an unexposed slot should still work: %v", err)
	}
	if f.createdExposed {
		t.Error("the created slot must be unexposed")
	}
}
