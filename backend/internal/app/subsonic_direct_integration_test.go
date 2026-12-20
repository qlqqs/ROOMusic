package app

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// 来源校验失败或目录停用时，直放请求按 Subsonic 的 NotFound 返回，不带原文件的表示头，不泄露路径。
// 各错误的先后顺序由 playback 服务层的用例覆盖。
func TestPostgreSQLSubsonicDirectStreamRejectsUnusableSources(t *testing.T) {
	f := newSubsonicStreamFixture(t)
	content := flacBytes(4096)
	changedSize := int64(len(content) - 1)
	changedTime := playbackModified.Add(time.Second)
	playable := f.track(t, playbackTrackSpec{relative: "ok.flac", content: content}, 3)
	gone := f.track(t, playbackTrackSpec{relative: "gone.flac", content: content, skipFile: true}, 3)
	sizeChanged := f.track(t, playbackTrackSpec{relative: "size.flac", content: content, recordedSize: &changedSize}, 3)
	timeChanged := f.track(t, playbackTrackSpec{relative: "time.flac", content: content, recordedModified: &changedTime}, 3)
	notFLAC := f.track(t, playbackTrackSpec{relative: "not-flac.flac", content: mp4Bytes(4096)}, 3)
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret.flac"), content, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(filepath.Join(outside, "secret.flac"), playbackModified, playbackModified); err != nil {
		t.Fatal(err)
	}
	escaped := f.track(t, playbackTrackSpec{relative: "escape.flac", content: content, skipFile: true}, 3)
	if err := os.Symlink(filepath.Join(outside, "secret.flac"), filepath.Join(f.library.root, "escape.flac")); err != nil {
		t.Skipf("symlinks are not available: %v", err)
	}
	requireRejected := func(t *testing.T, id string) {
		t.Helper()
		for _, endpoint := range []string{"stream", "download"} {
			response := f.get(endpoint, id, "format", "raw")
			requireSubsonicFailure(t, response, http.StatusOK, 70)
			requireNoPathLeak(t, f.integrationTestApplication, response)
			for _, header := range []string{"ETag", "Accept-Ranges", "Content-Range"} {
				if response.Header().Get(header) != "" {
					t.Fatalf("%s 的错误响应带有 %s：%v", endpoint, header, response.Header())
				}
			}
		}
	}
	for name, id := range map[string]string{
		"文件已删除": gone, "链接离开目录": escaped, "大小与扫描不符": sizeChanged, "修改时间与扫描不符": timeChanged, "容器与格式不符": notFLAC,
	} {
		t.Run(name, func(t *testing.T) { requireRejected(t, id) })
	}

	mustExec(t, f.integrationTestApplication, `UPDATE library_roots SET status='disabled' WHERE id=$1::uuid`, f.library.rootID)
	for _, id := range []string{playable, gone} {
		requireRejected(t, id)
	}
	mustExec(t, f.integrationTestApplication, `UPDATE library_roots SET status='active' WHERE id=$1::uuid`, f.library.rootID)
	if response := f.get("download", playable); response.Code != http.StatusOK || response.Body.Len() != len(content) {
		t.Fatalf("目录恢复后直放 HTTP %d，%d 字节", response.Code, response.Body.Len())
	}
}
