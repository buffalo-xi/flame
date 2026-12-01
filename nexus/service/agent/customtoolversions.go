package agent

// Custom tool versions for the built-in tools: list / release / rollback / unrelease / apply / delete.
//
// The transaction is the same one the console handlers use (admin/customtools/versions.go); it lives here rather than in a
// repository because the tools need model-facing sentences ("what should I do next") instead of HTTP error codes.
//
// Two things are specific to this domain (see the file header of admin/customtools/versions.go):
//   - "the directory is the entity, TOOL.json is the definition": a release must leave a valid TOOL.json in the snapshot, so the
//     merged view is written into the version directory and the manifest digest is refreshed;
//   - `configs` are runtime values, not definition: a version stores '{}' and applying one never restores somebody else's values.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"time"

	"flame/nexus/service/agent/tools"
	"flame/nexus/shared/assetpack"
	"flame/nexus/shared/config"
	"flame/nexus/shared/customtoolstore"
	"flame/nexus/shared/db"
	"flame/nexus/shared/models"
	"flame/nexus/shared/paths"
	"flame/nexus/shared/storage"
	"flame/nexus/shared/toolfile"
	"flame/nexus/shared/versioning"
	"flame/nexus/shared/versions"
	"flame/tools/xsql"
)

// customToolVersionsManager implements tools.CustomToolVersionsManager. The schema / user / storage are frozen here and cannot
// be passed in from the tool layer - the same convention as agentVersionsManager.
type customToolVersionsManager struct {
	schema string
	userID string
	store  *customtoolstore.Store // merged view (directory + row), the same source the console handlers use
	st     storage.Storage
}

// NewCustomToolVersionsManager creates tools.CustomToolVersionsManager (tenant schema, current user and storage fixed).
func NewCustomToolVersionsManager(schema, userID string) tools.CustomToolVersionsManager {
	return &customToolVersionsManager{
		schema: schema,
		userID: userID,
		store:  customtoolstore.New(config.Cfg.Storage.RootDir, schema),
		// Always the local filesystem: the scripts are the sandbox mount source, so the tool pipeline already needs host paths
		// (see admin/customtools/toolVerStore).
		st: storage.NewFilesystemStorage(config.Cfg.Storage.RootDir),
	}
}

func (m *customToolVersionsManager) table() string { return m.schema + ".tool_versions" }

// tool loads the entity and refuses a missing / unusable one with a sentence the caller can act on.
func (m *customToolVersionsManager) tool(name string) (*models.CustomTool, error) {
	t, err := m.store.Get(m.schema, name)
	if errors.Is(err, sql.ErrNoRows) || t == nil {
		return nil, fmt.Errorf("custom tool %q does not exist: confirm the name with list_custom_tools", name)
	}
	if err != nil {
		return nil, err
	}
	return t, nil
}

// modifiable reports the locked / deprecated state in one sentence, with the way out.
func toolModifiable(t *models.CustomTool, action string) error {
	if t.Status == models.StatusNormal {
		return nil
	}
	return fmt.Errorf("custom tool %q is locked or deprecated: switch it back to normal on the console before you %s", t.Name, action)
}

