package sharedassets

import (
	"bytes"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/lib/pq"

	"flame/nexus/shared/config"
	"flame/nexus/shared/db"
)

// The market's state machine lives here, and until this file existed nothing exercised it: platform/handler/* and
// admin/share/* carry no tests at all, so listing, review, delisting, re-listing, the visibility allowlist and the install
// log were only ever walked through by hand. The failure modes are quiet ones - a delisted asset still showing up in the
// market, a stale build overwriting a newer snapshot, a second listing of the same name slipping past the unique index -
// and none of them are visible to a test that does not talk to PostgreSQL.
//
// Skipped unless FLAME_TEST_DSN is set, e.g.
//
//	FLAME_TEST_DSN='postgres://postgres:pg@localhost:5432/postgres?sslmode=disable' go test ./shared/repository/sharedassets
//
// It applies platform/sql/shared_assets.sql (plus asset_pack_digest.sql, which adds the install digest column) into a
// throwaway schema of that database and drops it again; the platform schema itself is never touched.

type marketDrill struct {
	conn   *sql.DB
	schema string
}

// setupMarketDrill creates a throwaway platform schema and points the package globals at it, the way the service points
// them at the configured platform schema.
func setupMarketDrill(t *testing.T) *marketDrill {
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

	schema := fmt.Sprintf("t_market_%d", time.Now().UnixNano()%1_000_000)
	exec := func(stmt string) {
		t.Helper()
		if _, err := conn.Exec(stmt); err != nil {
			t.Fatalf("setup failed at %q: %v", firstStatementLine(stmt), err)
		}
	}

	exec(`CREATE SCHEMA ` + schema)
	t.Cleanup(func() {
		_, _ = conn.Exec(`DROP SCHEMA ` + schema + ` CASCADE`)
		conn.Close()
	})

	// shared_assets.sql declares foreign keys into platform.users / platform.tenants, so the drill schema carries a stub
	// of each. Rewriting the prefix is the whole difference from a real platform schema - the keys still resolve, and the
	// alternative (running against the real schema) would leave test rows in a developer's market.
	exec(`CREATE TABLE ` + schema + `.users (id uuid PRIMARY KEY)`)
	exec(`CREATE TABLE ` + schema + `.tenants (schema_name varchar(32) PRIMARY KEY, display_name varchar(64) NOT NULL DEFAULT '')`)
	exec(`INSERT INTO ` + schema + `.tenants (schema_name, display_name) VALUES ('t0', 'Tenant Zero'), ('t1', 'Tenant One')`)
	for _, name := range []string{"shared_assets.sql", "asset_pack_digest.sql"} {
		ddl, err := os.ReadFile("../../../platform/sql/" + name)
		if err != nil {
			t.Fatalf("failed to read platform/sql/%s: %v", name, err)
		}
		exec(string(bytes.ReplaceAll(ddl, []byte("platform."), []byte(schema+"."))))
	}

	prevCfg, prevDB := config.Cfg, db.DB
	config.Cfg = &config.Config{Database: config.DatabaseConfig{PlatformSchema: schema}}
	db.DB = conn
	t.Cleanup(func() {
		config.Cfg, db.DB = prevCfg, prevDB
	})

	return &marketDrill{conn: conn, schema: schema}
}

// sampleListing returns a pending skill listing with the fields the market writes on every row.
func sampleListing(name, sourceSchema string) *Asset {
	return &Asset{
		ID:           uuid.NewString(),
		Kind:         KindSkill,
		Name:         name,
		DisplayName:  name,
		Description:  "drill listing",
		SourceSchema: sourceSchema,
		SourceID:     uuid.NewString(),
		Build:        1,
		Status:       StatusPending,
		Visibility:   VisibilityAll,
		Manifest:     []byte(`{"kind":"skill","name":"` + name + `","files":[{"path":"SKILL.md","size":5,"sha256":"x"}]}`),
		Payload:      []byte(`{"name":"` + name + `","description":"drill listing"}`),
		ListedByName: "drill-user",
	}
}

