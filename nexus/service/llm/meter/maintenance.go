package meter

import (
	"context"
	"time"

	"flame/nexus/shared/db"
	"flame/nexus/shared/repository/llmusage"
	"flame/tools/xlog"
)

// StartMaintenance starts the hourly LLM usage housekeeping: aggregate yesterday's raw records into
// platform.llm_usage_daily, then purge raw records older than the retention window read from
// platform.llm_usage_settings (falling back to config.llm.usage_retention_days / 90). Both steps are
// idempotent (safe with several nexus instances).
func StartMaintenance(ctx context.Context, fallbackRetentionDays int) {
	if fallbackRetentionDays <= 0 {
		fallbackRetentionDays = 90
	}
	go func() {
		ticker := time.NewTicker(time.Hour)
		defer ticker.Stop()
		run := func() {
			if db.DB == nil {
				return
			}
			now := time.Now().UTC()
			yesterday := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC).AddDate(0, 0, -1)
			if err := llmusage.RollupDay(yesterday); err != nil {
				xlog.Error("[LLM_METER] daily rollup failed for %s: %v", yesterday.Format("2006-01-02"), err)
			}
			retentionDays := llmusage.EffectiveRetentionDays(fallbackRetentionDays)
			cutoff := now.AddDate(0, 0, -retentionDays)
			res, err := llmusage.Purge(ctx, "", time.Time{}, cutoff, false, now)
			if err != nil {
				xlog.Error("[LLM_METER] pruning raw usage records failed: %v", err)
			} else if res.DeletedRecords > 0 {
				xlog.Info("[LLM_METER] pruned %d raw usage record(s) older than %s", res.DeletedRecords, cutoff.Format("2006-01-02"))
			}
		}
		// First run shortly after start (wait for the database reconnect loop to settle).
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
