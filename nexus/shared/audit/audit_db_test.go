package audit

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"flame/nexus/shared/config"
	"flame/nexus/shared/db"

	"github.com/gin-gonic/gin"
)

// Skipped unless FLAME_TEST_DSN is set. Creates a throwaway schema, applies the platform baseline
// (platform/sql/001_platform.sql) into it, and restores the globals afterwards.
func setupAuditDrill(t *testing.T) *sql.DB {
	t.Helper()
	dsn := os.Getenv("FLAME_TEST_DSN")
	if dsn == "" {
		t.Skip("FLAME_TEST_DSN is not set")
	}
	conn, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	if err := conn.Ping(); err != nil {
		conn.Close()
		t.Fatalf("reach database: %v", err)
	}
	schema := fmt.Sprintf("t_audit_%d", time.Now().UnixNano()%1_000_000)
	if _, err := conn.Exec(`CREATE SCHEMA ` + schema); err != nil {
		conn.Close()
		t.Fatalf("create schema: %v", err)
	}
	t.Cleanup(func() {
		_, _ = conn.Exec(`DROP SCHEMA ` + schema + ` CASCADE`)
		conn.Close()
	})
	ddl, err := os.ReadFile("../../platform/sql/001_platform.sql")
	if err != nil {
		t.Fatalf("read baseline: %v", err)
	}
	base := bytes.ReplaceAll(ddl, []byte("platform."), []byte(schema+"."))
	base = bytes.Replace(base, []byte("CREATE SCHEMA IF NOT EXISTS platform;"), nil, 1)
	if _, err := conn.Exec(string(base)); err != nil {
		t.Fatalf("apply baseline: %v", err)
	}
	prevCfg, prevDB := config.Cfg, db.DB
	config.Cfg = &config.Config{Database: config.DatabaseConfig{PlatformSchema: schema}}
	db.DB = conn
	t.Cleanup(func() { config.Cfg, db.DB = prevCfg, prevDB })
	return conn
}

func TestAuditInsertListGetAndIsolation(t *testing.T) {
	setupAuditDrill(t)

	e := &Entry{
		Schema: "t0", ActorKind: ActorTenant, ActorID: "00000000-0000-0000-0000-000000000001", ActorName: "alice",
		Action: "user.create", TargetType: "user", TargetID: "u1", TargetName: "bob", HTTPMethod: "POST", Path: "/admin/users/create",
		Status: "ok", Before: map[string]any{"password": "old"}, After: map[string]any{"name": "bob", "password": "new"},
	}
	if err := Insert(e); err != nil {
		t.Fatalf("insert: %v", err)
	}
	if err := Insert(&Entry{Schema: "t1", ActorKind: ActorTenant, ActorName: "carol", Action: "user.create", Status: "ok"}); err != nil {
		t.Fatalf("insert t1: %v", err)
	}

	rows, total, err := List(Filter{Schema: "t0"}, 10, 0)
	if err != nil || total != 1 || len(rows) != 1 {
		t.Fatalf("tenant filter: rows=%v total=%d err=%v", rows, total, err)
	}
	if rows[0].Action != "user.create" || rows[0].ActorName != "alice" {
		t.Fatalf("unexpected row: %+v", rows[0])
	}
	got, err := Get(rows[0].ID, "t0")
	if err != nil || got == nil {
		t.Fatalf("get: %v %v", got, err)
	}
	if string(got.After) == "" || string(bytes.ReplaceAll(got.After, []byte(" "), nil)) == "" {
		t.Fatalf("after snapshot missing")
	}
	var after map[string]any
	if err := json.Unmarshal(got.After, &after); err != nil {
		t.Fatalf("decode after: %v", err)
	}
	if after["password"] != "***" || after["name"] != "bob" {
		t.Fatalf("stored snapshot not redacted: %v", after)
	}
	if cross, _ := Get(rows[0].ID, "t1"); cross != nil {
		t.Fatalf("another tenant must not read the row: %+v", cross)
	}
	if _, _, err := List(Filter{Schema: "t0", Action: "asset.review"}, 10, 0); err != nil {
		t.Fatalf("action filter: %v", err)
	}
}

