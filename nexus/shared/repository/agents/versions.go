package repository

// Agent versions: {schema}.agent_versions.
//
// What differs from flow / skill / tool (and why this snapshot does three extra things):
//  1. the agent directory also holds private skills (agents/<a>/skills/**) - they have no version
//     number of their own and are frozen with this agent version (see nexus/docs/terminology.md);
//  2. the **metadata** of a private skill (description / callable by users / visibility / tool
//     dependencies) goes into the snapshot as well, otherwise "edit the description without
//     releasing" changes what the model sees - freezing the body but not the metadata contradicts itself;
//  3. deprecated private skills (status=3) stay out of the snapshot: keeping the body would leave a
//     way back in - at run time the model cats it under /agent and uses it regardless.
//
// The state machine is the same as flows (terminology.md): release writes a new version and moves the
// production pointer, rollback moves only the pointer, unrelease clears only the pointer, apply writes
// a version back into the draft, and delete prunes history (the current version is refused).
//
// Why this lives here rather than in the console handler: the model tools (release_agent_version and
// friends) need exactly the same snapshot transaction, and a second copy would drift. The columns of
// agent_versions mirror the agents table one by one, which is why the SQL stays next to the agent
// repository instead of in the generic versioning helpers.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"time"

	"flame/nexus/shared/assetpack"
	"flame/nexus/shared/auth"
	"flame/nexus/shared/db"
	"flame/nexus/shared/models"
	"flame/nexus/shared/paths"
	"flame/nexus/shared/storage"
	"flame/nexus/shared/versioning"
	"flame/nexus/shared/versions"
	"flame/tools/xsql"
)

var (
	// ErrVersionNotFound means the requested version number does not exist for this agent.
	ErrVersionNotFound = errors.New("version not found")
	// ErrAgentDeprecated means the agent's row is not modifiable (release / apply / rollback / delete are refused;
	// listing is not, history stays readable).
	ErrAgentDeprecated = errors.New("the agent is deprecated")
	// ErrAgentNotFound means the agent row disappeared between the caller's lookup and the locked read.
	ErrAgentNotFound = errors.New("agent not found")
)

// ErrLastVersion is returned when deleting would remove the only version: with no history left there is
// nothing to roll back to, and the next release restarts at v1 (the number is MAX(existing)+1), reusing a
// number the history already used. It holds after an unrelease too, not only for the current version.
type ErrLastVersion struct{ Version int }

func (e *ErrLastVersion) Error() string {
	return fmt.Sprintf("v%d is the only version and cannot be deleted; release a new version before cleaning up history", e.Version)
}

// AgentVersion is one row of the history, projected for callers (no file bodies, no config blob).
type AgentVersion struct {
	Version       int       `json:"version"`
	Name          string    `json:"name"`
	Description   string    `json:"description"`
	IsCurrent     bool      `json:"is_current"`
	Note          string    `json:"note"`
	CreatedBy     string    `json:"created_by"`
	CreatedByName string    `json:"created_by_name"`
	CreatedAt     time.Time `json:"created_at"`
	FilesCount    int       `json:"files_count"`
	TotalBytes    int64     `json:"total_bytes"`
	PrivateSkills int       `json:"private_skills"` // number of private skills in the snapshot
}

func agentVersionTable(schema string) string { return schema + ".agent_versions" }

// ListAgentVersions returns the history, newest first, without file bodies.
func (r *PostgresRepository) ListAgentVersions(authInfo *auth.AuthInfo, agentID string) ([]AgentVersion, error) {
	rows, err := db.DB.Query(`SELECT v.version, v.name, COALESCE(v.description,''), v.is_current,
			COALESCE(v.note,''), v.created_by, COALESCE(u.name,''), v.created_at,
			COALESCE(jsonb_array_length(v.files), 0),
			COALESCE((SELECT sum((e->>'size')::bigint) FROM jsonb_array_elements(v.files) e), 0),
			COALESCE(jsonb_array_length(v.skills), 0)
		FROM `+agentVersionTable(authInfo.Schema)+` v
		LEFT JOIN `+authInfo.Schema+`.users u ON u.id = v.created_by
		WHERE v.agent_id = $1
		ORDER BY v.version DESC`, agentID)
	if err != nil {
		return nil, fmt.Errorf("failed to read the version history: %w", err)
	}
	defer rows.Close()

	out := make([]AgentVersion, 0)
	for rows.Next() {
		var (
			v         AgentVersion
			createdBy xsql.UUID
			createdAt xsql.Time
		)
		if err := rows.Scan(&v.Version, &v.Name, &v.Description, &v.IsCurrent, &v.Note,
			&createdBy, &v.CreatedByName, &createdAt, &v.FilesCount, &v.TotalBytes,
			&v.PrivateSkills); err != nil {
			return nil, fmt.Errorf("failed to read the version history: %w", err)
		}
		v.CreatedBy = string(createdBy)
		v.CreatedAt = time.Time(createdAt)
		out = append(out, v)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to read the version history: %w", err)
	}
	return out, nil
}

