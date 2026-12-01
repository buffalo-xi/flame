package agent

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"flame/nexus/service/agent/tools"
	"flame/nexus/shared/auth"
	"flame/nexus/shared/db"
	"flame/nexus/shared/models"
	"flame/nexus/shared/paths"
	agents "flame/nexus/shared/repository/agents"
	"flame/nexus/shared/storage"
	"flame/nexus/shared/versioning"
	"flame/nexus/shared/versions"
	"flame/tools/xsql"
)

// agentVersionsManager implements tools.AgentVersionsManager: it wraps the agent repository's version methods (the same
// snapshot transaction the console handlers use) and turns their sentinels into sentences the model can act on.
//
// The schema / user / storage are frozen here and cannot be passed in from the tool layer - the same convention as
// flowsManager / agentManager, so "which tenant may be written" never depends on what the model passed.
type agentVersionsManager struct {
	schema string
	userID string
	st     storage.Storage
	repo   agents.Repository
}

// NewAgentVersionsManager creates tools.AgentVersionsManager (tenant schema, current user and storage fixed).
func NewAgentVersionsManager(schema, userID string, st storage.Storage) tools.AgentVersionsManager {
	return &agentVersionsManager{
		schema: schema,
		userID: userID,
		st:     st,
		repo:   agents.NewRepository(),
	}
}

func (m *agentVersionsManager) table() string { return m.schema + ".agent_versions" }

func (m *agentVersionsManager) auth() *auth.AuthInfo {
	// Carry userID: the repository writes created_by from it (an empty string becomes NULL)
	return &auth.AuthInfo{Schema: m.schema, ID: m.userID}
}

// agent loads the row a write needs (release snapshots its metadata; messages carry its name).
func (m *agentVersionsManager) agent(agentID string) (*models.Agent, error) {
	inst, err := m.repo.GetAgent(m.auth(), agentID)
	if err != nil {
		return nil, err
	}
	if inst == nil {
		return nil, errors.New("agent no longer exists")
	}
	return inst, nil
}

func (m *agentVersionsManager) List(ctx context.Context, agentID string) ([]tools.AgentVersionInfo, int, bool, error) {
	list, err := m.repo.ListAgentVersions(m.auth(), agentID)
	if err != nil {
		return nil, 0, false, err
	}
	out := make([]tools.AgentVersionInfo, 0, len(list))
	current := 0
	for i := range list {
		out = append(out, agentVersionInfo(&list[i]))
		if list[i].IsCurrent {
			current = list[i].Version
		}
	}
	// Best effort: "unchanged" is useful, but a failed state read must not hide the history.
	draftChanged := false
	if inst, gerr := m.repo.GetAgent(m.auth(), agentID); gerr == nil && inst != nil {
		_, draftChanged = versioning.AgentVersionState(ctx, m.st, m.schema, inst.ID, inst.Name)
	}
	return out, current, draftChanged, nil
}

// ReadVersion answers read_agent_version: the frozen metadata, the file manifest and one body from the version directory.
//
// It is the counterpart of Apply, not a variant of it: apply writes the definition back into the draft (and deliberately
// keeps private skills newer than the release), while a reader that only wants to know what production runs must not pay
// that price. file is a manifest path; empty reads AGENT.md.
func (m *agentVersionsManager) ReadVersion(ctx context.Context, agentID string, version int, file string) (*tools.AgentVersionDefinition, error) {
	inst, err := m.agent(agentID)
	if err != nil {
		return nil, err
	}
	var (
		def       tools.AgentVersionDefinition
		createdAt xsql.Time
		rawFiles  []byte
		rawSkills []byte
	)
	err = db.DB.QueryRow(`SELECT v.version, v.is_current, COALESCE(v.note,''), COALESCE(u.name,''), v.created_at,
			v.name, COALESCE(v.description,''), COALESCE(v.tools_unrestricted,false), COALESCE(v.skill_discovery,false),
			COALESCE(v.default_language,''), v.files, COALESCE(v.skills,'[]'::jsonb)
		FROM `+m.table()+` v
		LEFT JOIN `+m.schema+`.users u ON u.id = v.created_by
		WHERE v.agent_id = $1 AND v.version = $2`, agentID, version).
		Scan(&def.Version, &def.Current, &def.Note, &def.CreatedByName, &createdAt,
			&def.Name, &def.Description, &def.ToolsUnrestricted, &def.SkillDiscovery,
			&def.DefaultLanguage, &rawFiles, &rawSkills)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, m.versionError(agents.ErrVersionNotFound, inst.Name, version)
	}
	if err != nil {
		return nil, err
	}
	if !createdAt.IsZero() {
		def.CreatedAt = time.Time(createdAt).Format(time.RFC3339)
	}
	files, err := versions.Decode(rawFiles)
	if err != nil {
		return nil, err
	}
	def.Files = versionFiles(files)
	if err := privateSkillSnapshot(rawSkills, &def); err != nil {
		return nil, fmt.Errorf("failed to read the private skill snapshot of v%d: %w", version, err)
	}

	rel := file
	if rel == "" {
		rel = paths.AgentEntryFile
	}
	dir := paths.VersionKey(m.schema, paths.VersionAgents, inst.Name, version)
	content, truncated, err := versionFileContent(ctx, m.st, dir, files, rel)
	if err != nil {
		return nil, err
	}
	def.File, def.Content, def.Truncated = rel, content, truncated
	return &def, nil
}

