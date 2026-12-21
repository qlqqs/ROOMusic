package playback

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

func requireRenderFailure(t *testing.T, fixture *playbackFixture, service *Service, trackID, want string) {
	t.Helper()
	source, err := service.OpenForRender(context.Background(), trackID)
	if source != nil {
		source.File.Close()
	}
	var failure *RenderError
	if !errors.As(err, &failure) || failure.FailureReason() != want {
		t.Fatalf("OpenForRender error = %v, want %s", err, want)
	}
	if strings.Contains(err.Error(), fixture.allowedRoot) {
		t.Fatalf("render error leaks the path: %v", err)
	}
}

// 播放区与管家核对来源共用的入口：曲目 → 目录启用 → 格式可渲染 → 安全打开 → 与扫描记录一致，
// 每一步给出稳定的失败分类，目录停用先于格式与文件检查。
func TestPostgreSQLOpenForRenderReportsFailuresInTheDocumentedOrder(t *testing.T) {
	fixture := newPlaybackFixture(t)
	service := NewService(fixture.database, nil, WithRenderDecoders(cueTestDecoders{}))
	content := flacContent(8192)
	size := int64(len(content))
	modified := scanTime
	later := scanTime.Add(time.Second)
	smaller := size - 1
	flac := func(relative string, size *int64, modified *time.Time) string {
		return fixture.insertTrack(t, trackSpec{relativePath: relative, codec: textPointer("flac"), size: size, modifiedAt: modified})
	}

	writeSource(t, fixture.musicRoot, "present.flac", content, scanTime)
	writeSource(t, fixture.musicRoot, "wav-disguised-as-flac.flac", append([]byte("RIFF\x00\x00\x00\x00WAVE"), make([]byte, 8180)...), scanTime)
	outside := realTempDir(t)
	writeSource(t, outside, "secret.flac", content, scanTime)
	if err := os.Symlink(filepath.Join(outside, "secret.flac"), filepath.Join(fixture.musicRoot, "escape.flac")); err != nil {
		t.Skipf("symlinks are not available: %v", err)
	}
	playable := flac("present.flac", &size, &modified)
	missing := fixture.insertTrack(t, trackSpec{relativePath: "missing.flac", codec: textPointer("flac"), status: "missing"})
	alac := fixture.insertTrack(t, trackSpec{relativePath: "alac.m4a", sourceKind: "m4a", codec: textPointer("alac"), size: &size, modifiedAt: &modified})
	cue := fixture.insertTrack(t, trackSpec{relativePath: "album.cue#track-1", sourceKind: "cue_virtual", codec: textPointer("flac")})
	gone := flac("gone.flac", &size, &modified)

	for _, tc := range []struct {
		name, trackID, want string
	}{
		{"unknown track", uuid.New(), "not_found"},
		{"missing track", missing, "not_found"},
		{"no decoder for the format", alac, "unsupported_format"},
		{"no codec recorded", fixture.insertTrack(t, trackSpec{relativePath: "no-codec.flac"}), "unsupported_format"},
		{"file is gone", gone, "source_unavailable"},
		{"link leaves the root", flac("escape.flac", &size, &modified), "source_unavailable"},
		{"size differs from the scan", flac("present.flac", &smaller, &modified), "source_changed"},
		{"modification time differs from the scan", flac("present.flac", &size, &later), "source_changed"},
		{"container differs from the format", flac("wav-disguised-as-flac.flac", &size, &modified), "source_changed"},
	} {
		t.Run(tc.name, func(t *testing.T) { requireRenderFailure(t, fixture, service, tc.trackID, tc.want) })
	}

	fixture.exec(t, `UPDATE library_roots SET status='disabled' WHERE id=$1::uuid`, fixture.rootID)
	for _, trackID := range []string{playable, alac, cue, gone} {
		requireRenderFailure(t, fixture, service, trackID, "root_disabled")
	}
	requireRenderFailure(t, fixture, service, missing, "not_found")

	fixture.exec(t, `UPDATE library_roots SET status='active' WHERE id=$1::uuid`, fixture.rootID)
	source, err := service.OpenForRender(context.Background(), playable)
	if err != nil {
		t.Fatalf("OpenForRender after the root was restored: %v", err)
	}
	source.File.Close()
}