func (m *customToolVersionsManager) List(ctx context.Context, name string) ([]tools.CustomToolVersionInfo, int, bool, error) {
	// Existence is judged by the policy row: a mistakenly deleted draft directory must not 404 the history
	// (the versions live in tool_versions).
	var toolID string
	if err := db.DB.QueryRow(`SELECT id FROM `+m.schema+`.custom_tools WHERE name = $1`, name).Scan(&toolID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, 0, false, fmt.Errorf("custom tool %q does not exist: confirm the name with list_custom_tools", name)
		}
		return nil, 0, false, fmt.Errorf("failed to read the custom tool: %w", err)
	}

	rows, err := versioning.ListVersionRows(m.schema, m.table(), "tool_id", toolID)
	if err != nil {
		return nil, 0, false, err
	}
	out := make([]tools.CustomToolVersionInfo, 0, len(rows))
	current := 0
	for _, row := range rows {
		info := tools.CustomToolVersionInfo{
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
	if _, changed := versioning.ToolVersionState(ctx, m.st, m.schema, name); changed {
		draftChanged = true
	}
	return out, current, draftChanged, nil
}

// ReadVersion answers read_custom_tool_version: the frozen contract, the manifest and one body from the version directory.
//
// It reads TOOL.json by default, not the script entry: this domain's definition is the contract file ("the directory is the
// entity, TOOL.json is the definition"), so the script itself is one `file` argument away. `configs` never appear - a
// version stores '{}' by design and the runtime values are the current ones (see the file header).
func (m *customToolVersionsManager) ReadVersion(ctx context.Context, name string, version int, file string) (*tools.CustomToolVersionDefinition, error) {
	t, err := m.tool(name)
	if err != nil {
		return nil, err
	}
	if t.ID == "" {
		// "The directory is the entity" allows a tool on disk with no row: it cannot have a version (the version row has a
		// foreign key on tool_id), so the sentence points at the release that would create one.
		return nil, fmt.Errorf("custom tool %q has no released version: release_custom_tool_version creates v1", name)
	}
	var (
		def                                       tools.CustomToolVersionDefinition
		createdAt                                 xsql.Time
		rawParams, rawOutput, rawFields, rawFiles []byte
	)
	err = db.DB.QueryRow(`SELECT v.version, v.is_current, COALESCE(v.note,''), COALESCE(u.name,''), v.created_at,
			v.name, COALESCE(v.display_name,''), COALESCE(v.description,''), COALESCE(v.parameters,'{}'::jsonb),
			v.output, COALESCE(v.lang,'python'), COALESCE(v.entry,'main.py'), COALESCE(v.timeout_ms,60000),
			COALESCE(v.max_output_bytes,65536), COALESCE(v.egress,false), COALESCE(v.config_fields,'[]'::jsonb), v.files
		FROM `+m.table()+` v
		LEFT JOIN `+m.schema+`.users u ON u.id = v.created_by
		WHERE v.tool_id = $1 AND v.version = $2`, t.ID, version).
		Scan(&def.Version, &def.Current, &def.Note, &def.CreatedByName, &createdAt,
			&def.Name, &def.DisplayName, &def.Description, &rawParams, &rawOutput,
			&def.Lang, &def.Entry, &def.TimeoutMS, &def.MaxOutputBytes, &def.Egress, &rawFields, &rawFiles)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("v%d does not exist on custom tool %q: call list_custom_tool_versions for the real numbers", version, name)
	}
	if err != nil {
		return nil, err
	}
	if !createdAt.IsZero() {
		def.CreatedAt = time.Time(createdAt).Format(time.RFC3339)
	}
	if len(rawParams) > 0 {
		def.Parameters = json.RawMessage(rawParams)
	}
	if len(rawOutput) > 0 {
		def.Output = json.RawMessage(rawOutput)
	}
	if len(rawFields) > 0 {
		def.ConfigFields = json.RawMessage(rawFields)
	}
	files, err := versions.Decode(rawFiles)
	if err != nil {
		return nil, err
	}
	def.Files = versionFiles(files)

	rel := file
	if rel == "" {
		rel = models.ToolFileName
	}
	dir := paths.VersionKey(m.schema, paths.VersionTools, name, version)
	content, truncated, err := versionFileContent(ctx, m.st, dir, files, rel)
	if err != nil {
		return nil, err
	}
	def.File, def.Content, def.Truncated = rel, content, truncated
	return &def, nil
}

