package agent

// Skill versions for the built-in tools: list / release / rollback / unrelease / apply / delete on a **tenant-level** skill.
//
// Only tenant-level skills are covered (skills.agent_id IS NULL). A private skill lives inside its owning agent's root, so its
// version number is the agent's - the tools refuse it and point at the agent-version family (see docs/terminology.md).
//
// The SQL is the same transaction the console handlers use (admin/skills/versions.go); it lives here rather than in the skills
// repository because the tools need model-facing sentences ("what should I do next") instead of HTTP error codes.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"time"

	"flame/nexus/service/agent/tools"
	"flame/nexus/shared/assetpack"
	"flame/nexus/shared/db"
	"flame/nexus/shared/models"
	"flame/nexus/shared/paths"
	skills "flame/nexus/shared/repository/skills"
	"flame/nexus/shared/storage"
	"flame/nexus/shared/versioning"
	"flame/nexus/shared/versions"
	"flame/tools/xsql"
)

// skillVersionsManager implements tools.SkillVersionsManager. The schema / user / storage are frozen here and cannot be passed
// in from the tool layer - the same convention as agentVersionsManager, so "which tenant may be written" never depends on what
// the model passed.
type skillVersionsManager struct {
	schema string
	userID string
	st     storage.Storage
	repo   skills.Repository
}

// NewSkillVersionsManager creates tools.SkillVersionsManager (tenant schema, current user and storage fixed).
func NewSkillVersionsManager(schema, userID string, st storage.Storage) tools.SkillVersionsManager {
	return &skillVersionsManager{
		schema: schema,
		userID: userID,
		st:     st,
		repo:   skills.NewRepository(),
	}
}

func (m *skillVersionsManager) table() string { return m.schema + ".skill_versions" }

// draftKey is the draft directory of a tenant-level skill; the version domain sits next to it (see shared/paths).
func (m *skillVersionsManager) draftKey(name string) string {
	return path.Join(paths.SkillsKey(m.schema), name)
}

// skill loads the row a write needs and refuses a private skill: it has no version number of its own.
func (m *skillVersionsManager) skill(skillID string) (*models.Skill, error) {
	s, err := m.repo.Get(m.schema, skillID)
	if err != nil {
		return nil, err
	}
	if s == nil {
		return nil, errors.New("skill no longer exists")
	}
	if string(s.AgentID) != "" {
		return nil, fmt.Errorf("skill %q is private: its version is the version of the agent that owns it, so release / roll back the agent instead (release_agent_version)", s.Name)
	}
	return s, nil
}

// modifiable reports the deprecated state in one sentence, with the way out.
func skillModifiable(s *models.Skill, action string) error {
	if s.IsModifiable() {
		return nil
	}
	return fmt.Errorf("skill %q is deprecated: switch it back to normal before you %s", s.Name, action)
}

func (m *skillVersionsManager) List(ctx context.Context, skillID string) ([]tools.SkillVersionInfo, int, bool, error) {
	s, err := m.skill(skillID)
	if err != nil {
		return nil, 0, false, err
	}
	rows, err := versioning.ListVersionRows(m.schema, m.table(), "skill_id", s.ID)
	if err != nil {
		return nil, 0, false, err
	}
	out := make([]tools.SkillVersionInfo, 0, len(rows))
	current := 0
	for _, row := range rows {
		info := tools.SkillVersionInfo{
			Version:       row.Version,
			Current:       row.Current,
			Note:          row.Note,
			CreatedByName: row.CreatedByName,
			FilesCount:    row.FilesCount,
			TotalBytes:    row.TotalBytes,
		}
		if !row.CreatedAt.IsZero() {
			info.CreatedAt = row.CreatedAt.Format(time.RFC3339)
		}
		if info.Current {
			current = info.Version
		}
		out = append(out, info)
	}
	// Best effort: "unchanged" is useful, but a failed state read must not hide the history.
	draftChanged := false
	if _, changed := versioning.SkillVersionState(ctx, m.st, m.schema, s); changed {
		draftChanged = true
	}
	return out, current, draftChanged, nil
}