// privateSkillSnapshot projects the `skills` jsonb for the tool result. The metadata is part of the definition - applying
// this version writes it back onto the skill rows - so a read that skipped it would describe a version that never existed.
func privateSkillSnapshot(raw []byte, def *tools.AgentVersionDefinition) error {
	if len(raw) == 0 {
		return nil
	}
	var snaps []versioning.SkillMeta
	if err := json.Unmarshal(raw, &snaps); err != nil {
		return err
	}
	for _, s := range snaps {
		skill := tools.AgentVersionSkill{
			Name:            s.Name,
			Description:     s.Description,
			Metadata:        s.Metadata,
			UserInvocable:   s.UserInvocable,
			CommandDispatch: s.CommandDispatch,
			CommandTool:     s.CommandTool,
			Restricted:      s.Restricted,
		}
		for _, d := range s.ToolDeps {
			skill.ToolDeps = append(skill.ToolDeps, tools.VersionToolDep{Type: d.Type, Ref: d.Ref})
		}
		def.PrivateSkills = append(def.PrivateSkills, skill)
	}
	return nil
}

func (m *agentVersionsManager) Release(ctx context.Context, agentID, note string) (*tools.AgentVersionInfo, int, error) {
	note, err := versions.NormalizeNote(note)
	if err != nil {
		return nil, 0, err
	}
	inst, err := m.agent(agentID)
	if err != nil {
		return nil, 0, err
	}
	// Best effort: the previous pointer only enriches the answer, never blocks the release.
	previous := 0
	if list, lerr := m.repo.ListAgentVersions(m.auth(), agentID); lerr == nil {
		for _, v := range list {
			if v.IsCurrent {
				previous = v.Version
			}
		}
	}
	v, err := m.repo.ReleaseAgentVersion(ctx, m.st, m.auth(), inst, note)
	if err != nil {
		return nil, 0, m.versionError(err, inst.Name, 0)
	}
	info := agentVersionInfo(v)
	return &info, previous, nil
}

func (m *agentVersionsManager) Rollback(ctx context.Context, agentID string, version int) (*tools.AgentVersionInfo, error) {
	inst, err := m.agent(agentID)
	if err != nil {
		return nil, err
	}
	if err := m.repo.RollbackAgentVersion(m.auth(), agentID, version); err != nil {
		return nil, m.versionError(err, inst.Name, version)
	}
	return &tools.AgentVersionInfo{Version: version, Current: true}, nil
}

func (m *agentVersionsManager) Unrelease(_ context.Context, agentID string) (int, error) {
	inst, err := m.agent(agentID)
	if err != nil {
		return 0, err
	}
	version, err := m.repo.UnreleaseAgentVersion(m.auth(), agentID)
	if err != nil {
		return 0, m.versionError(err, inst.Name, 0)
	}
	return version, nil
}

func (m *agentVersionsManager) Apply(ctx context.Context, agentID string, version int) ([]string, error) {
	inst, err := m.agent(agentID)
	if err != nil {
		return nil, err
	}
	warnings, err := m.repo.ApplyAgentVersion(ctx, m.st, m.auth(), inst, version)
	if err != nil {
		return nil, m.versionError(err, inst.Name, version)
	}
	return warnings, nil
}

func (m *agentVersionsManager) Delete(ctx context.Context, agentID string, version int) error {
	inst, err := m.agent(agentID)
	if err != nil {
		return err
	}
	if err := m.repo.DeleteAgentVersion(ctx, m.st, m.auth(), inst, version); err != nil {
		return m.versionError(err, inst.Name, version)
	}
	return nil
}

// versionError rewrites a repository sentinel into what the model should do next.
func (m *agentVersionsManager) versionError(err error, agentName string, version int) error {
	var last *agents.ErrLastVersion
	switch {
	case errors.Is(err, agents.ErrAgentNotFound):
		return fmt.Errorf("agent %q no longer exists", agentName)
	case errors.Is(err, agents.ErrAgentDeprecated):
		return fmt.Errorf("agent %q is deprecated: switch it back to Active before changing versions", agentName)
	case errors.Is(err, agents.ErrVersionNotFound):
		return fmt.Errorf("v%d does not exist on agent %q: call list_agent_versions for the real numbers", version, agentName)
	case errors.As(err, &last):
		return last
	case errors.Is(err, versions.ErrCannotDeleteCurrentVersion):
		return fmt.Errorf("v%d is the version production runs, so it cannot be deleted: roll back to another version or unrelease first (taking an agent offline must not be a side effect of pruning history)", version)
	case errors.Is(err, versions.ErrNoReleasedVersion):
		return fmt.Errorf("nothing is released for agent %q, so there is nothing to unrelease", agentName)
	default:
		return err
	}
}

// agentVersionInfo projects a version row for a tool result: no file bodies, no creator uuid.
func agentVersionInfo(v *agents.AgentVersion) tools.AgentVersionInfo {
	out := tools.AgentVersionInfo{
		Version:       v.Version,
		Current:       v.IsCurrent,
		Note:          v.Note,
		CreatedByName: v.CreatedByName,
		FilesCount:    v.FilesCount,
		TotalBytes:    v.TotalBytes,
		PrivateSkills: v.PrivateSkills,
	}
	if !v.CreatedAt.IsZero() {
		out.CreatedAt = v.CreatedAt.Format(time.RFC3339)
	}
	return out
}
