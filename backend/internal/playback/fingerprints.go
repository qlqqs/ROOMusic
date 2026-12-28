package playback

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"os"
	"os/exec"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/playback/analysis"
	"github.com/qlqq/roomusic/backend/internal/playback/fingerprint"
)

type FingerprintStatus int

const (
	FingerprintOK FingerprintStatus = iota
	FingerprintPermanent
	FingerprintTransient
)

type TrackFingerprint struct {
	Value           string
	DurationSeconds int
}

type Fingerprints struct {
	database      catalog.Queryer
	store         *catalog.Store
	reservedPaths []string
	runner        *fingerprint.Fingerprinter
	logger        *slog.Logger
}

func NewFingerprints(database catalog.Queryer, reservedPaths []string, runner *fingerprint.Fingerprinter, logger *slog.Logger) *Fingerprints {
	return &Fingerprints{database: database, store: catalog.NewStore(database), reservedPaths: reservedPaths, runner: runner, logger: logger}
}

// Fingerprint 按需计算；缺失或变化的来源下轮可重试，取消与数据库错误中止调用。
func (p *Fingerprints) Fingerprint(ctx context.Context, trackID string) (TrackFingerprint, FingerprintStatus, error) {
	src, err := p.store.LoadFingerprintSource(ctx, trackID, fingerprint.Version)
	if errors.Is(err, sql.ErrNoRows) {
		return TrackFingerprint{}, FingerprintTransient, nil
	}
	if err != nil {
		return TrackFingerprint{}, FingerprintTransient, err
	}
	belowMinimumDuration := src.ExactDurationSeconds >= 0 && src.ExactDurationSeconds < 10
	if src.Cached != nil && (!belowMinimumDuration || src.Cached.FailureCategory == "too_short") {
		if src.Cached.FailureCategory != "" {
			return TrackFingerprint{}, FingerprintPermanent, nil
		}
		return TrackFingerprint{Value: src.Cached.Value, DurationSeconds: src.Cached.DurationSeconds}, FingerprintOK, nil
	}

	if src.ExactDurationSeconds < 0 {
		// 扫描与分析都还没有测出时长，下次读到时长后再计算。
		return TrackFingerprint{}, FingerprintTransient, nil
	}

	file, err := openAnalysisSource(ctx, p.database, p.reservedPaths, src.TrackAnalysisCandidate)
	if err != nil {
		if errors.Is(err, errAnalysisDatabase) {
			return TrackFingerprint{}, FingerprintTransient, err
		}
		return TrackFingerprint{}, FingerprintTransient, ctx.Err()
	}
	defer file.Close()
	var value string
	if belowMinimumDuration {
		err = fingerprint.ErrTooShort
	} else {
		value, err = p.calculate(ctx, file, src.TrackAnalysisCandidate)
	}
	if ctx.Err() != nil {
		return TrackFingerprint{}, FingerprintTransient, ctx.Err()
	}

	status := FingerprintOK
	result := catalog.AcousticFingerprint{Value: value, DurationSeconds: src.DurationSeconds}
	if err != nil {
		// 解码失败与时长不足由文件内容决定，文件不变就不再重算；超时下轮重试。
		category := "decode_failed"
		status = FingerprintPermanent
		var prepare *analysis.Failure
		switch {
		case errors.As(err, &prepare) && (prepare.Category == "source_unavailable" || prepare.Category == "source_changed"):
			return TrackFingerprint{}, FingerprintTransient, nil
		case systemFailure(err):
			p.logger.WarnContext(ctx, "曲目声学指纹计算失败", "event", "playback.fingerprint.failed", "track_id", trackID, "category", "system", "error", err)
			return TrackFingerprint{}, FingerprintTransient, nil
		case errors.Is(err, fingerprint.ErrTooShort):
			category = "too_short"
		case errors.Is(err, context.DeadlineExceeded):
			category = "timeout"
			status = FingerprintTransient
		}
		result = catalog.AcousticFingerprint{FailureCategory: category}
		if category != "too_short" {
			p.logger.WarnContext(ctx, "曲目声学指纹计算失败", "event", "playback.fingerprint.failed", "track_id", trackID, "category", category, "error", err)
		}
	}
	saved, saveErr := p.store.SaveAcousticFingerprint(ctx, src, fingerprint.Version, result, belowMinimumDuration)
	if !saved || saveErr != nil {
		return TrackFingerprint{}, FingerprintTransient, saveErr
	}
	if status != FingerprintOK {
		return TrackFingerprint{}, status, nil
	}
	return TrackFingerprint{Value: result.Value, DurationSeconds: result.DurationSeconds}, status, nil
}

// 子进程没能启动、被系统杀掉或读文件出错，都与文件内容无关，不记成解码失败。
func systemFailure(err error) bool {
	if errors.Is(err, fingerprint.ErrKilled) {
		return true
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return false
	}
	var start *exec.Error
	var path *os.PathError
	var call *os.SyscallError
	return errors.As(err, &start) || errors.As(err, &path) || errors.As(err, &call)
}

func (p *Fingerprints) calculate(ctx context.Context, file *os.File, track catalog.TrackAnalysisCandidate) (string, error) {
	layout, err := analysisDSDLayout(file, track)
	if err != nil {
		return "", err
	}
	if layout == nil {
		if track.SourceKind == "cue_virtual" {
			return p.runner.File(ctx, file, track.CueIndexFrames, track.CueEndFrames)
		}
		return p.runner.File(ctx, file, nil, nil)
	}
	pcm, input, err := newAnalysisDSDStream(ctx, file, *layout, track)
	if err != nil {
		return "", err
	}
	return p.runner.PCM(ctx, pcm, input.SampleRate, input.Channels)
}
