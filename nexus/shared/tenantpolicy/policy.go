// Package tenantpolicy reads and writes the per-tenant policy switches stored in platform.tenant_settings.
//
// A switch is a permission, not a limit: the code default is what the product allows out of the box, and a tenant may
// turn it off (or on, when the default is off). That is the opposite direction from shared/agentconfig, where a tenant
// row can only tighten a platform ceiling - keep the two apart.
//
// The switches are boolean columns, one per switch: a missing row means "all defaults", and a row saved with every
// switch on is the same state. Reads are deliberately not cached - a policy switch is a security decision, and the same
// reasoning as shared/capabilitypolicy applies: a stale "yes" for five minutes is the failure mode we cannot accept. The
// read is one primary-key lookup, and it only happens on the tool call that needs it.
package tenantpolicy

import (
	"database/sql"
	"errors"
	"fmt"
	"log"
	"strings"

	"flame/nexus/shared/config"
	"flame/nexus/shared/db"
	"flame/tools/xsql"
)

// The switch keys. Each one is a permission the code grants by default (see the Default* constants) and a tenant may
// withdraw; the split is by blast radius, not by tool:
//
//	agents_write_global_vars  writes to {schema}.global_vars - tenant-wide, immediate
//	agents_write_versions     the draft side of versioning: apply a version into the draft, delete a historical version
//	agents_publish_versions   the production side: release, rollback (switch production to a version), unrelease
//	agents_write_endpoints    the endpoint slots of an agent / flow: create one, delete one (a slot alone stays unexposed)
//	agents_expose_endpoints   the exposure switch: expose to callers outside the tenant, retract back
//	agents_manage_connections MCP/RPC connection management by the super agent (default on)
//
// Versioning keeps two keys because "prepare but do not publish" is a real tenant policy, while splitting further would
// create incoherent states (release allowed but rollback not: the agent cannot undo its own mistake). Endpoints split the
// same way and for the same reason: a slot nobody exposed only serves calls from inside the tenant, so creating or
// deleting one is structural, while expose / retract decides whether an outside caller can reach the tenant at all -
// and retract stays with expose so the agent can always undo the exposure it made.
const (
	AgentsWriteGlobalVars = "agents_write_global_vars"
	AgentsWriteVersions   = "agents_write_versions"
	AgentsPublishVersions = "agents_publish_versions"
	AgentsWriteEndpoints  = "agents_write_endpoints"
	AgentsExposeEndpoints = "agents_expose_endpoints"

	// AgentsManageConnections governs the super agent's connection-creation tools (default on, matching the
	// other write switches): creating an MCP/RPC connection reaches an external URL and may store a credential
	// resolved from a secret global variable. Reads are not governed by this switch.
	AgentsManageConnections = "agents_manage_connections"
)

// Product defaults: all six write switches are on. A tenant withdraws one deliberately; reading is never
// governed by these switches.
const (
	DefaultAgentsWriteGlobalVars   = true
	DefaultAgentsWriteVersions     = true
	DefaultAgentsPublishVersions   = true
	DefaultAgentsWriteEndpoints    = true
	DefaultAgentsExposeEndpoints   = true
	DefaultAgentsManageConnections = true
)

// Policy is one tenant's effective switch set: every field is filled (defaults applied), never "unknown".
type Policy struct {
	WriteGlobalVars   bool `json:"agents_write_global_vars"`
	WriteVersions     bool `json:"agents_write_versions"`
	PublishVersions   bool `json:"agents_publish_versions"`
	WriteEndpoints    bool `json:"agents_write_endpoints"`
	ExposeEndpoints   bool `json:"agents_expose_endpoints"`
	ManageConnections bool `json:"agents_manage_connections"`
}

// DefaultPolicy is what an unsaved tenant gets. The column defaults in platform/sql/001_platform.sql carry the same
// values, so a fresh row and no row mean the same thing.
func DefaultPolicy() Policy {
	return Policy{
		WriteGlobalVars:   DefaultAgentsWriteGlobalVars,
		WriteVersions:     DefaultAgentsWriteVersions,
		PublishVersions:   DefaultAgentsPublishVersions,
		WriteEndpoints:    DefaultAgentsWriteEndpoints,
		ExposeEndpoints:   DefaultAgentsExposeEndpoints,
		ManageConnections: DefaultAgentsManageConnections,
	}
}

func tableName() string {
	return config.Cfg.Database.PlatformSchema + ".tenant_settings"
}

// Load reads the switches. A missing row is "all defaults", not an error. A read failure returns the zero Policy: every
// field false is the fail-closed direction the *Allowed wrappers rely on, and the error tells the caller to say so.
func Load(schema string) (Policy, error) {
	p := DefaultPolicy()
	err := db.DB.QueryRow(`SELECT agents_write_global_vars, agents_write_versions, agents_publish_versions,
			agents_write_endpoints, agents_expose_endpoints, agents_manage_connections
		FROM `+tableName()+` WHERE tenant_id = $1`, schema).
		Scan(&p.WriteGlobalVars, &p.WriteVersions, &p.PublishVersions, &p.WriteEndpoints, &p.ExposeEndpoints, &p.ManageConnections)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return p, nil
	case err != nil:
		return Policy{}, err
	}
	return p, nil
}