// ReleaseAgentVersion freezes the draft into a new version and makes it current in one transaction:
// production switches immediately, the draft and older versions are untouched.
func (r *PostgresRepository) ReleaseAgentVersion(ctx context.Context, st storage.Storage, authInfo *auth.AuthInfo, inst *models.Agent, note string) (*AgentVersion, error) {
	schema := authInfo.Schema

	// Deprecated private skills stay out of the snapshot: the body remains in the draft, but a released version must
	// not carry it.
	skip, err := versioning.DeprecatedPrivateSkillDirs(schema, inst.ID)
	if err != nil {
		return nil, err
	}
	privates, err := versioning.PrivateSkillsSnapshot(schema, inst.ID)
	if err != nil {
		return nil, err
	}

	tx, err := db.DB.Begin()
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	// Lock the agent row: status must be re-checked under the lock, otherwise a concurrent deprecate slips through, and
	// last_version is read under the same lock so two releases cannot take the same number.
	var status, lastVersion int
	if err := tx.QueryRow(`SELECT status, last_version FROM `+schema+`.agents WHERE id = $1 FOR UPDATE`, inst.ID).
		Scan(&status, &lastVersion); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrAgentNotFound
		}
		return nil, err
	}
	if !models.IsModifiable(status) {
		return nil, ErrAgentDeprecated
	}

	// last_version, not MAX(version): a pruned row must not hand its number to different content later.
	next := lastVersion + 1
	if _, err := tx.Exec(`UPDATE `+schema+`.agents SET last_version = $2 WHERE id = $1`, inst.ID, next); err != nil {
		return nil, err
	}
	dstKey := paths.VersionKey(schema, paths.VersionAgents, inst.Name, next)
	if err := versions.EnsureAbsent(ctx, st, dstKey); err != nil {
		return nil, err
	}

	files, err := versions.Snapshot(ctx, st, paths.AgentsKey(schema, inst.Name), dstKey, paths.AgentEntryFile, skip)
	if err != nil {
		_ = st.DeletePrefix(ctx, dstKey)
		return nil, fmt.Errorf("failed to freeze the version: %w", err)
	}
	rawFiles, err := versions.Encode(files)
	if err != nil {
		_ = st.DeletePrefix(ctx, dstKey)
		return nil, err
	}

	if _, err := tx.Exec(`UPDATE `+agentVersionTable(schema)+`
		SET is_current = false WHERE agent_id = $1 AND is_current`, inst.ID); err != nil {
		_ = st.DeletePrefix(ctx, dstKey)
		return nil, err
	}

	var createdAt xsql.Time
	err = tx.QueryRow(`INSERT INTO `+agentVersionTable(schema)+`
		(agent_id, version, name, description, config, tools_unrestricted, skill_discovery,
		 default_language, files, skills, is_current, note, created_by)
		VALUES ($1,$2,$3,$4,$5,$6,$7,NULLIF($8,''),$9,$10,true,$11,NULLIF($12,'')::uuid)
		RETURNING created_at`,
		inst.ID, next, inst.Name, inst.Description, inst.Config, inst.ToolsUnrestricted,
		inst.SkillDiscovery, inst.DefaultLanguage, rawFiles, privates, note, authInfo.ID).Scan(&createdAt)
	if err != nil {
		_ = st.DeletePrefix(ctx, dstKey)
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		_ = st.DeletePrefix(ctx, dstKey)
		return nil, err
	}

	count, total := versions.Summary(files)
	var skills []json.RawMessage
	_ = json.Unmarshal(privates, &skills)
	return &AgentVersion{
		Version: next, Name: inst.Name, Description: string(inst.Description), IsCurrent: true,
		Note: note, CreatedBy: authInfo.ID, CreatedByName: authInfo.Name,
		CreatedAt: time.Time(createdAt), FilesCount: count, TotalBytes: total, PrivateSkills: len(skills),
	}, nil
}