// ReadVersion answers read_skill_version: the frozen metadata, the manifest and one body from the version directory.
//
// A private skill never reaches here: m.skill refuses it with the redirect to the owning agent's version, which is the
// same sentence list_skill_versions gives (a private skill has no version of its own).
func (m *skillVersionsManager) ReadVersion(ctx context.Context, skillID string, version int, file string) (*tools.SkillVersionDefinition, error) {
	s, err := m.skill(skillID)
	if err != nil {
		return nil, err
	}
	var (
		def       tools.SkillVersionDefinition
		createdAt xsql.Time
		rawMeta   []byte
		rawFiles  []byte
		rawDeps   []byte
	)
	err = db.DB.QueryRow(`SELECT v.version, v.is_current, COALESCE(v.note,''), COALESCE(u.name,''), v.created_at,
			v.name, COALESCE(v.description,''), COALESCE(v.metadata,'{}'::jsonb), COALESCE(v.user_invocable,false),
			COALESCE(v.command_dispatch,''), COALESCE(v.command_tool,''), COALESCE(v.restricted,false),
			v.files, COALESCE(v.tool_deps,'[]'::jsonb)
		FROM `+m.table()+` v
		LEFT JOIN `+m.schema+`.users u ON u.id = v.created_by
		WHERE v.skill_id = $1 AND v.version = $2`, s.ID, version).
		Scan(&def.Version, &def.Current, &def.Note, &def.CreatedByName, &createdAt,
			&def.Name, &def.Description, &rawMeta, &def.UserInvocable,
			&def.CommandDispatch, &def.CommandTool, &def.Restricted, &rawFiles, &rawDeps)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("v%d does not exist on skill %q: call list_skill_versions for the real numbers", version, s.Name)
	}
	if err != nil {
		return nil, err
	}
	if !createdAt.IsZero() {
		def.CreatedAt = time.Time(createdAt).Format(time.RFC3339)
	}
	if len(rawMeta) > 0 {
		def.Metadata = json.RawMessage(rawMeta)
	}
	if len(rawDeps) > 0 {
		// The snapshot's own shape (type + ref); decoded here rather than through versioning so the tool result does not
		// depend on that package's unexported type.
		var deps []struct {
			Type string `json:"type"`
			Ref  string `json:"ref"`
		}
		if err := json.Unmarshal(rawDeps, &deps); err != nil {
			return nil, fmt.Errorf("failed to read the tool dependencies of v%d: %w", version, err)
		}
		for _, d := range deps {
			def.ToolDeps = append(def.ToolDeps, tools.VersionToolDep{Type: d.Type, Ref: d.Ref})
		}
	}
	files, err := versions.Decode(rawFiles)
	if err != nil {
		return nil, err
	}
	def.Files = versionFiles(files)

	rel := file
	if rel == "" {
		rel = paths.SkillEntryFile
	}
	dir := paths.VersionKey(m.schema, paths.VersionSkills, s.Name, version)
	content, truncated, err := versionFileContent(ctx, m.st, dir, files, rel)
	if err != nil {
		return nil, err
	}
	def.File, def.Content, def.Truncated = rel, content, truncated
	return &def, nil
}

