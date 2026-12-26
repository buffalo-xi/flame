package llmusage

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"os"
	"testing"
	"time"

	"flame/nexus/shared/config"
	"flame/nexus/shared/db"

	"github.com/google/uuid"
)

// Skipped unless FLAME_TEST_DSN is set, e.g.
//
//	FLAME_TEST_DSN='postgres://postgres:pg@localhost:5432/postgres?sslmode=disable' go test ./shared/repository/llmusage

func setupUsageDrill(t *testing.T) *sql.DB {
	t.Helper()
	dsn := os.Getenv("FLAME_TEST_DSN")
	if dsn == "" {
		t.Skip("FLAME_TEST_DSN is not set")
	}
	conn, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := conn.Ping(); err != nil {
		conn.Close()
		t.Fatalf("ping db: %v", err)
	}
	schema := "t_llmusage_" + uuid.NewString()[:8]
	if _, err := conn.Exec(`CREATE SCHEMA ` + schema); err != nil {
		t.Fatalf("create schema: %v", err)
	}
	t.Cleanup(func() {
		_, _ = conn.Exec(`DROP SCHEMA ` + schema + ` CASCADE`)
		conn.Close()
	})
	ddl, err := os.ReadFile("../../../platform/sql/001_platform.sql")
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

func TestUsageLedgerDetailFilters(t *testing.T) {
	setupUsageDrill(t)

	day := time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)
	agentID, flowID, modelID := uuid.NewString(), uuid.NewString(), uuid.NewString()
	recs := []*Record{
		{Schema: "t0", InitiatorKind: "user", AgentID: agentID, AgentName: "helper", Source: "agent", RunID: "r-agent", SessionID: "s-1",
			ModelID: modelID, ModelName: "m1", Status: "ok", PromptTokens: 10, CompletionTokens: 5, TotalTokens: 15,
			UsageSource: "provider", CreatedAt: day},
		{Schema: "t0", InitiatorKind: "user", FlowID: flowID, FlowName: "flow-a", NodeID: "n1", Source: "flow_llm", RunID: "r-flow", SessionID: "s-2",
			ModelName: "m2", Status: "error", ErrorCode: "quota.llm_rate_limited",
			PromptTokens: 3, CompletionTokens: 0, TotalTokens: 3, UsageSource: "estimated", CreatedAt: day.Add(time.Minute)},
		{Schema: "t0", InitiatorKind: "system", Source: "flow_intent", RunID: "r-sys",
			ModelName: "m1", Status: "ok", PromptTokens: 1, CompletionTokens: 1, TotalTokens: 2,
			UsageSource: "provider", CreatedAt: day.Add(2 * time.Minute)},
	}
	for _, r := range recs {
		if err := Insert(r); err != nil {
			t.Fatalf("insert: %v", err)
		}
	}
	from, to := day.AddDate(0, 0, -1), day.AddDate(0, 0, 1)
	cases := []struct {
		name   string
		filter SummaryFilter
		want   int
	}{
		{"agent", SummaryFilter{AgentID: agentID}, 1},
		{"flow", SummaryFilter{FlowID: flowID}, 1},
		{"model", SummaryFilter{ModelID: modelID}, 1},
		{"run", SummaryFilter{RunID: "r-flow"}, 1},
		{"session", SummaryFilter{SessionID: "s-1"}, 1},
		{"status", SummaryFilter{Status: "error"}, 1},
		{"none agent", SummaryFilter{AgentID: NoneFilter}, 2},
		{"none model", SummaryFilter{ModelID: NoneFilter}, 2},
	}
	for _, tc := range cases {
		tc.filter.Schema = "t0"
		tc.filter.From = from
		tc.filter.To = to
		rows, total, err := Records(tc.filter, 50, 0)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if int(total) != tc.want || len(rows) != tc.want {
			t.Fatalf("%s: total=%d len=%d want %d", tc.name, total, len(rows), tc.want)
		}
	}
}

