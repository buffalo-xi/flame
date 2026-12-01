package toolgrant

import (
	"testing"

	"flame/nexus/shared/tenantpolicy"
)

// The grant panel and search_tools show what can be bound. A class the tenant switched off cannot be - so the tool has to
// be listed as unavailable with the switch named, instead of looking grantable and then silently missing from the run.
func TestCatalogMarksTenantPolicyOff(t *testing.T) {
	cat := NewCatalog("t0", nil, true).
		WithTenantPolicy(func(key string) bool { return key != tenantpolicy.AgentsPublishVersions })

	byName := map[string]ToolInfo{}
	for _, ti := range cat.VisibleBuiltinTools() {
		byName[ti.Name] = ti
	}

	blocked, ok := byName["release_flow_version"]
	if !ok {
		t.Fatal("release_flow_version is missing from the built-in list")
	}
	if blocked.Available {
		t.Error("release_flow_version is still offered although the tenant switched publishing off")
	}
	if blocked.UnavailableKind != UnavailableTenantPolicy || blocked.UnavailableCode != UnavailableCodeTenantPolicy {
		t.Errorf("attribution = (%q, %q), want (%q, %q)",
			blocked.UnavailableKind, blocked.UnavailableCode, UnavailableTenantPolicy, UnavailableCodeTenantPolicy)
	}
	if blocked.UnavailableParams["switch"] != tenantpolicy.AgentsPublishVersions {
		t.Errorf("params.switch = %q, want %q (the UI names the switch from it)",
			blocked.UnavailableParams["switch"], tenantpolicy.AgentsPublishVersions)
	}
	if blocked.UnavailableReason == "" {
		t.Error("no readable reason: older clients and logs fall back to it")
	}

	// The read next to it has no switch: gating the index would leave the model unable to name a version at all.
	if list := byName["list_flow_versions"]; !list.Available || list.UnavailableKind != "" {
		t.Errorf("list_flow_versions = %+v, want it available and unattributed", list)
	}
	// A different class is untouched by this switch.
	if apply := byName["apply_flow_version"]; !apply.Available {
		t.Errorf("apply_flow_version = %+v, want it available (it is the write switch, not the publish one)", apply)
	}
}

// A card whose every member is blocked must not look grantable; a card with at least one live member must stay grantable
// (its blocked members carry their own badge), otherwise the panel would hide the half of a version card that still works.
func TestGroupCardLiftBlockedMembers(t *testing.T) {
	dead := ToolInfo{
		Name: "release_flow_version", Available: false,
		UnavailableKind: UnavailableTenantPolicy, UnavailableCode: UnavailableCodeTenantPolicy,
		UnavailableParams: map[string]string{"switch": tenantpolicy.AgentsPublishVersions},
		UnavailableReason: "reason",
	}
	live := ToolInfo{Name: "list_flow_versions", Available: true}

	allDead := GroupInfo{Available: true, Items: []ToolInfo{dead, dead}}
	allDead.liftBlockedMembers(allDead.Items)
	if allDead.Available {
		t.Error("a card with no usable member is still offered as available")
	}
	if allDead.UnavailableKind != UnavailableTenantPolicy || allDead.UnavailableCode != UnavailableCodeTenantPolicy {
		t.Errorf("lifted attribution = (%q, %q), want (%q, %q)",
			allDead.UnavailableKind, allDead.UnavailableCode, UnavailableTenantPolicy, UnavailableCodeTenantPolicy)
	}
	if allDead.UnavailableParams["switch"] != tenantpolicy.AgentsPublishVersions || allDead.UnavailableReason == "" {
		t.Errorf("lifted reason = %+v, want the member's switch and sentence", allDead)
	}

	partial := GroupInfo{Available: true, Items: []ToolInfo{dead, live}}
	partial.liftBlockedMembers(partial.Items)
	if !partial.Available || partial.UnavailableKind != "" {
		t.Errorf("card = %+v, want it available: it still contains a usable tool", partial)
	}
}

// No policy source = no gate: the catalog must behave exactly as before (unit tests, an unreadable settings row).
func TestCatalogWithoutTenantPolicy(t *testing.T) {
	cat := NewCatalog("t0", nil, true)
	for _, ti := range cat.VisibleBuiltinTools() {
		if ti.UnavailableKind == UnavailableTenantPolicy {
			t.Fatalf("%s is marked tenant-blocked although no policy was injected", ti.Name)
		}
	}
}