func TestListingLifecycleThroughTheDatabase(t *testing.T) {
	setupMarketDrill(t)

	listing := sampleListing("Demo Skill", "t0")
	if err := Insert(listing); err != nil {
		t.Fatalf("failed to insert a pending listing: %v", err)
	}
	row, err := Get(listing.ID)
	if err != nil || row == nil {
		t.Fatalf("failed to read the row back: %v", err)
	}
	if row.Status != StatusPending || row.Build != 1 || row.Imported() {
		t.Fatalf("a new listing is not pending/build 1/local: %+v", row)
	}

	// A pending asset is waiting for review, so it must not be in the listed set yet.
	if listed, _ := List(Filter{Kind: KindSkill, Status: StatusListed}); len(listed) != 0 {
		t.Fatalf("a pending asset showed up as listed: %d", len(listed))
	}

	if err := Review(listing.ID, StatusListed, "looks fine", ""); err != nil {
		t.Fatalf("failed to approve the listing: %v", err)
	}
	listed, err := List(Filter{Kind: KindSkill, Status: StatusListed, SourceSchema: "t0"})
	if err != nil || len(listed) != 1 {
		t.Fatalf("approved asset not listed: %d %v", len(listed), err)
	}
	if n, _ := Count(Filter{Kind: KindSkill, Status: StatusListed}); n != 1 {
		t.Fatalf("Count disagrees with List: %d", n)
	}
	if byOrigin, _ := CountByOrigin(Filter{}); byOrigin[""] != 1 {
		t.Fatalf("a locally listed asset is not counted under the empty origin: %v", byOrigin)
	}

	// Delisting keeps the row (provenance, install log) and removes it from the market view.
	if err := Review(listing.ID, StatusDelisted, "taken down", ""); err != nil {
		t.Fatalf("failed to delist: %v", err)
	}
	if listed, _ := List(Filter{Status: StatusListed}); len(listed) != 0 {
		t.Fatalf("a delisted asset is still listed: %d", len(listed))
	}
	if row, _ := Get(listing.ID); row == nil || row.Status != StatusDelisted || row.ReviewNote != "taken down" {
		t.Fatalf("the delisted row lost its status or note: %+v", row)
	}

	// Re-listing overwrites the snapshot with a higher build; the older build must lose rather than roll the market back.
	relisted := *listing
	relisted.Build = 2
	relisted.Status = StatusPending
	if err := UpdateListing(&relisted); err != nil {
		t.Fatalf("failed to re-list: %v", err)
	}
	if row, _ := Get(listing.ID); row.Build != 2 || row.Status != StatusPending {
		t.Fatalf("re-listing did not bump the build back to pending: %+v", row)
	}
	if err := UpdateListing(&relisted); !errors.Is(err, ErrStaleBuild) {
		t.Fatalf("an equal build was not refused as stale: %v", err)
	}

	// The unlisted sweep names the snapshot directories to remove, and Delete removes the row itself.
	if err := Review(listing.ID, StatusDelisted, "", ""); err != nil {
		t.Fatalf("failed to delist before the sweep: %v", err)
	}
	if _, err := DeleteMineUnlisted("t0"); err != nil {
		t.Fatalf("failed to sweep unlisted assets: %v", err)
	}
	if err := Delete(listing.ID); err != nil {
		t.Fatalf("failed to delete the row: %v", err)
	}
	if row, _ := Get(listing.ID); row != nil {
		t.Fatalf("the row survived Delete: %+v", row)
	}
}

