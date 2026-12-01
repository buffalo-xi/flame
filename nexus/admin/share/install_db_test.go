package share

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"flame/nexus/shared/assetpack"
	"flame/nexus/shared/auth"
	"flame/nexus/shared/config"
	"flame/nexus/shared/db"
	"flame/nexus/shared/storage"
)

// The install half of the market: an asset bundle arriving in a tenant and becoming an ordinary entity.
//
// Why it exists: nothing tested it. The rules that live here are the ones users complain about - a same-named entity must
// not be replaced silently, an overwrite must replace the content and keep the identity, and a failed write must not leave
// a half-installed directory behind. All of that is "files on disk plus rows in one tenant schema", which is exactly what a
// test can only see with a database.
//
// Skipped unless FLAME_TEST_DSN is set, e.g.
//
//	FLAME_TEST_DSN='postgres://postgres:pg@localhost:5432/postgres?sslmode=disable' go test ./admin/share
//
// It creates its own tenant schema from platform/provision/template/schema.sql inside a throwaway schema and drops it again;
// no existing tenant is touched.
func TestInstallSkillThroughTheDatabase(t *testing.T) {
	info, st, snap := setupInstallDrill(t)

	// First install: the bundle body lands in the tenant's skill directory and the row is ordinary and enabled.
	body := "---\nname: demo\n---\nfirst body\n"
	files := writeBundle(t, st, snap, map[string]string{
		"SKILL.md":            body,
		"references/notes.md": "notes\n",
	})
	code, payload := installSkillRequest(t, info, snap, files, map[string]any{
		"name":        "demo",
		"description": "from the bundle",
		"metadata":    map[string]any{"owner": "peer"},
	}, "demo", false)
	if code != http.StatusOK {
		t.Fatalf("first install failed: %d %v", code, payload)
	}

	stored, err := st.ReadFile(context.Background(), "tenants/"+info.Schema+"/skills/demo/SKILL.md")
	if err != nil {
		t.Fatalf("the skill body was not written: %v", err)
	}
	if string(stored) != body {
		t.Fatalf("the skill body differs from the bundle: %q", string(stored))
	}
	if n := countRows(t, `SELECT count(*) FROM `+quote(info.Schema)+`.skills WHERE name = 'demo'`); n != 1 {
		t.Fatalf("expected one skill row, got %d", n)
	}
	if desc := scalar(t, `SELECT description FROM `+quote(info.Schema)+`.skills WHERE name = 'demo'`); desc != "from the bundle" {
		t.Fatalf("description did not come from the bundle: %q", desc)
	}

	// Second install of the same name without overwrite: the user is asked, nothing is replaced.
	code, payload = installSkillRequest(t, info, snap, files, map[string]any{
		"name":        "demo",
		"description": "second attempt",
	}, "demo", false)
	if code != http.StatusBadRequest {
		t.Fatalf("a same-named install was not refused: %d %v", code, payload)
	}
	if got := fmt.Sprint(payload["error"]); got != "asset.name_conflict" {
		t.Fatalf("refusal carried the wrong code: %q (%v)", got, payload)
	}
	data, _ := payload["data"].(map[string]any)
	if data["can_overwrite"] != true || fmt.Sprint(data["suggested_name"]) == "" {
		t.Fatalf("refusal did not offer overwrite plus a free name: %v", data)
	}
	if desc := scalar(t, `SELECT description FROM `+quote(info.Schema)+`.skills WHERE name = 'demo'`); desc != "from the bundle" {
		t.Fatalf("a refused install still changed the row: %q", desc)
	}

	// Overwrite: content is replaced wholesale, identity (row count, name) is kept.
	replaced := "---\nname: demo\n---\nsecond body\n"
	newFiles := writeBundle(t, st, snap+"2", map[string]string{"SKILL.md": replaced})
	code, payload = installSkillRequest(t, info, snap+"2", newFiles, map[string]any{
		"name":        "demo",
		"description": "replaced",
	}, "demo", true)
	if code != http.StatusOK {
		t.Fatalf("overwrite failed: %d %v", code, payload)
	}
	if n := countRows(t, `SELECT count(*) FROM `+quote(info.Schema)+`.skills WHERE name = 'demo'`); n != 1 {
		t.Fatalf("overwrite duplicated the row: %d", n)
	}
	stored, _ = st.ReadFile(context.Background(), "tenants/"+info.Schema+"/skills/demo/SKILL.md")
	if string(stored) != replaced {
		t.Fatalf("overwrite did not replace the body: %q", string(stored))
	}
	// A file only the first bundle carried must be gone: stacking would resurrect it in the next export.
	if _, err := st.ReadFile(context.Background(), "tenants/"+info.Schema+"/skills/demo/references/notes.md"); err == nil {
		t.Fatalf("overwrite kept a file the new bundle does not carry")
	}
	if desc := scalar(t, `SELECT description FROM `+quote(info.Schema)+`.skills WHERE name = 'demo'`); desc != "replaced" {
		t.Fatalf("overwrite did not take the new description: %q", desc)
	}
}

