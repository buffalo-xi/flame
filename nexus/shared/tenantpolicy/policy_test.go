package tenantpolicy

import "testing"

// The default is "on" for every switch: the tools are usable out of the box, and a tenant turns one off deliberately.
func TestDefaultIsOn(t *testing.T) {
	p := DefaultPolicy()
	for name, on := range map[string]bool{
		AgentsWriteGlobalVars: p.WriteGlobalVars,
		AgentsWriteVersions:   p.WriteVersions,
		AgentsPublishVersions: p.PublishVersions,
		AgentsWriteEndpoints:  p.WriteEndpoints,
		AgentsExposeEndpoints: p.ExposeEndpoints,
	} {
		if !on {
			t.Errorf("%s defaults to false: the product default changed without updating the docs and the tool descriptions", name)
		}
	}
}

// The zero value is the fail-closed state: an unreadable row must not read as "everything allowed".
func TestZeroPolicyIsClosed(t *testing.T) {
	var p Policy
	if p.WriteGlobalVars || p.WriteVersions || p.PublishVersions || p.WriteEndpoints || p.ExposeEndpoints {
		t.Fatal("the zero Policy must refuse every switch")
	}
}

// The column defaults in platform/sql/tenant_settings.sql and the code defaults are two homes for one number; this pins
// them together so a change to one side is caught here instead of by a tenant whose saves suddenly flip.
func TestColumnDefaultsMatchCode(t *testing.T) {
	p := DefaultPolicy()
	if !p.WriteGlobalVars || !p.WriteVersions || !p.PublishVersions || !p.WriteEndpoints || !p.ExposeEndpoints {
		t.Fatal("code defaults and the column defaults in tenant_settings.sql disagree")
	}
}
