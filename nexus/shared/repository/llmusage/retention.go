package llmusage

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"time"

	"flame/nexus/shared/db"
)

// ErrPurgeRangeEmpty means the requested range contains no complete day before the current UTC month
// (the month-start clamp is the quota-safety boundary).
var ErrPurgeRangeEmpty = errors.New("no complete days before the current UTC month can be purged in this range")

// Settings is the single-row platform.llm_usage_settings record.
type Settings struct {
	RawRetentionDays int
	UpdatedBy        string
	UpdatedAt        time.Time
}

// GetSettings returns nil, nil when no row has been saved yet.
func GetSettings() (*Settings, error) {
	var s Settings
	var by sql.NullString
	err := db.DB.QueryRow(`SELECT raw_retention_days, COALESCE(updated_by::text,''), updated_at FROM `+table("llm_usage_settings")+` WHERE id = 1`).
		Scan(&s.RawRetentionDays, &by, &s.UpdatedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	s.UpdatedBy = by.String
	return &s, nil
}

// SetSettings saves the raw-ledger retention window (days >= 1).
func SetSettings(days int, updatedBy string) error {
	_, err := db.DB.Exec(`INSERT INTO `+table("llm_usage_settings")+` (id, raw_retention_days, updated_at, updated_by)
		VALUES (1, $1, now(), NULLIF($2,'')::uuid)
		ON CONFLICT (id) DO UPDATE
		   SET raw_retention_days = EXCLUDED.raw_retention_days,
		       updated_at = now(),
		       updated_by = EXCLUDED.updated_by`, days, updatedBy)
	return err
}

// EffectiveRetentionDays returns the configured retention or the fallback (90 when both are unset/invalid).
func EffectiveRetentionDays(fallback int) int {
	s, err := GetSettings()
	if err == nil && s != nil && s.RawRetentionDays >= 1 {
		return s.RawRetentionDays
	}
	if fallback >= 1 {
		return fallback
	}
	return 90
}

// PurgeAllowed reports whether a tenant may purge its own usage records. The default is allowed:
// only an explicit false row revokes it. A read error is returned (fail-closed at the caller).
func PurgeAllowed(schema string) (bool, error) {
	var allowed bool
	err := db.DB.QueryRow(`SELECT purge_allowed FROM `+table("llm_usage_tenant_grants")+` WHERE tenant_id = $1`, schema).Scan(&allowed)
	if err == sql.ErrNoRows {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	return allowed, nil
}

// SetPurgeAllowed writes the explicit per-tenant permission row (true restores the default).
func SetPurgeAllowed(schema string, allowed bool, updatedBy string) error {
	_, err := db.DB.Exec(`INSERT INTO `+table("llm_usage_tenant_grants")+` (tenant_id, purge_allowed, updated_at, updated_by)
		VALUES ($1, $2, now(), NULLIF($3,'')::uuid)
		ON CONFLICT (tenant_id) DO UPDATE
		   SET purge_allowed = EXCLUDED.purge_allowed,
		       updated_at = now(),
		       updated_by = EXCLUDED.updated_by`, schema, allowed, updatedBy)
	return err
}

// PurgeAllowedMap returns the explicit grant rows (schema -> bool); tenants without a row are allowed.
func PurgeAllowedMap() (map[string]bool, error) {
	rows, err := db.DB.Query(`SELECT tenant_id, purge_allowed FROM ` + table("llm_usage_tenant_grants"))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var s string
		var a bool
		if err := rows.Scan(&s, &a); err != nil {
			return nil, err
		}
		out[s] = a
	}
	return out, rows.Err()
}

// MonthStartUTC is the purge safety boundary: raw rows in the current UTC month are never deleted,
// because the monthly token quota counters are rebuilt from llm_usage_records on a Redis miss.
func MonthStartUTC(now time.Time) time.Time {
	now = now.UTC()
	return time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
}

// clampRange normalises and clamps [from, to) to complete days before the current UTC month.
// from may be the zero time (unbounded start). to is exclusive.
func clampRange(from, to time.Time, now time.Time) (time.Time, time.Time, error) {
	limit := MonthStartUTC(now)
	if to.IsZero() {
		to = limit
	} else {
		to = to.UTC()
		if to.After(limit) {
			to = limit
		}
	}
	if !from.IsZero() {
		from = from.UTC()
		if !to.After(from) {
			return from, to, ErrPurgeRangeEmpty
		}
	}
	if !to.After(time.Date(1970, 1, 1, 0, 0, 0, 0, time.UTC)) {
		return from, to, ErrPurgeRangeEmpty
	}
	return from, to, nil
}

// PurgePreview counts what a purge of [from, to) would remove (raw rows and daily rollup rows),
// after the month-start clamp. from may be zero (unbounded).
func PurgePreview(schema string, from, to time.Time, now time.Time) (rawRows, dailyRows int64, days int, effectiveTo time.Time, err error) {
	from, to, err = clampRange(from, to, now)
	if err != nil {
		return 0, 0, 0, to, err
	}
	args := []any{}
	cond := ""
	if schema != "" {
		args = append(args, schema)
		cond = " AND schema_name = $" + itoa(len(args))
	}
	if !from.IsZero() {
		args = append(args, from)
		cond += " AND created_at >= $" + itoa(len(args))
	}
	args = append(args, to)
	cond += " AND created_at < $" + itoa(len(args))
	if err := db.DB.QueryRow(`SELECT count(*) FROM `+table("llm_usage_records")+` WHERE true`+cond, args...).Scan(&rawRows); err != nil {
		return 0, 0, 0, to, err
	}
	dargs := []any{to.UTC().Format("2006-01-02")}
	dcond := " AND day < $" + itoa(len(dargs)) + "::date"
	if schema != "" {
		dargs = append(dargs, schema)
		dcond = " AND schema_name = $" + itoa(len(dargs)) + dcond
	}
	if !from.IsZero() {
		dargs = append(dargs, from.UTC().Format("2006-01-02"))
		dcond = " AND day >= $" + itoa(len(dargs)) + "::date" + dcond
	}
	if err := db.DB.QueryRow(`SELECT count(*) FROM `+table("llm_usage_daily")+` WHERE true`+dcond, dargs...).Scan(&dailyRows); err != nil {
		return 0, 0, 0, to, err
	}
	// number of days affected: union of raw days and (when counted) daily days
	dayArgs := []any{}
	dayCond := ""
	if schema != "" {
		dayArgs = append(dayArgs, schema)
		dayCond = " AND schema_name = $" + itoa(len(dayArgs))
	}
	if !from.IsZero() {
		dayArgs = append(dayArgs, from)
		dayCond += " AND created_at >= $" + itoa(len(dayArgs))
	}
	dayArgs = append(dayArgs, to)
	dayCond += " AND created_at < $" + itoa(len(dayArgs))
	rows, qerr := db.DB.Query(`SELECT DISTINCT to_char((created_at AT TIME ZONE 'UTC')::date, 'YYYY-MM-DD')
		FROM `+table("llm_usage_records")+` WHERE true`+dayCond, dayArgs...)
	if qerr != nil {
		return 0, 0, 0, to, qerr
	}
	seen := map[string]struct{}{}
	for rows.Next() {
		var d string
		if serr := rows.Scan(&d); serr != nil {
			rows.Close()
			return 0, 0, 0, to, serr
		}
		seen[d] = struct{}{}
	}
	rows.Close()
	if dailyRows > 0 {
		drows, derr := db.DB.Query(`SELECT DISTINCT to_char(day, 'YYYY-MM-DD') FROM `+table("llm_usage_daily")+` WHERE true`+dcond, dargs...)
		if derr == nil {
			for drows.Next() {
				var d string
				if serr := drows.Scan(&d); serr == nil {
					seen[d] = struct{}{}
				}
			}
			drows.Close()
		}
	}
	return rawRows, dailyRows, len(seen), to, nil
}

// PurgeResult is the outcome of one purge call.
type PurgeResult struct {
	Days           int
	DeletedRecords int64
	DeletedDaily   int64
	EffectiveTo    time.Time
}

func itoa(i int) string { return strconv.Itoa(i) }

const purgeBatchSize = 10000

// Purge rolls up every affected UTC day, deletes the raw rows of that day (for the tenant when schema
// is set, otherwise all tenants) in bounded batches, and optionally deletes the matching daily
// rollup rows. Only dates before the current UTC month are touched (clamped to the month start).
func Purge(ctx context.Context, schema string, from, to time.Time, includeDaily bool, now time.Time) (PurgeResult, error) {
	res := PurgeResult{}
	from, to, err := clampRange(from, to, now)
	if err != nil {
		return res, err
	}
	res.EffectiveTo = to

	// Collect affected UTC days: raw rows for the scope + (if includeDaily) daily rollup days.
	daySet := map[string]time.Time{}
	collect := func(query string, args ...any) error {
		rows, qerr := db.DB.QueryContext(ctx, query, args...)
		if qerr != nil {
			return qerr
		}
		defer rows.Close()
		for rows.Next() {
			var ds string
			if serr := rows.Scan(&ds); serr != nil {
				return serr
			}
			if t, perr := time.ParseInLocation("2006-01-02", ds, time.UTC); perr == nil {
				daySet[ds] = t
			} else {
				return perr
			}
		}
		return rows.Err()
	}
	{
		args := []any{}
		cond := ""
		if schema != "" {
			args = append(args, schema)
			cond += " AND schema_name = $" + itoa(len(args))
		}
		if !from.IsZero() {
			args = append(args, from)
			cond += " AND created_at >= $" + itoa(len(args))
		}
		args = append(args, to)
		cond += " AND created_at < $" + itoa(len(args))
		if err := collect(`SELECT DISTINCT to_char((created_at AT TIME ZONE 'UTC')::date, 'YYYY-MM-DD') FROM `+table("llm_usage_records")+` WHERE true`+cond, args...); err != nil {
			return res, err
		}
	}
	if includeDaily {
		dargs := []any{to.UTC().Format("2006-01-02")}
		dcond := " AND day < $" + itoa(len(dargs)) + "::date"
		if schema != "" {
			dargs = append(dargs, schema)
			dcond = " AND schema_name = $" + itoa(len(dargs)) + dcond
		}
		if !from.IsZero() {
			dargs = append(dargs, from.UTC().Format("2006-01-02"))
			dcond = " AND day >= $" + itoa(len(dargs)) + "::date" + dcond
		}
		if err := collect(`SELECT DISTINCT to_char(day, 'YYYY-MM-DD') FROM `+table("llm_usage_daily")+` WHERE true`+dcond, dargs...); err != nil {
			return res, err
		}
	}

	res.Days = len(daySet)
	for _, day := range daySet {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		dayStart := time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, time.UTC)
		dayEnd := dayStart.AddDate(0, 0, 1)
		// Roll up first so the raw rows are captured before deletion (preserves existing rollups).
		if err := RollupDay(dayStart); err != nil {
			return res, err
		}
		for {
			args := []any{dayStart, dayEnd}
			cond := "created_at >= $1 AND created_at < $2"
			if schema != "" {
				args = append(args, schema)
				cond += " AND schema_name = $" + itoa(len(args))
			}
			args = append(args, purgeBatchSize)
			limitArg := "$" + itoa(len(args))
			tag, derr := db.DB.ExecContext(ctx, `DELETE FROM `+table("llm_usage_records")+`
				WHERE ctid IN (
				  SELECT ctid FROM `+table("llm_usage_records")+`
				   WHERE `+cond+` LIMIT `+limitArg+`)`, args...)
			if derr != nil {
				return res, derr
			}
			n, _ := tag.RowsAffected()
			res.DeletedRecords += n
			if n < purgeBatchSize {
				break
			}
		}
		if includeDaily {
			dargs := []any{day.UTC().Format("2006-01-02")}
			dcond := "day = $" + itoa(len(dargs)) + "::date"
			if schema != "" {
				dargs = append(dargs, schema)
				dcond += " AND schema_name = $" + itoa(len(dargs))
			}
			tag, derr := db.DB.ExecContext(ctx, `DELETE FROM `+table("llm_usage_daily")+` WHERE `+dcond, dargs...)
			if derr != nil {
				return res, derr
			}
			n, _ := tag.RowsAffected()
			res.DeletedDaily += n
		}
	}
	return res, nil
}
