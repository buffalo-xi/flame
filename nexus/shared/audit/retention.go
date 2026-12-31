package audit

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"flame/nexus/shared/config"
	"flame/nexus/shared/db"
	"flame/tools/xlog"

	"github.com/lib/pq"
)

// Settings is the single-row platform.audit_settings record.
type Settings struct {
	RetentionDays int
	UpdatedBy     string
	UpdatedAt     time.Time
}

func platformTable(name string) string {
	return pq.QuoteIdentifier(config.Cfg.Database.PlatformSchema) + "." + pq.QuoteIdentifier(name)
}

func settingsTable() string { return platformTable("audit_settings") }
func grantsTable() string   { return platformTable("audit_purge_grants") }

// GetSettings returns nil, nil when no row has been saved yet.
func GetSettings() (*Settings, error) {
	var s Settings
	var by sql.NullString
	err := db.DB.QueryRow(`SELECT retention_days, COALESCE(updated_by::text,''), updated_at FROM `+settingsTable()+` WHERE id = 1`).
		Scan(&s.RetentionDays, &by, &s.UpdatedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	s.UpdatedBy = by.String
	return &s, nil
}

// SetSettings saves the audit retention window (0 = keep forever, positive = days).
func SetSettings(days int, updatedBy string) error {
	_, err := db.DB.Exec(`INSERT INTO `+settingsTable()+` (id, retention_days, updated_at, updated_by)
		VALUES (1, $1, now(), NULLIF($2,'')::uuid)
		ON CONFLICT (id) DO UPDATE
		   SET retention_days = EXCLUDED.retention_days,
		       updated_at = now(),
		       updated_by = EXCLUDED.updated_by`, days, updatedBy)
	return err
}

// EffectiveRetentionDays returns the configured retention window (0 = keep forever).
func EffectiveRetentionDays() int {
	s, err := GetSettings()
	if err == nil && s != nil && s.RetentionDays > 0 {
		return s.RetentionDays
	}
	return 0
}

func tenantSettingsTable() string { return platformTable("audit_tenant_settings") }

// TenantRetentionOverride returns the tenant's explicit retention_days, or nil when it follows the global default.
func TenantRetentionOverride(schema string) (*int, error) {
	var days sql.NullInt64
	err := db.DB.QueryRow(`SELECT retention_days FROM `+tenantSettingsTable()+` WHERE tenant_id = $1`, schema).Scan(&days)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !days.Valid {
		return nil, nil
	}
	v := int(days.Int64)
	return &v, nil
}

// SetTenantRetention sets (or clears with nil) a tenant's audit retention override.
func SetTenantRetention(schema string, days *int, updatedBy string) error {
	if days == nil {
		_, err := db.DB.Exec(`DELETE FROM `+tenantSettingsTable()+` WHERE tenant_id = $1`, schema)
		return err
	}
	_, err := db.DB.Exec(`INSERT INTO `+tenantSettingsTable()+` (tenant_id, retention_days, updated_at, updated_by)
		VALUES ($1, $2, now(), NULLIF($3,'')::uuid)
		ON CONFLICT (tenant_id) DO UPDATE
		   SET retention_days = EXCLUDED.retention_days,
		       updated_at = now(),
		       updated_by = EXCLUDED.updated_by`, schema, *days, updatedBy)
	return err
}

// EffectiveTenantRetentionDays returns a tenant's effective retention window (override, else global default).
func EffectiveTenantRetentionDays(schema string) int {
	if schema != "" {
		if d, err := TenantRetentionOverride(schema); err == nil && d != nil {
			return *d
		}
	}
	return EffectiveRetentionDays()
}

// PurgeAllowed reports whether a tenant may purge its own audit rows. Default DENY (fail-closed at caller).
func PurgeAllowed(schema string) (bool, error) {
	var allowed bool
	err := db.DB.QueryRow(`SELECT purge_allowed FROM `+grantsTable()+` WHERE tenant_id = $1`, schema).Scan(&allowed)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return allowed, nil
}

// SetPurgeAllowed writes the explicit per-tenant permission row.
func SetPurgeAllowed(schema string, allowed bool, updatedBy string) error {
	_, err := db.DB.Exec(`INSERT INTO `+grantsTable()+` (tenant_id, purge_allowed, updated_at, updated_by)
		VALUES ($1, $2, now(), NULLIF($3,'')::uuid)
		ON CONFLICT (tenant_id) DO UPDATE
		   SET purge_allowed = EXCLUDED.purge_allowed,
		       updated_at = now(),
		       updated_by = EXCLUDED.updated_by`, schema, allowed, updatedBy)
	return err
}

// TenantPermission is one tenant's effective audit-purge permission and retention for the platform console.
type TenantPermission struct {
	Schema                 string `json:"schema"`
	DisplayName            string `json:"display_name"`
	PurgeAllowed           bool   `json:"purge_allowed"`
	RetentionDays          *int   `json:"retention_days"`
	EffectiveRetentionDays int    `json:"effective_retention_days"`
}

// TenantPermissions lists non-deleted tenants with their audit-purge permission and retention override.
func TenantPermissions() ([]TenantPermission, error) {
	global := EffectiveRetentionDays()
	rows, err := db.DB.Query(`SELECT t.schema_name, COALESCE(t.display_name,''), COALESCE(g.purge_allowed, false), s.retention_days
		FROM ` + platformTable("tenants") + ` t
		LEFT JOIN ` + grantsTable() + ` g ON g.tenant_id = t.schema_name
		LEFT JOIN ` + tenantSettingsTable() + ` s ON s.tenant_id = t.schema_name
		WHERE t.status <> 'deleted'
		ORDER BY t.schema_name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]TenantPermission, 0)
	for rows.Next() {
		var p TenantPermission
		var rd sql.NullInt64
		if err := rows.Scan(&p.Schema, &p.DisplayName, &p.PurgeAllowed, &rd); err != nil {
			return nil, err
		}
		if rd.Valid {
			v := int(rd.Int64)
			p.RetentionDays = &v
			p.EffectiveRetentionDays = v
		} else {
			p.EffectiveRetentionDays = global
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func purgeWhere(schema string, from, to time.Time, args *[]any) (string, error) {
	if to.IsZero() {
		return "", errors.New("to is required")
	}
	if !from.IsZero() && !to.After(from) {
		return "", errors.New("to must be after from")
	}
	conds := []string{"occurred_at < $" + itoa(len(*args)+1)}
	*args = append(*args, to.UTC())
	if !from.IsZero() {
		*args = append(*args, from.UTC())
		conds = append(conds, "occurred_at >= $"+itoa(len(*args)))
	}
	if schema != "" {
		*args = append(*args, schema)
		conds = append(conds, "schema_name = $"+itoa(len(*args)))
	}
	return strings.Join(conds, " AND "), nil
}

// ErrPurgeWithinRetention is returned when the requested manual purge range lies completely inside the
// configured minimum retention window.
var ErrPurgeWithinRetention = errors.New("the purge range is inside the retention window")

// ErrPurgeRetentionForever is returned when the effective retention is 0 (permanent retention): manual purge
// is disabled until a positive retention window is configured.
var ErrPurgeRetentionForever = errors.New("audit retention is set to keep forever; manual purge is disabled")

// PurgeRetentionCutoffFor returns the exclusive cutoff before which entries of one schema may be removed,
// or the zero time when retention is not configured (0 = keep forever, manual purge unrestricted).
// schema "" = platform-level rows (uses the global default).
func PurgeRetentionCutoffFor(schema string, now time.Time) time.Time {
	days := EffectiveTenantRetentionDays(schema)
	if days <= 0 {
		return time.Time{}
	}
	return now.UTC().AddDate(0, 0, -days)
}

func resolvePurgeForRetention(retentionDays int, from, to, now time.Time) (effFrom, effTo time.Time, clamped bool, err error) {
	if to.IsZero() {
		return from, to, false, errors.New("to is required")
	}
	if !from.IsZero() && !to.After(from) {
		return from, to, false, errors.New("to must be after from")
	}
	if retentionDays <= 0 {
		return from, to, true, ErrPurgeRetentionForever
	}
	effFrom, effTo = from, to
	cutoff := now.UTC().AddDate(0, 0, -retentionDays)
	if effTo.After(cutoff) {
		effTo = cutoff
		clamped = true
	}
	if effTo.After(effFrom) {
		return effFrom, effTo, clamped, nil
	}
	return from, to, true, ErrPurgeWithinRetention
}

// ResolvePurgeRange clamps a manual purge [from, to) for one schema to its retention window.
func ResolvePurgeRange(schema string, from, to, now time.Time) (effFrom, effTo time.Time, retentionDays int, clamped bool, err error) {
	retentionDays = EffectiveTenantRetentionDays(schema)
	effFrom, effTo, clamped, err = resolvePurgeForRetention(retentionDays, from, to, now)
	return effFrom, effTo, retentionDays, clamped, err
}

func purgeOne(schema string, from, to time.Time, preview bool) (int64, error) {
	from, to, _, _, err := ResolvePurgeRange(schema, from, to, time.Now().UTC())
	if err != nil {
		return 0, err
	}
	var args []any
	cond, err := purgeWhere(schema, from, to, &args)
	if err != nil {
		return 0, err
	}
	if preview {
		var n int64
		err = db.DB.QueryRow(`SELECT count(*) FROM `+table()+` WHERE `+cond, args...).Scan(&n)
		return n, err
	}
	res, err := db.DB.Exec(`DELETE FROM `+table()+` WHERE `+cond, args...)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// purgeTargets lists schemas for an all-tenant purge: platform rows (""), registered tenants, and any schema
// that still has audit rows.
func purgeTargets() ([]string, error) {
	rows, err := db.DB.Query(`SELECT '' AS s UNION SELECT DISTINCT schema_name FROM ` + table() + ` WHERE schema_name <> ''
		UNION SELECT schema_name FROM ` + platformTable("tenants") + ` WHERE status <> 'deleted'
		ORDER BY 1`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func purgeAll(from, to time.Time, preview bool) (int64, error) {
	targets, err := purgeTargets()
	if err != nil {
		return 0, err
	}
	now := time.Now().UTC()
	var total int64
	var lastErr error
	anyOk := false
	for _, schema := range targets {
		days := EffectiveTenantRetentionDays(schema)
		if days <= 0 {
			lastErr = ErrPurgeRetentionForever
			continue
		}
		effFrom, effTo, _, rerr := resolvePurgeForRetention(days, from, to, now)
		if rerr != nil {
			lastErr = rerr
			continue
		}
		anyOk = true
		var args []any
		cond, werr := purgeWhere(schema, effFrom, effTo, &args)
		if werr != nil {
			return 0, werr
		}
		if preview {
			var n int64
			if err := db.DB.QueryRow(`SELECT count(*) FROM `+table()+` WHERE `+cond, args...).Scan(&n); err != nil {
				return 0, err
			}
			total += n
		} else {
			res, err := db.DB.Exec(`DELETE FROM `+table()+` WHERE `+cond, args...)
			if err != nil {
				return 0, err
			}
			n, _ := res.RowsAffected()
			total += n
		}
	}
	if !anyOk && lastErr != nil {
		return 0, lastErr
	}
	return total, nil
}

// PurgePreview counts the audit rows a purge of [from, to) would remove; schema empty = all schemas
// (each schema is clamped to its own effective retention window).
func PurgePreview(schema string, from, to time.Time) (int64, error) {
	if schema == "" {
		return purgeAll(from, to, true)
	}
	return purgeOne(schema, from, to, true)
}

// Purge deletes audit rows in [from, to); schema empty = all schemas. Returns rows removed.
func Purge(schema string, from, to time.Time) (int64, error) {
	if schema == "" {
		return purgeAll(from, to, false)
	}
	return purgeOne(schema, from, to, false)
}

// AllPurgeSummaries returns the effective retention info for an all-tenant preview/response.
func AllPurgeSummaries() ([]TenantPermission, error) { return TenantPermissions() }

// ParsePurgeRange parses optional `from` and required `to` values as YYYY-MM-DD (UTC, `to` inclusive to
// the end of the day) or RFC3339; `to` is clamped to now so a purge cannot delete future rows.
func ParsePurgeRange(fromRaw, toRaw string, now time.Time) (time.Time, time.Time, error) {
	var from time.Time
	if s := strings.TrimSpace(fromRaw); s != "" {
		if t, err := time.Parse("2006-01-02", s); err == nil {
			from = t.UTC()
		} else if t, err := time.Parse(time.RFC3339, s); err == nil {
			from = t.UTC()
		} else {
			return time.Time{}, time.Time{}, errors.New("from must be YYYY-MM-DD or RFC3339")
		}
	}
	toRaw = strings.TrimSpace(toRaw)
	if toRaw == "" {
		return time.Time{}, time.Time{}, errors.New("to is required")
	}
	var to time.Time
	if t, err := time.Parse("2006-01-02", toRaw); err == nil {
		to = t.UTC().Add(24 * time.Hour)
	} else if t, err := time.Parse(time.RFC3339, toRaw); err == nil {
		to = t.UTC()
	} else {
		return time.Time{}, time.Time{}, errors.New("to must be YYYY-MM-DD or RFC3339")
	}
	now = now.UTC()
	if to.After(now) {
		to = now
	}
	if !to.After(from) {
		return time.Time{}, time.Time{}, errors.New("the purge range contains no completed time before now")
	}
	return from, to, nil
}

// PurgeExpired deletes rows older than each schema's effective retention window; 0 disables pruning.
func PurgeExpired(now time.Time) (int64, error) {
	targets, err := purgeTargets()
	if err != nil {
		return 0, err
	}
	var total int64
	usedSchemas := make([]map[string]any, 0)
	for _, schema := range targets {
		days := EffectiveTenantRetentionDays(schema)
		if days <= 0 {
			continue
		}
		cutoff := now.UTC().AddDate(0, 0, -days)
		n, err := purgeOne(schema, time.Time{}, cutoff, false)
		if err != nil {
			return total, err
		}
		if n > 0 {
			total += n
			usedSchemas = append(usedSchemas, map[string]any{"schema": schema, "days": days, "deleted": n})
		}
	}
	if total > 0 {
		_ = Insert(&Entry{
			ActorKind: ActorSystem, Action: "audit.retention_purge", TargetType: "audit",
			TargetID: "all", Status: "ok",
			After: map[string]any{"deleted": total, "schemas": usedSchemas},
		})
	}
	return total, nil
}

// retentionLockKey serializes the hourly retention job across nexus instances (transaction-scoped advisory lock).
const retentionLockKey int64 = 76340302

// StartRetentionWorker prunes audit rows older than the configured retention window hourly.
// Only one nexus instance runs a given tick: a transaction-scoped PostgreSQL advisory lock is tried first;
// instances that do not acquire it skip the tick. The lock is released when the transaction ends or the
// process disconnects, so a crashed holder never blocks the next run.
func StartRetentionWorker(ctx context.Context) {
	go func() {
		ticker := time.NewTicker(time.Hour)
		defer ticker.Stop()
		run := func() {
			if db.DB == nil {
				return
			}
			tx, err := db.DB.BeginTx(ctx, nil)
			if err != nil {
				xlog.Error("[AUDIT] failed to start retention lock transaction: %v", err)
				return
			}
			defer func() { _ = tx.Rollback() }()
			var got bool
			if err := tx.QueryRowContext(ctx, `SELECT pg_try_advisory_xact_lock($1)`, retentionLockKey).Scan(&got); err != nil {
				xlog.Error("[AUDIT] failed to acquire retention lock: %v", err)
				return
			}
			if !got {
				return // another nexus instance owns this tick
			}
			n, err := PurgeExpired(time.Now().UTC())
			if err != nil {
				xlog.Error("[AUDIT] retention pruning failed: %v", err)
			} else if n > 0 {
				xlog.Info("[AUDIT] retention pruned %d audit row(s)", n)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(30 * time.Second):
		}
		run()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				run()
			}
		}
	}()
}

// PurgeForbiddenError is the handler-facing message when a tenant lacks the purge permission.
var PurgeForbiddenError = fmt.Errorf("the platform administrator has not allowed this tenant to purge audit logs")