func (m *skillVersionsManager) Release(ctx context.Context, skillID, note string) (*tools.SkillVersionInfo, int, error) {
	note, err := versions.NormalizeNote(note)
	if err != nil {
		return nil, 0, err
	}
	s, err := m.skill(skillID)
	if err != nil {
		return nil, 0, err
	}
	if err := skillModifiable(s, "release a version"); err != nil {
		return nil, 0, err
	}
	// Best effort: the previous pointer only enriches the answer, never blocks the release.
	previous := 0
	if err := db.DB.QueryRow(`SELECT version FROM `+m.table()+`
		WHERE skill_id = $1 AND is_current`, s.ID).Scan(&previous); err != nil && !errors.Is(err, sql.ErrNoRows) {
		previous = 0
	}

	srcKey := m.draftKey(s.Name)
	tx, err := db.DB.Begin()
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = tx.Rollback() }()

	// Lock the entity row: a concurrent rename or release queues up here, a status change in the middle of a release is
	// blocked too, and last_version is read under the same lock so two releases cannot take the same number.
	var status, lastVersion int
	if err := tx.QueryRow(`SELECT status, last_version FROM `+m.schema+`.skills WHERE id = $1 FOR UPDATE`, s.ID).
		Scan(&status, &lastVersion); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, 0, errors.New("skill no longer exists")
		}
		return nil, 0, err
	}
	if !models.IsModifiable(status) {
		return nil, 0, fmt.Errorf("skill %q is deprecated: switch it back to normal before you release a version", s.Name)
	}

	// last_version, not MAX(version): a pruned row must not hand its number to different content later.
	next := lastVersion + 1
	if _, err := tx.Exec(`UPDATE `+m.schema+`.skills SET last_version = $2 WHERE id = $1`, s.ID, next); err != nil {
		return nil, 0, err
	}
	dstKey := paths.VersionKey(m.schema, paths.VersionSkills, s.Name, next)
	if err := versions.EnsureAbsent(ctx, m.st, dstKey); err != nil {
		return nil, 0, err
	}

	files, err := versions.Snapshot(ctx, m.st, srcKey, dstKey, paths.SkillEntryFile, nil)
	if err != nil {
		_ = m.st.DeletePrefix(ctx, dstKey)
		return nil, 0, fmt.Errorf("failed to freeze the version: %w", err)
	}
	rawFiles, err := versions.Encode(files)
	if err != nil {
		_ = m.st.DeletePrefix(ctx, dstKey)
		return nil, 0, err
	}
	// Tool dependencies are the skill's **declaration** and part of its definition: without them a production read gets an
	// empty dependency set (the body is there, the tools never arrive, and nothing reports an error).
	deps, err := versioning.SkillToolDepsSnapshot(m.schema, s.ID)
	if err != nil {
		_ = m.st.DeletePrefix(ctx, dstKey)
		return nil, 0, fmt.Errorf("failed to read the tool dependencies: %w", err)
	}

	if _, err := tx.Exec(`UPDATE `+m.table()+` SET is_current = false WHERE skill_id = $1 AND is_current`, s.ID); err != nil {
		_ = m.st.DeletePrefix(ctx, dstKey)
		return nil, 0, err
	}

	var createdAt xsql.Time
	err = tx.QueryRow(`INSERT INTO `+m.table()+`
		(skill_id, version, name, description, metadata, user_invocable, command_dispatch,
		 command_tool, restricted, files, tool_deps, is_current, note, created_by)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,true,$12,NULLIF($13,'')::uuid)
		RETURNING created_at`,
		s.ID, next, s.Name, s.Description, s.Metadata, s.UserInvocable, s.CommandDispatch,
		s.CommandTool, s.Restricted, rawFiles, deps, note, m.userID).Scan(&createdAt)
	if err != nil {
		_ = m.st.DeletePrefix(ctx, dstKey)
		return nil, 0, err
	}
	if err := tx.Commit(); err != nil {
		_ = m.st.DeletePrefix(ctx, dstKey)
		return nil, 0, err
	}

	count, total := versions.Summary(files)
	info := &tools.SkillVersionInfo{
		Version:       next,
		Current:       true,
		Note:          note,
		CreatedByName: m.userName(),
		FilesCount:    count,
		TotalBytes:    total,
	}
	if !createdAt.IsZero() {
		info.CreatedAt = time.Time(createdAt).Format(time.RFC3339)
	}
	return info, previous, nil
}