func TestAuditMiddlewareRecordsMutatingAndSkipsGet(t *testing.T) {
	setupAuditDrill(t)
	gin.SetMode(gin.TestMode)

	r := gin.New()
	r.Use(func(c *gin.Context) {
		actor := &Actor{Kind: ActorTenant, ID: "00000000-0000-0000-0000-000000000002", Name: "alice", Schema: "t0"}
		c.Set("testActor", *actor)
		c.Next()
	})
	r.Use(Middleware(func(c *gin.Context) (Actor, bool) {
		if a, ok := c.Get("testActor"); ok {
			return a.(Actor), true
		}
		return Actor{}, false
	}))
	r.POST("/admin/users/create", func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"ok": true}) })
	r.GET("/admin/users/list", func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"ok": true}) })

	req := httptest.NewRequest(http.MethodPost, "/admin/users/create", bytes.NewBufferString(`{"name":"bob","password":"secret"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("unexpected status %d", w.Code)
	}
	req2 := httptest.NewRequest(http.MethodGet, "/admin/users/list", nil)
	w2 := httptest.NewRecorder()
	r.ServeHTTP(w2, req2)

	deadline := time.Now().Add(2 * time.Second)
	var rows []Row
	var total int64
	for time.Now().Before(deadline) {
		var err error
		rows, total, err = List(Filter{Schema: "t0"}, 10, 0)
		if err != nil {
			t.Fatalf("list: %v", err)
		}
		if total >= 1 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if total != 1 || len(rows) != 1 {
		t.Fatalf("expected exactly one audit row (GET skipped), got total=%d rows=%v", total, rows)
	}
	if rows[0].Action != "http:POST /admin/users/create" || rows[0].ActorName != "alice" || rows[0].Status != "ok" {
		t.Fatalf("unexpected middleware row: %+v", rows[0])
	}
	got, err := Get(rows[0].ID, "t0")
	if err != nil || got == nil {
		t.Fatalf("get: %v %v", got, err)
	}
	var after map[string]any
	if err := json.Unmarshal(got.After, &after); err != nil {
		t.Fatalf("decode after: %v", err)
	}
	if after["password"] != "***" || after["name"] != "bob" {
		t.Fatalf("request body not redacted: %v", after)
	}
}

func TestAuditActorsListsDistinctActors(t *testing.T) {
	setupAuditDrill(t)
	if err := Insert(&Entry{Schema: "t0", ActorKind: ActorTenant, ActorID: "00000000-0000-0000-0000-000000000011", ActorName: "alice", Action: "user.create", Status: "ok"}); err != nil {
		t.Fatal(err)
	}
	if err := Insert(&Entry{Schema: "t0", ActorKind: ActorTenant, ActorID: "00000000-0000-0000-0000-000000000011", ActorName: "alice", Action: "user.update", Status: "ok"}); err != nil {
		t.Fatal(err)
	}
	if err := Insert(&Entry{Schema: "t1", ActorKind: ActorTenant, ActorID: "00000000-0000-0000-0000-000000000012", ActorName: "bob", Action: "user.create", Status: "ok"}); err != nil {
		t.Fatal(err)
	}
	actors, err := Actors("t0")
	if err != nil || len(actors) != 1 || actors[0].Name != "alice" || actors[0].ID != "00000000-0000-0000-0000-000000000011" {
		t.Fatalf("actors(t0) = %+v err=%v", actors, err)
	}
	all, err := Actors("")
	if err != nil || len(all) != 2 {
		t.Fatalf("actors(all) = %+v err=%v", all, err)
	}
}

func TestAuditPurgeRetentionAndPermissions(t *testing.T) {
	setupAuditDrill(t)
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	old := now.AddDate(0, 0, -100)
	recent := now.AddDate(0, 0, -1)
	if err := Insert(&Entry{Schema: "t0", ActorKind: ActorTenant, ActorName: "alice", Action: "user.create", Status: "ok", OccurredAt: old}); err != nil {
		t.Fatal(err)
	}
	if err := Insert(&Entry{Schema: "t0", ActorKind: ActorTenant, ActorName: "alice", Action: "user.update", Status: "ok", OccurredAt: recent}); err != nil {
		t.Fatal(err)
	}
	if err := Insert(&Entry{Schema: "t1", ActorKind: ActorTenant, ActorName: "bob", Action: "user.create", Status: "ok", OccurredAt: old}); err != nil {
		t.Fatal(err)
	}

	if allowed, err := PurgeAllowed("t0"); err != nil || allowed {
		t.Fatalf("default permission = %v err=%v, want false", allowed, err)
	}
	if err := SetPurgeAllowed("t0", true, ""); err != nil {
		t.Fatal(err)
	}
	if allowed, err := PurgeAllowed("t0"); err != nil || !allowed {
		t.Fatalf("granted permission = %v err=%v, want true", allowed, err)
	}

	if err := SetSettings(60, ""); err != nil {
		t.Fatal(err)
	}
	if got := EffectiveRetentionDays(); got != 60 {
		t.Fatalf("retention days = %d, want 60", got)
	}
	n, err := PurgeExpired(now)
	if err != nil || n != 2 {
		t.Fatalf("PurgeExpired = %d err=%v, want 2 old rows (t0 + t1)", n, err)
	}
	rows, total, err := List(Filter{Schema: "t0"}, 10, 0)
	if err != nil || total != 1 || len(rows) != 1 || rows[0].Action != "user.update" {
		t.Fatalf("after retention purge t0 = %+v total=%d err=%v", rows, total, err)
	}

	// Manual purge cannot pass the configured 60-day retention window (cutoff = now - 60d).
	if _, _, _, _, rerr := ResolvePurgeRange("t0", recent.Add(-time.Hour), recent.Add(time.Hour), now); !errors.Is(rerr, ErrPurgeWithinRetention) {
		t.Fatalf("range inside retention = %v, want ErrPurgeWithinRetention", rerr)
	}
	from, to, err := ParsePurgeRange("2026-09-01", "2026-12-31", now)
	if err != nil {
		t.Fatal(err)
	}
	_, effTo, days, clamped, rerr := ResolvePurgeRange("t0", from, to, now)
	if rerr != nil || !clamped || days != 60 || !effTo.Equal(now.AddDate(0, 0, -60)) {
		t.Fatalf("ResolvePurgeRange = %s days=%d clamped=%v err=%v", effTo, days, clamped, rerr)
	}

	// Per-tenant override: t0 follows 60 days by default; set t0 to 10 days and t1 to 0 (forever).
	ten := 10
	forever := 0
	if err := SetTenantRetention("t0", &ten, ""); err != nil {
		t.Fatal(err)
	}
	if err := SetTenantRetention("t1", &forever, ""); err != nil {
		t.Fatal(err)
	}
	if got := EffectiveTenantRetentionDays("t0"); got != 10 {
		t.Fatalf("t0 effective retention = %d, want 10", got)
	}
	if got := EffectiveTenantRetentionDays("t1"); got != 0 {
		t.Fatalf("t1 effective retention = %d, want 0 (forever override)", got)
	}
	if err := SetTenantRetention("t0", nil, ""); err != nil {
		t.Fatal(err)
	}
	if got := EffectiveTenantRetentionDays("t0"); got != 60 {
		t.Fatalf("t0 after clearing override = %d, want global 60", got)
	}

	// retention_days = 0 (forever) disables manual purge: t1 has the explicit forever override.
	if _, err := PurgePreview("t1", old.Add(-time.Hour), now); !errors.Is(err, ErrPurgeRetentionForever) {
		t.Fatalf("PurgePreview with forever retention = %v, want ErrPurgeRetentionForever", err)
	}

	// Positive retention (1 day) permits purging only rows older than the cutoff; the recent row survives.
	if err := SetTenantRetention("t1", nil, ""); err != nil {
		t.Fatal(err)
	}
	if err := SetSettings(1, ""); err != nil {
		t.Fatal(err)
	}
	realNow := time.Now().UTC()
	if err := Insert(&Entry{Schema: "t1", ActorKind: ActorTenant, ActorName: "bob", Action: "user.update", Status: "ok", OccurredAt: realNow.Add(-12 * time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if err := Insert(&Entry{Schema: "t1", ActorKind: ActorTenant, ActorName: "bob", Action: "user.delete", Status: "ok", OccurredAt: realNow.Add(-time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if err := Insert(&Entry{Schema: "t1", ActorKind: ActorTenant, ActorName: "bob", Action: "user.create", Status: "ok", OccurredAt: realNow.AddDate(0, 0, -50)}); err != nil {
		t.Fatal(err)
	}
	cnt, err := PurgePreview("t1", realNow.AddDate(0, 0, -100), realNow)
	if err != nil || cnt != 1 {
		t.Fatalf("PurgePreview t1 = %d err=%v, want 1", cnt, err)
	}
	deleted, err := Purge("t1", realNow.AddDate(0, 0, -100), realNow)
	if err != nil || deleted != 1 {
		t.Fatalf("Purge t1 = %d err=%v, want 1", deleted, err)
	}
	// t0's old recent row is untouched; t1 keeps the two rows inside the 1-day window.
	if _, total, _ := List(Filter{Schema: "t0"}, 10, 0); total != 1 {
		t.Fatalf("t0 rows after t1 purge = %d, want 1", total)
	}
	if _, total, _ := List(Filter{Schema: "t1"}, 10, 0); total != 2 {
		t.Fatalf("t1 rows after purge = %d, want 2 (12h old + 1h old)", total)
	}
}
