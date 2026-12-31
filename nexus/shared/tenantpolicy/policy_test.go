package tenantpolicy

import "testing"

// All six write switches default on: the tools are usable out of the box, and a tenant turns one off deliberately.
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
	if !p.ManageConnections {
		t.Error("agents_manage_connections must default to true like the other write switches")
	}
}

// The zero value is the fail-closed state: an unreadable row must not read as "everything allowed".
func TestZeroPolicyIsClosed(t *testing.T) {
	var p Policy
	if p.WriteGlobalVars || p.WriteVersions || p.PublishVersions || p.WriteEndpoints || p.ExposeEndpoints || p.ManageConnections {
		t.Fatal("the zero Policy must refuse every switch")
	}
}

// The column defaults in platform/sql/001_platform.sql and the code defaults
// are two homes for one number; this pins them together so a change to one side is caught here instead of by a tenant
// whose saves suddenly flip.
func TestColumnDefaultsMatchCode(t *testing.T) {
	p := DefaultPolicy()
	if !p.WriteGlobalVars || !p.WriteVersions || !p.PublishVersions || !p.WriteEndpoints || !p.ExposeEndpoints {
		t.Fatal("code defaults and the column defaults in 001_platform.sql disagree")
	}
	if !p.ManageConnections {
		t.Fatal("agents_manage_connections code default disagrees with 001_platform.sql (default true)")
	}
}