// TestInstallAgentThroughTheDatabase is the agent half: the bundle's private skills become rows of their own, owned by the
// new agent, and an overwrite must not leave a second copy of either the agent or its private skill behind.
func TestInstallAgentThroughTheDatabase(t *testing.T) {
	info, st, snap := setupInstallDrill(t)
	ctx := context.Background()

	agentBody := "# demo agent\n"
	files := writeBundle(t, st, snap, map[string]string{
		"AGENT.md":            agentBody,
		"skills/faq/SKILL.md": "# faq\n",
	})
	payload := func(description string) map[string]any {
		return map[string]any{
			"name":        "demo-agent",
			"description": description,
			"config":      map[string]any{"model": "deepseek"},
			"private_skills": []any{
				map[string]any{"name": "faq", "description": "FAQ skill"},
			},
		}
	}

	code, body := installAgentRequest(t, info, snap, files, payload("from the bundle"), "demo-agent", false)
	if code != http.StatusOK {
		t.Fatalf("first agent install failed: %d %v", code, body)
	}
	agentDir := "tenants/" + info.Schema + "/agents/demo-agent"
	if stored, err := st.ReadFile(ctx, agentDir+"/AGENT.md"); err != nil || string(stored) != agentBody {
		t.Fatalf("the agent body was not written: %q %v", string(stored), err)
	}
	if _, err := st.ReadFile(ctx, agentDir+"/skills/faq/SKILL.md"); err != nil {
		t.Fatalf("the private skill directory was not written: %v", err)
	}
	if n := countRows(t, `SELECT count(*) FROM `+quote(info.Schema)+`.agents WHERE name = 'demo-agent'`); n != 1 {
		t.Fatalf("expected one agent row, got %d", n)
	}
	if model := scalar(t, `SELECT config->>'model' FROM `+quote(info.Schema)+`.agents WHERE name = 'demo-agent'`); model != "deepseek" {
		t.Fatalf("the agent config did not come from the bundle: %q", model)
	}
	// A private skill is an ordinary skills row with agent_id set - that is what makes it invisible as a tenant skill.
	privateSQL := `SELECT count(*) FROM ` + quote(info.Schema) + `.skills WHERE name = 'faq' AND agent_id IS NOT NULL`
	if n := countRows(t, privateSQL); n != 1 {
		t.Fatalf("the private skill was not rebuilt as an owned row: %d", n)
	}

	// Same name without overwrite: refused, and nothing about the existing agent changes.
	code, body = installAgentRequest(t, info, snap, files, payload("second attempt"), "demo-agent", false)
	if code != http.StatusBadRequest || fmt.Sprint(body["error"]) != "asset.name_conflict" {
		t.Fatalf("a same-named agent install was not refused: %d %v", code, body)
	}
	if desc := scalar(t, `SELECT description FROM `+quote(info.Schema)+`.agents WHERE name = 'demo-agent'`); desc != "from the bundle" {
		t.Fatalf("a refused install still changed the row: %q", desc)
	}

	// Overwrite: one agent, one private skill, new content.
	code, body = installAgentRequest(t, info, snap, files, payload("replaced"), "demo-agent", true)
	if code != http.StatusOK {
		t.Fatalf("agent overwrite failed: %d %v", code, body)
	}
	if n := countRows(t, `SELECT count(*) FROM `+quote(info.Schema)+`.agents WHERE name = 'demo-agent'`); n != 1 {
		t.Fatalf("overwrite duplicated the agent: %d", n)
	}
	if n := countRows(t, privateSQL); n != 1 {
		t.Fatalf("overwrite left %d copies of the private skill", n)
	}
	if desc := scalar(t, `SELECT description FROM `+quote(info.Schema)+`.agents WHERE name = 'demo-agent'`); desc != "replaced" {
		t.Fatalf("overwrite did not take the new description: %q", desc)
	}
}