// userName resolves the current user's display name for the release result (best effort: the history read fills it anyway).
func (m *skillVersionsManager) userName() string {
	if m.userID == "" {
		return ""
	}
	var name string
	if err := db.DB.QueryRow(`SELECT COALESCE(name,'') FROM `+m.schema+`.users WHERE id = $1`, m.userID).Scan(&name); err != nil {
		return ""
	}
	return name
}

func (m *skillVersionsManager) Rollback(_ context.Context, skillID string, version int) (*tools.SkillVersionInfo, error) {
	s, err := m.skill(skillID)
	if err != nil {
		return nil, err
	}
	if err := skillModifiable(s, "switch versions"); err != nil {
		return nil, err
	}

	tx, err := db.DB.Begin()
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	var one int
	if err := tx.QueryRow(`SELECT 1 FROM `+m.table()+`
		WHERE skill_id = $1 AND version = $2 FOR UPDATE`, s.ID, version).Scan(&one); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("v%d does not exist on skill %q: call list_skill_versions for the real numbers", version, s.Name)
		}
		return nil, err
	}
	if _, err := tx.Exec(`UPDATE `+m.table()+` SET is_current = false WHERE skill_id = $1 AND is_current`, s.ID); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`UPDATE `+m.table()+` SET is_current = true WHERE skill_id = $1 AND version = $2`, s.ID, version); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &tools.SkillVersionInfo{Version: version, Current: true}, nil
}