func TestUsageLedgerSummaryRollupAndRetention(t *testing.T) {
	setupUsageDrill(t)

	day := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	alice, bob := uuid.NewString(), uuid.NewString()
	c := 0.5
	recs := []*Record{
		{Schema: "t0", UserID: alice, UserName: "Alice", InitiatorKind: "user", Source: "agent",
			RunID: "run-1", AgentID: uuid.NewString(), AgentName: "main", ModelID: uuid.NewString(), ModelName: "m1",
			Status: "ok", PromptTokens: 100, CompletionTokens: 50, TotalTokens: 150, UsageSource: "provider",
			LatencyMs: 100, Cost: &c, CreatedAt: day},
		{Schema: "t0", UserID: bob, UserName: "Bob", InitiatorKind: "user", Source: "flow_llm",
			RunID: "run-2", FlowID: uuid.NewString(), FlowName: "f1", ModelName: "m1",
			Status: "error", PromptTokens: 20, CompletionTokens: 0, TotalTokens: 20, UsageSource: "estimated",
			CreatedAt: day.Add(time.Hour)},
		{Schema: "t0", InitiatorKind: "system", Source: "agent", RunID: "run-3", ModelName: "m2",
			Status: "ok", PromptTokens: 10, CompletionTokens: 5, TotalTokens: 15, UsageSource: "provider",
			CreatedAt: day.Add(2 * time.Hour)},
	}
	for _, r := range recs {
		if err := Insert(r); err != nil {
			t.Fatalf("insert: %v", err)
		}
	}

	from, to := day.AddDate(0, 0, -1), day.AddDate(0, 0, 1)
	totals, groups, err := Summary(SummaryFilter{Schema: "t0", From: from, To: to, GroupBy: "user"})
	if err != nil {
		t.Fatalf("Summary: %v", err)
	}
	if totals.Calls != 3 || totals.ErrorCalls != 1 || totals.TotalTokens != 185 || totals.Cost == nil || *totals.Cost != 0.5 {
		t.Fatalf("totals = %+v", totals)
	}
	if len(groups) != 3 {
		t.Fatalf("user groups = %+v", groups)
	}

	if n, err := SumTokens("t0", alice, from, to); err != nil || n != 150 {
		t.Fatalf("SumTokens alice = %d, %v", n, err)
	}
	if n, err := SumTokens("t0", "", from, to); err != nil || n != 185 {
		t.Fatalf("SumTokens tenant = %d, %v", n, err)
	}
	u, err := RunUsageFor("t0", "run-1")
	if err != nil || u == nil || u.TotalTokens != 150 || u.Calls != 1 {
		t.Fatalf("RunUsageFor = %+v, %v", u, err)
	}
	rows, total, err := Records(SummaryFilter{Schema: "t0", From: from, To: to}, 10, 0)
	if err != nil || total != 3 || len(rows) != 3 {
		t.Fatalf("Records total=%d len=%d err=%v", total, len(rows), err)
	}
	plat, err := PlatformSummary(from, to)
	if err != nil || len(plat) != 1 || plat[0].Schema != "t0" || plat[0].TotalTokens != 185 {
		t.Fatalf("PlatformSummary = %+v, %v", plat, err)
	}

	if err := RollupDay(day); err != nil {
		t.Fatalf("RollupDay: %v", err)
	}
	if err := RollupDay(day); err != nil {
		t.Fatalf("RollupDay twice (idempotent): %v", err)
	}
	var rollupTokens int64
	if err := db.DB.QueryRow(`SELECT COALESCE(sum(total_tokens),0) FROM `+table("llm_usage_daily")+` WHERE day = $1::date`, "2026-12-20").Scan(&rollupTokens); err != nil {
		t.Fatalf("read rollup: %v", err)
	}
	if rollupTokens != 185 {
		t.Fatalf("rollup tokens = %d, want 185", rollupTokens)
	}

	// Retention pruning removes only raw rows older than the cutoff.
	if n, err := DeleteOlderThan(day.Add(time.Hour)); err != nil || n != 1 {
		t.Fatalf("DeleteOlderThan = %d, %v", n, err)
	}
}

func TestLLMUsageRetentionSettingsAndTenantGrants(t *testing.T) {
	setupUsageDrill(t)

	if st, err := GetSettings(); err != nil || st != nil {
		t.Fatalf("default settings = %+v, %v (want nil, nil)", st, err)
	}
	if got := EffectiveRetentionDays(45); got != 45 {
		t.Fatalf("fallback retention = %d, want 45", got)
	}
	if err := SetSettings(30, ""); err != nil {
		t.Fatalf("SetSettings: %v", err)
	}
	if got := EffectiveRetentionDays(45); got != 30 {
		t.Fatalf("effective retention = %d, want 30", got)
	}

	// Tenant purge permission defaults to allowed; only an explicit false revokes it.
	if ok, err := PurgeAllowed("t0"); err != nil || !ok {
		t.Fatalf("default PurgeAllowed = %v, %v (want true)", ok, err)
	}
	if err := SetPurgeAllowed("t0", false, ""); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	if ok, err := PurgeAllowed("t0"); err != nil || ok {
		t.Fatalf("revoked PurgeAllowed = %v, %v (want false)", ok, err)
	}
	if ok, err := PurgeAllowed("t1"); err != nil || !ok {
		t.Fatalf("other tenant should stay allowed: %v, %v", ok, err)
	}
	m, err := PurgeAllowedMap()
	if err != nil || m["t0"] != false {
		t.Fatalf("PurgeAllowedMap = %v, %v", m, err)
	}
	if err := SetPurgeAllowed("t0", true, ""); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if ok, _ := PurgeAllowed("t0"); !ok {
		t.Fatalf("restored PurgeAllowed should be true")
	}
}

