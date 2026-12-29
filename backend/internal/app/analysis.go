package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/platform/config"
	"github.com/qlqq/roomusic/backend/internal/playback/analysis"
	"github.com/qlqq/roomusic/backend/internal/similar"
	"github.com/qlqq/roomusic/backend/internal/zones"
)

// OpenAnalysis 定位 ffmpeg 并自检后台分析链路；不可用时只记录原因并保持应用可启动。
func OpenAnalysis(ctx context.Context, settings config.Server, logger *slog.Logger) (*analysis.Analyzer, error) {
	if !settings.AudioAnalysis {
		logger.Info("playback analysis unavailable", "event", "playback.analysis.unavailable", "reason", "disabled")
		return nil, nil
	}
	analyzer, err := analysis.Open(ctx, settings.FFmpegPath)
	var unavailable *analysis.UnavailableError
	if errors.As(err, &unavailable) {
		logger.Warn("playback analysis unavailable", "event", "playback.analysis.unavailable", "reason", unavailable.Reason)
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("open audio analyzer: %w", err)
	}
	logger.Info("playback analysis ready", "event", "playback.analysis.ready", "ffmpeg_version", analyzer.FFmpegVersion())
	return analyzer, nil
}

func openSonicAnalysis(ctx context.Context, settings config.Server, hasDatabase bool, analyzer *analysis.Analyzer, logger *slog.Logger) *analysis.SonicAnalyzer {
	const event = "playback.sonic.unavailable"
	if !settings.SonicAnalysis {
		logger.InfoContext(ctx, "声音向量分析已关闭", "event", event, "reason", "disabled")
		return nil
	}
	if analyzer == nil || !hasDatabase {
		logger.InfoContext(ctx, "音频分析工作者不可用", "event", event, "reason", "worker_unavailable")
		return nil
	}
	runner, err := analyzer.OpenSonic(ctx, settings.EmbedPath)
	if err != nil {
		reason := "selftest_failed"
		var failure *analysis.Failure
		if errors.As(err, &failure) {
			reason = failure.Category
		}
		logger.WarnContext(ctx, "声音向量自检失败", "event", event, "reason", reason)
		return nil
	}
	return runner
}

type zoneAutoplay struct {
	service *similar.Service
	store   *catalog.Store
}

func (a zoneAutoplay) tracks(ctx context.Context, recent []zones.WeightedTrack, exclude []string, count int) ([]string, error) {
	tracks := make([]similar.WeightedTrack, len(recent))
	for i, track := range recent {
		tracks[i] = similar.WeightedTrack(track)
	}
	ids, err := a.service.WeightedTracks(ctx, tracks, exclude, count)
	if errors.Is(err, similar.ErrPending) || errors.Is(err, similar.ErrUnavailable) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	// 声音索引在后台刷新，结果里可能有刚移除的曲目，而播放区入队遇到不存在的曲目会整批拒绝。
	summaries, err := a.store.LoadTrackSummaries(ctx, ids)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(ids, func(id string) bool { return !summaries[id].Present }), nil
}