func (m *skillVersionsManager) Unrelease(_ context.Context, skillID string) (int, error) {
	s, err := m.skill(skillID)
	if err != nil {
		return 0, err
	}
	tx, err := db.DB.Begin()
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()

	version, err := versions.Unrelease(tx, m.table(), "skill_id", s.ID)
	if err != nil {
		if errors.Is(err, versions.ErrNoReleasedVersion) {
			return 0, fmt.Errorf("nothing is released for skill %q, so there is nothing to unrelease", s.Name)
		}
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return version, nil
}

func (m *skillVersionsManager) Apply(ctx context.Context, skillID string, version int) ([]string, error) {
	s, err := m.skill(skillID)
	if err != nil {
		return nil, err
	}
	if err := skillModifiable(s, "apply a version"); err != nil {
		return nil, err
	}

	tx, err := db.DB.Begin()
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	// Lock the entity row: serialise with release so the draft cannot be rewritten halfway through the copy
	var status int
	if err := tx.QueryRow(`SELECT status FROM `+m.schema+`.skills WHERE id = $1 FOR UPDATE`, s.ID).
		Scan(&status); err != nil {
		return nil, err
	}
	if !models.IsModifiable(status) {
		return nil, fmt.Errorf("skill %q is deprecated: switch it back to normal before you apply a version", s.Name)
	}

	// Apply = the whole definition back into the draft: besides the body, the metadata and the dependency declaration are
	// frozen in the version too
	var (
		rawFiles []byte
		rawDeps  []byte
		rawMeta  []byte
		meta     versioning.SkillMeta
	)
	err = tx.QueryRow(`SELECT files, COALESCE(description,''), COALESCE(metadata,'{}'::jsonb),
			COALESCE(user_invocable,false), COALESCE(command_dispatch,''), COALESCE(command_tool,''),
			COALESCE(restricted,true), COALESCE(tool_deps,'[]'::jsonb)
		FROM `+m.table()+`
		WHERE skill_id = $1 AND version = $2`, s.ID, version).
		Scan(&rawFiles, &meta.Description, &rawMeta, &meta.UserInvocable,
			&meta.CommandDispatch, &meta.CommandTool, &meta.Restricted, &rawDeps)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("v%d does not exist on skill %q: call list_skill_versions for the real numbers", version, s.Name)
	}
	if err != nil {
		return nil, err
	}
	meta.Metadata = rawMeta
	files, err := versions.Decode(rawFiles)
	if err != nil {
		return nil, err
	}

	draftKey := m.draftKey(s.Name)
	srcKey := paths.VersionKey(m.schema, paths.VersionSkills, s.Name, version)
	if err := m.st.DeletePrefix(ctx, draftKey); err != nil {
		return nil, fmt.Errorf("failed to clear the draft directory: %w", err)
	}
	missing, err := assetpack.RestoreFiles(ctx, m.st, srcKey, draftKey, files)
	if err != nil {
		return nil, fmt.Errorf("failed to apply the version: %w", err)
	}
	// Write the metadata and the dependency declaration back too: copying only the body would leave the definition showing
	// "modified" after an apply (description / visibility / dependencies would still differ from the version).
	meta.Name = s.Name
	if err := versioning.RestoreSkillRow(tx, m.schema, s.ID, meta); err != nil {
		return nil, fmt.Errorf("failed to write the skill metadata back: %w", err)
	}
	// The visibility declaration rolls back with the version while the allow-list (bindings) stays as it is -
	// restricted=true with an empty allow-list would mean "nobody can discover it", so it is healed and named in warnings.
	visibilityReset, err := versioning.EnsureSkillVisibility(tx, m.schema, s.ID)
	if err != nil {
		return nil, fmt.Errorf("failed to verify skill visibility: %w", err)
	}
	if err := versioning.RestoreSkillDeps(tx, m.schema, s.ID, rawDeps); err != nil {
		return nil, fmt.Errorf("failed to write the tool dependencies back: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}

	warnings := make([]string, 0, len(missing)+1)
	for _, p := range missing {
		warnings = append(warnings, "missing file in the snapshot: "+p)
	}
	if visibilityReset {
		warnings = append(warnings, "this version's visibility is \"allow-list\", but the current allow-list is empty (bindings do not roll back with versions) - it was set back to \"visible to everyone\" so nobody is left unable to find it")
	}
	return warnings, nil
}

func (m *skillVersionsManager) Delete(ctx context.Context, skillID string, version int) error {
	s, err := m.skill(skillID)
	if err != nil {
		return err
	}
	if err := skillModifiable(s, "delete a version"); err != nil {
		return err
	}

	tx, err := db.DB.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var isCurrent bool
	if err := tx.QueryRow(`SELECT is_current FROM `+m.table()+`
		WHERE skill_id = $1 AND version = $2`, s.ID, version).Scan(&isCurrent); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("v%d does not exist on skill %q: call list_skill_versions for the real numbers", version, s.Name)
		}
		return err
	}
	// The history keeps at least one row whether or not it is released. This check sits outside the is_current branch
	// on purpose: after an unrelease nothing is current, and that is exactly when the last row used to be deleted.
	var total int
	if err := tx.QueryRow(`SELECT count(*) FROM `+m.table()+` WHERE skill_id = $1`, s.ID).Scan(&total); err != nil {
		return err
	}
	if total <= 1 {
		return fmt.Errorf("v%d is the only version of skill %q and cannot be deleted: release a new version first if the history needs cleaning up", version, s.Name)
	}
	if isCurrent {
		return fmt.Errorf("%v: v%d is what production runs on skill %q, so roll back to another version or unrelease first (taking a skill offline must not be a side effect of pruning history)",
			versions.ErrCannotDeleteCurrentVersion, version, s.Name)
	}

	// Directory first, row second: a row without its directory is a version that cannot be rolled back to (the files
	// are what a rollback reads), while a directory left behind by a failed delete is invisible garbage - and it cannot
	// collide with a future release, because numbers are never reused (next = last_version + 1).
	if err := m.st.DeletePrefix(ctx, paths.VersionKey(m.schema, paths.VersionSkills, s.Name, version)); err != nil {
		return fmt.Errorf("failed to delete the version directory: %w", err)
	}
	if _, err := tx.Exec(`DELETE FROM `+m.table()+` WHERE skill_id = $1 AND version = $2`, s.ID, version); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	versions.PruneEmptyEntityDir(ctx, m.st, paths.VersionEntityKey(m.schema, paths.VersionSkills, s.Name))
	return nil
}