// ApplyAgentVersion writes a version's definition back into the draft; production is untouched.
//
// The key difference from skill / tool: **skills/ is not wiped**.
//   - a private skill is an entity of its own (it has a row in the skills table), so one missing
//     from the version may simply have been created after the release: wiping the directory would
//     leave an empty skill (a row without a body). The ones the version has come from the manifest.
//
// Returns the warnings the caller should surface (missing files, private skills kept because they are
// newer than the version).
func (r *PostgresRepository) ApplyAgentVersion(ctx context.Context, st storage.Storage, authInfo *auth.AuthInfo, inst *models.Agent, target int) ([]string, error) {
	schema := authInfo.Schema

	tx, err := db.DB.Begin()
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	var status int
	if err := tx.QueryRow(`SELECT status FROM `+schema+`.agents WHERE id = $1 FOR UPDATE`, inst.ID).
		Scan(&status); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrAgentNotFound
		}
		return nil, err
	}
	if !models.IsModifiable(status) {
		return nil, ErrAgentDeprecated
	}

	// Apply = the whole definition back to the draft: besides AGENT.md the version also holds the agent metadata and the
	// private skill metadata and dependencies.
	var (
		rawFiles, rawSkills, rawConfig []byte
		desc                           string
		toolsUnrestricted, discovery   bool
		defaultLanguage                string
	)
	err = tx.QueryRow(`SELECT files, COALESCE(skills,'[]'::jsonb), COALESCE(description,''),
			COALESCE(config,'{}'::jsonb), COALESCE(tools_unrestricted,false), COALESCE(skill_discovery,false),
			COALESCE(default_language,'')
		FROM `+agentVersionTable(schema)+`
		WHERE agent_id = $1 AND version = $2`, inst.ID, target).
		Scan(&rawFiles, &rawSkills, &desc, &rawConfig, &toolsUnrestricted, &discovery, &defaultLanguage)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrVersionNotFound
	}
	if err != nil {
		return nil, err
	}
	files, err := versions.Decode(rawFiles)
	if err != nil {
		return nil, err
	}

	draftKey := paths.AgentsKey(schema, inst.Name)
	srcKey := paths.VersionKey(schema, paths.VersionAgents, inst.Name, target)

	// Clear everything outside skills/ in the draft: AGENT.md and its sibling files are rebuilt from the version, while
	// the whole skills/ tree is kept (see the function comment). A missing directory (or a failed listing) means
	// "nothing to clear": the real error surfaces in the restore step below.
	entries, _ := st.List(ctx, draftKey)
	for _, e := range entries {
		if e.IsDir && e.Name == "skills" {
			continue
		}
		key := path.Join(draftKey, e.Name)
		_ = st.Delete(ctx, key)
		_ = st.DeletePrefix(ctx, key)
	}

	missing, err := assetpack.RestoreFiles(ctx, st, srcKey, draftKey, files)
	if err != nil {
		return nil, fmt.Errorf("failed to apply the version: %w", err)
	}
	// Metadata write-back: with the bodies alone the UI would still show "modified", because the description / config /
	// private skill metadata would still differ.
	if _, err := tx.Exec(`UPDATE `+schema+`.agents
		SET description = $2, config = $3, tools_unrestricted = $4, skill_discovery = $5,
		    default_language = NULLIF($6,''), updated_at = now()
		WHERE id = $1`,
		inst.ID, desc, rawConfig, toolsUnrestricted, discovery, defaultLanguage); err != nil {
		return nil, fmt.Errorf("failed to write the agent metadata back: %w", err)
	}
	// Private skills: write back only the ones this version has (one missing from the snapshot was created after the
	// release, leave it alone).
	if err := versioning.RestoreAgentPrivateSkills(tx, schema, inst.ID, rawSkills); err != nil {
		return nil, fmt.Errorf("failed to write the private skill metadata back: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}

	warnings := make([]string, 0, len(missing))
	for _, p := range missing {
		warnings = append(warnings, "file missing from the snapshot: "+p)
	}
	// A private skill present in the draft but not in this version is kept and named in the warnings (it is an entity of
	// its own; deleting it would leave an empty skill).
	if kept, kerr := versioning.KeptPrivateSkills(ctx, st, draftKey, rawSkills); kerr == nil {
		for _, name := range kept {
			warnings = append(warnings, fmt.Sprintf("private skill %q is not part of this version; the draft copy was kept (not deleted)", name))
		}
	}
	return warnings, nil
}

// RollbackAgentVersion points "the version in use" at this historical version; production changes immediately.
//
// Division of labour with apply (same as flows): rollback only flips is_current, adds no version and leaves the
// draft alone; apply writes the version back to the draft (production untouched), which is what you want when
// continuing from an old version.
func (r *PostgresRepository) RollbackAgentVersion(authInfo *auth.AuthInfo, agentID string, target int) error {
	schema := authInfo.Schema

	tx, err := db.DB.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	// Lock the target version row: this serialises against a concurrent release, so a rollback that just happened is not
	// overwritten by it.
	var one int
	if err := tx.QueryRow(`SELECT 1 FROM `+agentVersionTable(schema)+`
		WHERE agent_id = $1 AND version = $2 FOR UPDATE`, agentID, target).Scan(&one); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrVersionNotFound
		}
		return err
	}
	if _, err := tx.Exec(`UPDATE `+agentVersionTable(schema)+`
		SET is_current = false WHERE agent_id = $1 AND is_current`, agentID); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE `+agentVersionTable(schema)+`
		SET is_current = true WHERE agent_id = $1 AND version = $2`, agentID, target); err != nil {
		return err
	}
	return tx.Commit()
}

// UnreleaseAgentVersion clears is_current only: the version row, its directory, the draft files and the endpoints stay
// as they are, so the agent can be edited and released again. Production runs then report "no released version" - the
// explicit offline state. Deleting the agent needs this step first: a delete must not be the thing that takes a service
// down.
func (r *PostgresRepository) UnreleaseAgentVersion(authInfo *auth.AuthInfo, agentID string) (int, error) {
	tx, err := db.DB.Begin()
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()

	version, err := versions.Unrelease(tx, agentVersionTable(authInfo.Schema), "agent_id", agentID)
	if err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return version, nil
}

// DeleteAgentVersion removes one historical version. The current version is refused (switch production to another
// version or unrelease first: taking a service offline is not a side effect of pruning history), and so is the only
// remaining version.
func (r *PostgresRepository) DeleteAgentVersion(ctx context.Context, st storage.Storage, authInfo *auth.AuthInfo, inst *models.Agent, target int) error {
	schema := authInfo.Schema

	tx, err := db.DB.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var isCurrent bool
	err = tx.QueryRow(`SELECT is_current FROM `+agentVersionTable(schema)+`
		WHERE agent_id = $1 AND version = $2`, inst.ID, target).Scan(&isCurrent)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrVersionNotFound
	}
	if err != nil {
		return err
	}
	// The history keeps at least one row whether or not it is released. This check sits outside the is_current branch
	// on purpose: after an unrelease nothing is current, and that is exactly when the last row used to be deleted.
	var total int
	if err := tx.QueryRow(`SELECT count(*) FROM `+agentVersionTable(schema)+
		` WHERE agent_id = $1`, inst.ID).Scan(&total); err != nil {
		return err
	}
	if total <= 1 {
		return &ErrLastVersion{Version: target}
	}
	if isCurrent {
		return versions.ErrCannotDeleteCurrentVersion
	}

	if err := st.DeletePrefix(ctx, paths.VersionKey(schema, paths.VersionAgents, inst.Name, target)); err != nil {
		return fmt.Errorf("failed to delete the version directory: %w", err)
	}
	if _, err := tx.Exec(`DELETE FROM `+agentVersionTable(schema)+`
		WHERE agent_id = $1 AND version = $2`, inst.ID, target); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	// The last version is gone, so versions/agents/<name> is empty now: drop it too, otherwise a fully deleted history
	// leaves a path that still looks like an entity. Best effort - the row is already committed.
	versions.PruneEmptyEntityDir(ctx, st, paths.VersionEntityKey(schema, paths.VersionAgents, inst.Name))
	return nil
}