// setupInstallDrill builds a throwaway tenant schema (from the provision template) plus a storage root, and returns the
// identity the install handlers expect.
func setupInstallDrill(t *testing.T) (*auth.AuthInfo, storage.Storage, string) {
	t.Helper()
	dsn := os.Getenv("FLAME_TEST_DSN")
	if dsn == "" {
		t.Skip("FLAME_TEST_DSN is not set")
	}
	conn, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatalf("failed to open the database: %v", err)
	}
	if err := conn.Ping(); err != nil {
		conn.Close()
		t.Fatalf("failed to reach the database: %v", err)
	}

	schema := fmt.Sprintf("t_install_%d", time.Now().UnixNano()%1_000_000)
	if _, err := conn.Exec(`CREATE SCHEMA ` + quote(schema)); err != nil {
		conn.Close()
		t.Fatalf("failed to create the drill schema: %v", err)
	}
	t.Cleanup(func() {
		_, _ = conn.Exec(`DROP SCHEMA ` + quote(schema) + ` CASCADE`)
		conn.Close()
	})

	// The template is dump-ordered and expects to run with the target schema first on search_path, the way CreateTenant
	// does it.
	schemaSQL, err := os.ReadFile("../../platform/provision/template/schema.sql")
	if err != nil {
		t.Fatalf("failed to read the tenant template: %v", err)
	}
	if _, err := conn.Exec(`SET search_path TO ` + quote(schema)); err != nil {
		t.Fatalf("failed to set search_path: %v", err)
	}
	if _, err := conn.Exec(string(schemaSQL)); err != nil {
		t.Fatalf("the tenant template did not apply: %v", err)
	}

	root := t.TempDir()
	prevCfg, prevDB := config.Cfg, db.DB
	config.Cfg = &config.Config{
		Storage:  config.StorageConfig{RootDir: root},
		Database: config.DatabaseConfig{PlatformSchema: "platform"},
	}
	db.DB = conn
	t.Cleanup(func() {
		config.Cfg, db.DB = prevCfg, prevDB
	})

	st, err := getStorage()
	if err != nil {
		t.Fatalf("failed to open storage: %v", err)
	}
	return &auth.AuthInfo{ID: uuid.NewString(), Name: "drill-user", Schema: schema}, st, "tenants/import/" + uuid.NewString()
}

// writeBundle lays a skill export snapshot down where RestoreFiles reads from and returns its manifest entries.
func writeBundle(t *testing.T, st storage.Storage, snapDir string, files map[string]string) []assetpack.FileEntry {
	t.Helper()
	ctx := context.Background()
	out := make([]assetpack.FileEntry, 0, len(files))
	for name, body := range files {
		if err := st.WriteFile(ctx, snapDir+"/"+name, []byte(body)); err != nil {
			t.Fatalf("failed to write the bundle file %s: %v", name, err)
		}
		sum := sha256.Sum256([]byte(body))
		out = append(out, assetpack.FileEntry{Path: name, Size: int64(len(body)), SHA256: hex.EncodeToString(sum[:])})
	}
	return out
}

// installSkillRequest drives installSkill the way the handler does, without the HTTP layer in between.
func installSkillRequest(t *testing.T, info *auth.AuthInfo, snapDir string, files []assetpack.FileEntry,
	payload map[string]any, name string, overwrite bool) (int, map[string]any) {
	t.Helper()
	return runInstall(t, assetpack.KindSkill, info, snapDir, files, payload, name, overwrite)
}

// installAgentRequest is the same for agents; the interesting part there is that private skills are rows of their own.
func installAgentRequest(t *testing.T, info *auth.AuthInfo, snapDir string, files []assetpack.FileEntry,
	payload map[string]any, name string, overwrite bool) (int, map[string]any) {
	t.Helper()
	return runInstall(t, assetpack.KindAgent, info, snapDir, files, payload, name, overwrite)
}

func runInstall(t *testing.T, kind assetpack.Kind, info *auth.AuthInfo, snapDir string, files []assetpack.FileEntry,
	payload map[string]any, name string, overwrite bool) (int, map[string]any) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	// xhttp falls back to Host+Path when the handler passes no trace, so the context needs a request even though this
	// test never goes through a router.
	c.Request = httptest.NewRequest(http.MethodPost, "/api/admin/share/install", nil)

	src := &installSource{
		kind:     kind,
		manifest: assetpack.Manifest{Kind: kind, Name: name, Files: files},
		payload:  payload,
		snapDir:  snapDir,
	}
	if kind == assetpack.KindAgent {
		installAgent(c, info, src, name, installRequest{Overwrite: overwrite})
	} else {
		installSkill(c, info, src, name, installRequest{Overwrite: overwrite})
	}

	var body map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &body)
	return w.Code, body
}

func quote(ident string) string {
	return `"` + ident + `"`
}

func countRows(t *testing.T, q string) int {
	t.Helper()
	var n int
	if err := db.DB.QueryRow(q).Scan(&n); err != nil {
		t.Fatalf("count query failed: %v", err)
	}
	return n
}

func scalar(t *testing.T, q string) string {
	t.Helper()
	var s sql.NullString
	if err := db.DB.QueryRow(q).Scan(&s); err != nil {
		t.Fatalf("scalar query failed: %v", err)
	}
	return s.String
}
