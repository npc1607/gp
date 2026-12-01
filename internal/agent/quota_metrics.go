package agent

import (
	"context"
	"encoding/json"
	"log/slog"
	"time"

	"gp/internal/ai"
	"gp/internal/core/storage"
)

// RecordQuotaSnapshot 将已抓取的账号/厂商配额快照持久化到 quota_snapshots 表并输出结构化调试日志。
func (a *AgentInstance) RecordQuotaSnapshot(ctx context.Context, trigger string, turnIndex int, snap *ai.QuotaSnapshot) *storage.QuotaMetric {
	if a == nil || snap == nil {
		return nil
	}
	a.mu.RLock()
	store := a.store
	sessID := a.sessionIDLocked()
	modelName := a.modelName
	prov := a.provider
	a.mu.RUnlock()

	provName := snap.Provider
	if provName == "" && prov != nil {
		provName = prov.Name()
	}
	return RecordQuotaSnapshotToStore(ctx, store, provName, modelName, trigger, sessID, turnIndex, snap)
}

// RecordQuotaSnapshotToStore 将 QuotaSnapshot 转换为通用 QuotaMetric 写入 QuotaMetricStore，并记录 [quota_metrics] 结构化日志。
func RecordQuotaSnapshotToStore(
	ctx context.Context,
	store storage.Storage,
	provider, model, trigger, sessionID string,
	turnIndex int,
	snap *ai.QuotaSnapshot,
) *storage.QuotaMetric {
	if snap == nil {
		return nil
	}
	if provider == "" {
		provider = snap.Provider
	}
	if provider == "" {
		return nil
	}

	bucketsJSON := "[]"
	if len(snap.Buckets) > 0 {
		if raw, err := json.Marshal(snap.Buckets); err == nil {
			bucketsJSON = string(raw)
		}
	}

	now := time.Now()
	fetchedAt := snap.FetchedAt
	if fetchedAt.IsZero() {
		fetchedAt = now
	}

	metric := &storage.QuotaMetric{
		Provider:    provider,
		Model:       model,
		Trigger:     trigger,
		SessionID:   sessionID,
		TurnIndex:   turnIndex,
		Source:      snap.Source,
		Label:       snap.Label,
		Unit:        snap.Unit,
		Used:        snap.Used,
		Total:       snap.Total,
		Remaining:   snap.Remaining,
		Unlimited:   snap.Unlimited,
		BucketsJSON: bucketsJSON,
		FetchedAt:   fetchedAt,
		CreatedAt:   now,
	}

	if quotaStore, ok := store.(storage.QuotaMetricStore); ok {
		recCtx := ctx
		if recCtx == nil {
			recCtx = context.Background()
		}
		_ = quotaStore.RecordQuotaMetric(recCtx, metric)
	}

	slog.Info("[quota_metrics]",
		"provider", metric.Provider,
		"model", metric.Model,
		"trigger", metric.Trigger,
		"session_id", metric.SessionID,
		"turn_index", metric.TurnIndex,
		"source", metric.Source,
		"label", metric.Label,
		"unit", metric.Unit,
		"used", metric.Used,
		"total", metric.Total,
		"remaining", metric.Remaining,
		"unlimited", metric.Unlimited,
		"delta_used", metric.DeltaUsed,
		"bucket_count", len(snap.Buckets),
		"fetched_at", metric.FetchedAt.Format(time.RFC3339),
	)

	return metric
}