func TestListingNameIsUniqueThroughTheDatabase(t *testing.T) {
	setupMarketDrill(t)

	first := sampleListing("Demo Skill", "t0")
	if err := Insert(first); err != nil {
		t.Fatalf("failed to insert the first listing: %v", err)
	}

	// Same kind, same source schema, same name in a different case: the index is on lower(name), so this is a conflict.
	duplicate := sampleListing("demo skill", "t0")
	var pqErr *pq.Error
	if err := Insert(duplicate); !errors.As(err, &pqErr) || pqErr.Code != "23505" {
		t.Fatalf("a case-different duplicate was accepted (want 23505): %v", err)
	}

	// The same name under another kind or another source schema is a different asset and must be allowed.
	otherKind := sampleListing("Demo Skill", "t0")
	otherKind.Kind = KindAgent
	if err := Insert(otherKind); err != nil {
		t.Fatalf("the same name under another kind was rejected: %v", err)
	}
	otherTenant := sampleListing("Demo Skill", "t1")
	if err := Insert(otherTenant); err != nil {
		t.Fatalf("the same name under another source schema was rejected: %v", err)
	}

	// Lookup by name is case insensitive and scoped to the origin/schema/kind triple.
	hit, err := FindByOriginName("", KindSkill, "t0", "DEMO SKILL")
	if err != nil || hit == nil || hit.ID != first.ID {
		t.Fatalf("name lookup did not find the original listing: %+v %v", hit, err)
	}
	if hit, _ := FindByOriginName("site-b", KindSkill, "t0", "Demo Skill"); hit != nil {
		t.Fatalf("name lookup crossed into another origin: %+v", hit)
	}
}

func TestVisibilityAndInstallsThroughTheDatabase(t *testing.T) {
	setupMarketDrill(t)

	listing := sampleListing("Demo Skill", "t0")
	if err := Insert(listing); err != nil {
		t.Fatalf("failed to insert: %v", err)
	}
	if err := Review(listing.ID, StatusListed, "", ""); err != nil {
		t.Fatalf("failed to approve: %v", err)
	}

	// Visible to everyone, then to one tenant only: the market browse filter must follow the allowlist, including the
	// "listed only" part it implies.
	if n, _ := Count(Filter{VisibleTo: "t0"}); n != 1 {
		t.Fatalf("a world-visible asset is not visible to t0: %d", n)
	}
	if err := SetVisibility(listing.ID, VisibilityAllowlist, []string{"t1"}); err != nil {
		t.Fatalf("failed to set the allowlist: %v", err)
	}
	if schemas, _ := VisibleSchemas(listing.ID); len(schemas) != 1 || schemas[0] != "t1" {
		t.Fatalf("the allowlist did not stick: %v", schemas)
	}
	if n, _ := Count(Filter{VisibleTo: "t0"}); n != 0 {
		t.Fatalf("a t1-only asset is visible to t0: %d", n)
	}
	if n, _ := Count(Filter{VisibleTo: "t1"}); n != 1 {
		t.Fatalf("a t1-only asset is not visible to t1: %d", n)
	}
	if err := SetVisibility(listing.ID, VisibilityAll, nil); err != nil {
		t.Fatalf("failed to clear the allowlist: %v", err)
	}
	if schemas, _ := VisibleSchemas(listing.ID); len(schemas) != 0 {
		t.Fatalf("clearing the allowlist left rows behind: %v", schemas)
	}

	// The install log is what the market shows as "installed in these tenants", and its digest is what the peer-pull
	// path compares to decide whether a newer snapshot exists.
	if err := RecordInstall(listing.ID, "t1", 2, "Demo Skill", listing.SourceID, "", "drill-user", "digest-abc"); err != nil {
		t.Fatalf("failed to record an install: %v", err)
	}
	if digest, _ := LatestInstallDigest("t1", listing.SourceID); digest != "digest-abc" {
		t.Fatalf("LatestInstallDigest returned %q", digest)
	}
	if n, _ := CountInstalls(listing.ID); n != 1 {
		t.Fatalf("CountInstalls returned %d", n)
	}
	if installs, _ := InstallsBy("t1"); len(installs) != 1 {
		t.Fatalf("InstallsBy(t1) returned %d rows", len(installs))
	}
	if ok, err := DeleteInstall(listing.ID, "t1", listing.SourceID); err != nil || !ok {
		t.Fatalf("DeleteInstall returned %v %v", ok, err)
	}
	if n, _ := CountInstalls(listing.ID); n != 0 {
		t.Fatalf("the install row survived DeleteInstall: %d", n)
	}
}

// firstStatementLine keeps setup failures readable: the DDL files are hundreds of lines, and the driver error only names
// the position.
func firstStatementLine(stmt string) string {
	if i := strings.IndexByte(stmt, '\n'); i >= 0 {
		return stmt[:i]
	}
	return stmt
}