// allowed is the one read path for the *Allowed wrappers: a read failure answers "no" - the write would fail on the
// same database anyway, and answering "yes" on an unreadable policy is how a broken deployment silently becomes a
// permissive one.
func allowed(schema string, pick func(Policy) bool) bool {
	p, err := Load(schema)
	if err != nil {
		log.Printf("[tenantpolicy] read %s for %q failed, refusing the action: %v", tableName(), schema, err)
		return false
	}
	return pick(p)
}

// Lookup reads the switches once and returns a predicate addressed by switch key, for a caller that has to decide
// about a whole set in one pass (tool-grant resolution maps one switch onto many tools, and one read per tool would
// mean a dozen queries per run start).
//
// It skips the gate rather than closing it on failure: a nil return means "no gate", because this predicate is used to
// *explain* a resolution, never to authorise a write - the *Allowed wrappers above still fail closed at the call site,
// which is what keeps a broken deployment from becoming a permissive one. An unknown key answers true for the same
// reason (a stale mapping must not drop a tool).
func Lookup(schema string) func(key string) bool {
	p, err := Load(schema)
	if err != nil {
		log.Printf("[tenantpolicy] read %s for %q failed, leaving the explanation gate off: %v", tableName(), schema, err)
		return nil
	}
	return func(key string) bool {
		switch key {
		case AgentsWriteGlobalVars:
			return p.WriteGlobalVars
		case AgentsWriteVersions:
			return p.WriteVersions
		case AgentsPublishVersions:
			return p.PublishVersions
		case AgentsWriteEndpoints:
			return p.WriteEndpoints
		case AgentsExposeEndpoints:
			return p.ExposeEndpoints
		case AgentsManageConnections:
			return p.ManageConnections
		}
		return true
	}
}

// WriteGlobalVarsAllowed reports whether agents may write this tenant's global variables.
func WriteGlobalVarsAllowed(schema string) bool {
	return allowed(schema, func(p Policy) bool { return p.WriteGlobalVars })
}

// WriteVersionsAllowed reports whether agents may edit the draft side of versioning (apply / delete a historical version).
func WriteVersionsAllowed(schema string) bool {
	return allowed(schema, func(p Policy) bool { return p.WriteVersions })
}

// PublishVersionsAllowed reports whether agents may move the production pointer (release / rollback / unrelease).
func PublishVersionsAllowed(schema string) bool {
	return allowed(schema, func(p Policy) bool { return p.PublishVersions })
}

// WriteEndpointsAllowed reports whether agents may create / delete an endpoint slot.
func WriteEndpointsAllowed(schema string) bool {
	return allowed(schema, func(p Policy) bool { return p.WriteEndpoints })
}

// ExposeEndpointsAllowed reports whether agents may expose / retract an endpoint.
func ExposeEndpointsAllowed(schema string) bool {
	return allowed(schema, func(p Policy) bool { return p.ExposeEndpoints })
}

// ManageConnectionsAllowed reports whether agents may create MCP/RPC connections (default on, fail-closed on read error).
func ManageConnectionsAllowed(schema string) bool {
	return allowed(schema, func(p Policy) bool { return p.ManageConnections })
}

// Update writes the switches named in set, in one statement: unnamed columns keep their value, and a first save takes
// the column default for them. Only the five known keys are accepted; an unknown key is ignored rather than written
// (there is no column to write it to).
func Update(schema string, set map[string]bool, updatedBy string) error {
	order := []string{
		AgentsWriteGlobalVars, AgentsWriteVersions, AgentsPublishVersions,
		AgentsWriteEndpoints, AgentsExposeEndpoints, AgentsManageConnections,
	}
	cols := make([]string, 0, len(set))
	args := []any{schema}
	phs := []string{"$1"}
	for _, key := range order {
		value, ok := set[key]
		if !ok {
			continue
		}
		cols = append(cols, key)
		args = append(args, value)
		phs = append(phs, fmt.Sprintf("$%d", len(args)))
	}
	if len(cols) == 0 {
		return errors.New("nothing to update: no known switch in the request")
	}
	var by any
	if updatedBy != "" {
		by = xsql.UUID(updatedBy)
	}
	args = append(args, by)
	phs = append(phs, fmt.Sprintf("$%d", len(args)))

	assign := make([]string, 0, len(cols)+2)
	for _, col := range cols {
		assign = append(assign, col+" = EXCLUDED."+col)
	}
	assign = append(assign, "updated_by = EXCLUDED.updated_by", "updated_at = now()")

	_, err := db.DB.Exec(`INSERT INTO `+tableName()+` (tenant_id, `+strings.Join(cols, ", ")+`, updated_by)
		VALUES (`+strings.Join(phs, ", ")+`)
		ON CONFLICT (tenant_id) DO UPDATE SET `+strings.Join(assign, ", "), args...)
	return err
}