func (m *customToolVersionsManager) Release(ctx context.Context, name, note string) (*tools.CustomToolVersionInfo, int, error) {
	note, err := versions.NormalizeNote(note)
	if err != nil {
		return nil, 0, err
	}
	t, err := m.tool(name)
	if err != nil {
		return nil, 0, err
	}
	if err := toolModifiable(t, "release a version"); err != nil {
		return nil, 0, err
	}
	// "The directory is the entity" allows a tool on disk with no table row. The version row has a foreign key on tool_id, so the
	// policy row is created first (a missing row means normal status with no config, see customtoolstore).
	if t.ID == "" {
		if err := m.store.Upsert(t); err != nil {
			return nil, 0, fmt.Errorf("failed to register the tool: %w", err)
		}
	}
	if t.ID == "" {
		return nil, 0, errors.New("the tool is not registered yet (no id), so a version cannot be released")
	}

	// Best effort: the previous pointer only enriches the answer, never blocks the release.
	previous := 0
	if err := db.DB.QueryRow(`SELECT version FROM `+m.table()+` WHERE tool_id = $1 AND is_current`, t.ID).
		Scan(&previous); err != nil && !errors.Is(err, sql.ErrNoRows) {
		previous = 0
	}

	draftKey, err := paths.EntityDraftKey(m.schema, paths.VersionTools, name)
	if err != nil {
		return nil, 0, err
	}

	tx, err := db.DB.Begin()
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = tx.Rollback() }()

	// Lock the entity row: concurrent releases queue up for their number here and never compute the same n and collide on
	// the primary key, a status change in the middle of a release is blocked too, and last_version is read under the
	// same lock.
	var status, lastVersion int
	if err := tx.QueryRow(`SELECT status, last_version FROM `+m.schema+`.custom_tools WHERE id = $1 FOR UPDATE`, t.ID).
		Scan(&status, &lastVersion); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, 0, fmt.Errorf("custom tool %q does not exist: confirm the name with list_custom_tools", name)
		}
		return nil, 0, err
	}
	if status != models.StatusNormal {
		return nil, 0, fmt.Errorf("custom tool %q is locked or deprecated: switch it back to normal on the console before you release a version", name)
	}

	// last_version, not MAX(version): a pruned row must not hand its number to different content later.
	next := lastVersion + 1
	if _, err := tx.Exec(`UPDATE `+m.schema+`.custom_tools SET last_version = $2 WHERE id = $1`, t.ID, next); err != nil {
		return nil, 0, err
	}
	dstKey := paths.VersionKey(m.schema, paths.VersionTools, name, next)
	if err := versions.EnsureAbsent(ctx, m.st, dstKey); err != nil {
		return nil, 0, err
	}

	files, err := versions.Snapshot(ctx, m.st, draftKey, dstKey, t.Entry, nil)
	if err != nil {
		_ = m.st.DeletePrefix(ctx, dstKey)
		return nil, 0, fmt.Errorf("failed to freeze the version: %w", err)
	}
	// The snapshot must carry a valid TOOL.json: write the merged view and refresh the manifest digest.
	norm := models.ToolFileOf(t)
	data, merr := models.MarshalToolFile(norm)
	if merr != nil {
		_ = m.st.DeletePrefix(ctx, dstKey)
		return nil, 0, fmt.Errorf("failed to build the contract file: %w", merr)
	}
	hostDst := filepath.Join(config.Cfg.Storage.RootDir, filepath.FromSlash(dstKey))
	if werr := toolfile.WriteAt(hostDst, norm); werr != nil {
		_ = m.st.DeletePrefix(ctx, dstKey)
		return nil, 0, fmt.Errorf("failed to write the version contract file: %w", werr)
	}
	files = versions.PutEntry(files, models.ToolFileName, data)

	rawFiles, err := versions.Encode(files)
	if err != nil {
		_ = m.st.DeletePrefix(ctx, dstKey)
		return nil, 0, err
	}

	if _, err := tx.Exec(`UPDATE `+m.table()+` SET is_current = false WHERE tool_id = $1 AND is_current`, t.ID); err != nil {
		_ = m.st.DeletePrefix(ctx, dstKey)
		return nil, 0, err
	}

	var createdAt xsql.Time
	err = tx.QueryRow(`INSERT INTO `+m.table()+`
		(tool_id, version, name, display_name, description, parameters, output, lang, entry,
		 timeout_ms, max_output_bytes, egress, config_fields, configs, files,
		 is_current, note, created_by)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,'{}'::jsonb,$14,true,$15,$16)
		RETURNING created_at`,
		t.ID, next, name, t.DisplayName, t.Description, t.Parameters, t.Output, t.Lang, t.Entry,
		t.TimeoutMS, t.MaxOutputBytes, t.Egress, t.ConfigFields, rawFiles, note, m.userID).
		Scan(&createdAt)
	if err != nil {
		_ = m.st.DeletePrefix(ctx, dstKey)
		return nil, 0, err
	}
	if err := tx.Commit(); err != nil {
		_ = m.st.DeletePrefix(ctx, dstKey)
		return nil, 0, err
	}

	count, total := versions.Summary(files)
	info := &tools.CustomToolVersionInfo{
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
func (m *customToolVersionsManager) userName() string {
	if m.userID == "" {
		return ""
	}
	var name string
	if err := db.DB.QueryRow(`SELECT COALESCE(name,'') FROM `+m.schema+`.users WHERE id = $1`, m.userID).Scan(&name); err != nil {
		return ""
	}
	return name
}

func (m *customToolVersionsManager) Rollback(_ context.Context, name string, version int) (*tools.CustomToolVersionInfo, error) {
	t, err := m.tool(name)
	if err != nil {
		return nil, err
	}
	if err := toolModifiable(t, "switch versions"); err != nil {
		return nil, err
	}

	tx, err := db.DB.Begin()
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	var one int
	if err := tx.QueryRow(`SELECT 1 FROM `+m.table()+`
		WHERE tool_id = $1 AND version = $2 FOR UPDATE`, t.ID, version).Scan(&one); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("v%d does not exist on custom tool %q: call list_custom_tool_versions for the real numbers", version, name)
		}
		return nil, err
	}
	if _, err := tx.Exec(`UPDATE `+m.table()+` SET is_current = false WHERE tool_id = $1 AND is_current`, t.ID); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`UPDATE `+m.table()+` SET is_current = true WHERE tool_id = $1 AND version = $2`, t.ID, version); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &tools.CustomToolVersionInfo{Version: version, Current: true}, nil
}