func TestLLMUsagePurgeRollupAndMonthClamp(t *testing.T) {
	setupUsageDrill(t)

	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	old := time.Date(2026, 11, 10, 10, 0, 0, 0, time.UTC)
	curMonth := time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)
	recs := []*Record{
		{Schema: "t0", InitiatorKind: "user", Source: "agent", ModelName: "m1", Status: "ok", PromptTokens: 10, CompletionTokens: 5, TotalTokens: 15, UsageSource: "provider", CreatedAt: old},
		{Schema: "t1", InitiatorKind: "user", Source: "agent", ModelName: "m1", Status: "ok", PromptTokens: 7, CompletionTokens: 3, TotalTokens: 10, UsageSource: "provider", CreatedAt: old.Add(time.Hour)},
		{Schema: "t0", InitiatorKind: "user", Source: "agent", ModelName: "m1", Status: "ok", PromptTokens: 4, CompletionTokens: 1, TotalTokens: 5, UsageSource: "provider", CreatedAt: curMonth},
	}
	for _, r := range recs {
		if err := Insert(r); err != nil {
			t.Fatalf("insert: %v", err)
		}
	}

	// Range inside the current month clamps to nothing -> ErrPurgeRangeEmpty.
	if _, _, _, _, err := PurgePreview("t0", time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC), time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC), now); !errors.Is(err, ErrPurgeRangeEmpty) {
		t.Fatalf("current-month range: got %v, want ErrPurgeRangeEmpty", err)
	}

	raw, daily, days, effTo, err := PurgePreview("t0", time.Time{}, time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC), now)
	if err != nil {
		t.Fatalf("preview: %v", err)
	}
	if raw != 1 || daily != 0 || days != 1 || effTo.Format("2006-01-02") != "2026-12-01" {
		t.Fatalf("preview = raw %d daily %d days %d effTo %s", raw, daily, days, effTo.Format("2006-01-02"))
	}

	res, err := Purge(context.Background(), "t0", time.Time{}, time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC), false, now)
	if err != nil {
		t.Fatalf("purge: %v", err)
	}
	if res.DeletedRecords != 1 || res.Days != 1 || res.EffectiveTo.Format("2006-01-02") != "2026-12-01" {
		t.Fatalf("purge result = %+v", res)
	}
	// t0's old raw row is gone, its current-month row remains; t1's old raw row is untouched.
	var t0Old, t0Current, t1Old int
	_ = db.DB.QueryRow(`SELECT count(*) FROM ` + table("llm_usage_records") + ` WHERE schema_name='t0' AND created_at < '2026-12-01T00:00:00Z'`).Scan(&t0Old)
	_ = db.DB.QueryRow(`SELECT count(*) FROM ` + table("llm_usage_records") + ` WHERE schema_name='t0' AND created_at >= '2026-12-01T00:00:00Z'`).Scan(&t0Current)
	_ = db.DB.QueryRow(`SELECT count(*) FROM ` + table("llm_usage_records") + ` WHERE schema_name='t1' AND created_at < '2026-12-01T00:00:00Z'`).Scan(&t1Old)
	if t0Old != 0 || t0Current != 1 || t1Old != 1 {
		t.Fatalf("raw rows after purge: t0Old=%d t0Current=%d t1Old=%d", t0Old, t0Current, t1Old)
	}
	// The day was rolled up before deletion: t0's 15 tokens are preserved in llm_usage_daily.
	var t0Daily int64
	_ = db.DB.QueryRow(`SELECT COALESCE(sum(total_tokens),0) FROM ` + table("llm_usage_daily") + ` WHERE schema_name='t0' AND day='2026-11-10'`).Scan(&t0Daily)
	if t0Daily != 15 {
		t.Fatalf("daily rollup for t0 = %d, want 15", t0Daily)
	}
	// Re-running rollup must not wipe an already-purged tenant's rollup row (upsert, not delete+insert).
	if err := RollupDay(old); err != nil {
		t.Fatalf("RollupDay after purge: %v", err)
	}
	_ = db.DB.QueryRow(`SELECT COALESCE(sum(total_tokens),0) FROM ` + table("llm_usage_daily") + ` WHERE schema_name='t0' AND day='2026-11-10'`).Scan(&t0Daily)
	if t0Daily != 15 {
		t.Fatalf("daily rollup after re-rollup = %d, want 15 (must not be wiped)", t0Daily)
	}

	// include_daily removes only the requested tenant's daily rows for the range.
	res2, err := Purge(context.Background(), "t0", time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), true, now)
	if err != nil {
		t.Fatalf("purge include_daily: %v", err)
	}
	if res2.DeletedDaily != 1 {
		t.Fatalf("deleted daily = %d, want 1", res2.DeletedDaily)
	}
	var t1Daily int64
	_ = db.DB.QueryRow(`SELECT COALESCE(sum(total_tokens),0) FROM ` + table("llm_usage_daily") + ` WHERE schema_name='t1' AND day='2026-11-10'`).Scan(&t1Daily)
	if t1Daily != 10 {
		t.Fatalf("t1 daily rollup = %d, want 10 (must not be deleted)", t1Daily)
	}
}