func (m *customToolVersionsManager) Unrelease(_ context.Context, name string) (int, error) {
	t, err := m.tool(name)
	if err != nil {
		return 0, err
	}
	tx, err := db.DB.Begin()
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()

	version, err := versions.Unrelease(tx, m.table(), "tool_id", t.ID)
	if err != nil {
		if errors.Is(err, versions.ErrNoReleasedVersion) {
			return 0, fmt.Errorf("nothing is released for custom tool %q, so there is nothing to unrelease", name)
		}
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return version, nil
}

func (m *customToolVersionsManager) Apply(ctx context.Context, name string, version int) ([]string, error) {
	draftKey, err := paths.EntityDraftKey(m.schema, paths.VersionTools, name)
	if err != nil {
		return nil, err
	}
	srcKey := paths.VersionKey(m.schema, paths.VersionTools, name, version)

	tx, err := db.DB.Begin()
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	// Lock the entity row: serialise with release so the draft cannot be rewritten halfway through the copy.
	var status int
	if err := tx.QueryRow(`SELECT status FROM `+m.schema+`.custom_tools WHERE name = $1 FOR UPDATE`, name).
		Scan(&status); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("custom tool %q does not exist: confirm the name with list_custom_tools", name)
		}
		return nil, err
	}
	if status != models.StatusNormal {
		return nil, fmt.Errorf("custom tool %q is locked or deprecated: switch it back to normal on the console before you apply a version", name)
	}

	// Apply = the whole definition back to the draft: besides the script directory, the contract metadata (parameter schema /
	// entry / timeout ...) lives in the version too.
	var (
		rawFiles, rawParams, rawOutput, rawFields []byte
		displayName, desc, lang, entry            string
		timeoutMS, maxOutput                      int
		egress                                    bool
	)
	err = tx.QueryRow(`SELECT v.files, COALESCE(v.display_name,''), COALESCE(v.description,''),
			COALESCE(v.parameters,'{}'::jsonb), v.output, COALESCE(v.lang,'python'),
			COALESCE(v.entry,'main.py'), COALESCE(v.timeout_ms,60000),
			COALESCE(v.max_output_bytes,65536), COALESCE(v.egress,false),
			COALESCE(v.config_fields,'[]'::jsonb)
		FROM `+m.table()+` v
		JOIN `+m.schema+`.custom_tools t ON t.id = v.tool_id
		WHERE t.name = $1 AND v.version = $2`, name, version).
		Scan(&rawFiles, &displayName, &desc, &rawParams, &rawOutput, &lang, &entry,
			&timeoutMS, &maxOutput, &egress, &rawFields)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("v%d does not exist on custom tool %q: call list_custom_tool_versions for the real numbers", version, name)
	}
	if err != nil {
		return nil, err
	}
	files, err := versions.Decode(rawFiles)
	if err != nil {
		return nil, err
	}

	if err := m.st.DeletePrefix(ctx, draftKey); err != nil {
		return nil, fmt.Errorf("failed to clear the draft directory: %w", err)
	}
	missing, err := assetpack.RestoreFiles(ctx, m.st, srcKey, draftKey, files)
	if err != nil {
		return nil, fmt.Errorf("failed to apply the version: %w", err)
	}
	// Write the contract metadata back: copying only the scripts would still show "modified" after an apply (the parameter
	// schema / description would differ). configs stay untouched - they are runtime values, not definition.
	var output any
	if len(rawOutput) > 0 {
		output = string(rawOutput)
	}
	if _, err := tx.Exec(`UPDATE `+m.schema+`.custom_tools
		SET display_name = $2, description = $3, parameters = $4, output = $5,
		    lang = $6, entry = $7, timeout_ms = $8, max_output_bytes = $9,
		    egress = $10, config_fields = $11, updated_at = now()
		    WHERE name = $1`,
		name, displayName, desc, string(rawParams), output, lang, entry,
		timeoutMS, maxOutput, egress, string(rawFields)); err != nil {
		return nil, fmt.Errorf("failed to write the tool contract back: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}

	warnings := make([]string, 0, len(missing))
	for _, p := range missing {
		warnings = append(warnings, "missing file in the snapshot: "+p)
	}
	return warnings, nil
}

func (m *customToolVersionsManager) Delete(ctx context.Context, name string, version int) error {
	t, err := m.tool(name)
	if err != nil {
		return err
	}
	if err := toolModifiable(t, "delete a version"); err != nil {
		return err
	}

	tx, err := db.DB.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var isCurrent bool
	if err := tx.QueryRow(`SELECT is_current FROM `+m.table()+`
		WHERE tool_id = $1 AND version = $2`, t.ID, version).Scan(&isCurrent); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("v%d does not exist on custom tool %q: call list_custom_tool_versions for the real numbers", version, name)
		}
		return err
	}
	// The history keeps at least one row whether or not it is released. This check sits outside the is_current branch
	// on purpose: after an unrelease nothing is current, and that is exactly when the last row used to be deleted.
	var total int
	if err := tx.QueryRow(`SELECT count(*) FROM `+m.table()+` WHERE tool_id = $1`, t.ID).Scan(&total); err != nil {
		return err
	}
	if total <= 1 {
		return fmt.Errorf("v%d is the only version of custom tool %q and cannot be deleted: release a new version first if the history needs cleaning up", version, name)
	}
	if isCurrent {
		return fmt.Errorf("%v: v%d is what production runs on custom tool %q, so roll back to another version or unrelease first (taking a tool offline must not be a side effect of pruning history)",
			versions.ErrCannotDeleteCurrentVersion, version, name)
	}

	// Directory first, row second: a row without its directory is a version that cannot be rolled back to (the files
	// are what a rollback reads), while a directory left behind by a failed delete is invisible garbage - and it cannot
	// collide with a future release, because numbers are never reused (next = last_version + 1).
	if err := m.st.DeletePrefix(ctx, paths.VersionKey(m.schema, paths.VersionTools, name, version)); err != nil {
		return fmt.Errorf("failed to delete the version directory: %w", err)
	}
	if _, err := tx.Exec(`DELETE FROM `+m.table()+` WHERE tool_id = $1 AND version = $2`, t.ID, version); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	versions.PruneEmptyEntityDir(ctx, m.st, paths.VersionEntityKey(m.schema, paths.VersionTools, name))
	return nil
}
