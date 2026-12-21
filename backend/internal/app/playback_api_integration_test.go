package app

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/playback/render/ffmpeg"
)

// playbackModified 带有纳秒残留：文件系统的修改时间有纳秒精度，扫描记录（TIMESTAMPTZ）只到微秒。
var playbackModified = time.Date(2026, 10, 1, 8, 30, 15, 123456789, time.UTC)

// playbackLibrary 是测试专用允许根目录下登记的一个真实音乐目录。
type playbackLibrary struct {
	rootID string
	root   string
}

func createPlaybackLibrary(t *testing.T, application *integrationTestApplication) playbackLibrary {
	t.Helper()
	root, err := filepath.EvalSymlinks(createLibraryDirectory(t, application, "playback-library"))
	if err != nil {
		t.Fatalf("resolve playback library: %v", err)
	}
	rootID := uuid.New()
	mustExec(t, application, `INSERT INTO library_roots(id,path,status,revision) VALUES($1::uuid,$2,'active',1)`, rootID, root)
	return playbackLibrary{rootID: rootID, root: root}
}

// patternBytes 返回以魔数开头、其余是可预测图案的内容，用来核对 Range 切片取到的就是文件的对应字节。
func patternBytes(magic []byte, total int) []byte {
	content := make([]byte, total)
	for index := range content {
		content[index] = byte(index % 251)
	}
	copy(content, magic)
	return content
}

func flacBytes(total int) []byte { return patternBytes([]byte("fLaC"), total) }

// mp4Bytes 返回以 ftyp atom 开头的内容（ALAC 与 AAC 的容器）。
func mp4Bytes(total int) []byte {
	content := patternBytes(nil, total)
	binary.BigEndian.PutUint32(content[0:4], 24)
	copy(content[4:8], "ftyp")
	copy(content[8:12], "M4A ")
	return content
}

type playbackTrackSpec struct {
	relative   string
	content    []byte
	sourceKind string
	codec      string
	// recordedSize 与 recordedModified 为 nil 时取文件的真实大小与 playbackModified，即“扫描后文件没有变化”。
	recordedSize     *int64
	recordedModified *time.Time
	skipFile         bool
	// bitDepth、sampleRate 与 channels 是扫描记录的音频参数，0 表示扫描没有取得（NULL）；派生核对用它们。
	bitDepth, sampleRate, channels int
	// fingerprint 是扫描记录的内容指纹，空则用“fingerprint-<曲目 ID>”（不是真实指纹，只适合不重算指纹的测试）；
	// noFingerprint 为真时写 NULL，表示扫描没有取得指纹。
	fingerprint   string
	noFingerprint bool
}

// optionalInt 把 0 写成 NULL。
func optionalInt(value int) any {
	if value == 0 {
		return nil
	}
	return value
}

// addTrack 把文件写进目录并登记与之一致的 present 曲目（可用 spec 制造与扫描记录不符的情形），返回曲目 ID。
func (library playbackLibrary) addTrack(t *testing.T, application *integrationTestApplication, spec playbackTrackSpec) string {
	t.Helper()
	if spec.sourceKind == "" {
		spec.sourceKind, spec.codec = "flac_vorbis_comment", "flac"
	}
	if !spec.skipFile {
		path := filepath.Join(library.root, filepath.FromSlash(spec.relative))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("create track directory: %v", err)
		}
		if err := os.WriteFile(path, spec.content, 0o644); err != nil {
			t.Fatalf("write track file: %v", err)
		}
		if err := os.Chtimes(path, playbackModified, playbackModified); err != nil {
			t.Fatalf("set track modification time: %v", err)
		}
	}
	size := int64(len(spec.content))
	if spec.recordedSize != nil {
		size = *spec.recordedSize
	}
	modified := playbackModified
	if spec.recordedModified != nil {
		modified = *spec.recordedModified
	}
	groupID, releaseID, mediumID, trackID := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	var fingerprint any = "fingerprint-" + trackID
	switch {
	case spec.noFingerprint:
		fingerprint = nil
	case spec.fingerprint != "":
		fingerprint = spec.fingerprint
	}
	mustExec(t, application, `INSERT INTO release_groups(id) VALUES($1::uuid)`, groupID)
	mustExec(t, application, `INSERT INTO releases(id,group_id,title,artist,source_root_id,relative_directory,candidate_anchor,candidate_kind)
		VALUES($1::uuid,$2::uuid,'专辑','艺术家',$3::uuid,$4,$5,'ordinary_directory')`, releaseID, groupID, library.rootID, "dir-"+trackID, library.rootID+":v2:"+trackID)
	mustExec(t, application, `INSERT INTO media(id,release_id,position,title) VALUES($1::uuid,$2::uuid,1,'Medium')`, mediumID, releaseID)
	mustExec(t, application, `INSERT INTO tracks(id,medium_id,position,title,artist,disc_number,source_root_id,relative_path,source_status,observed_at,
			source_kind,codec,source_size,source_modified_at,content_fingerprint,bit_depth,sample_rate,channels)
		VALUES($1::uuid,$2::uuid,1,'曲目','艺术家',1,$3::uuid,$4,'present',NOW(),$5,$6,$7,$8,$9,$10,$11,$12)`,
		trackID, mediumID, library.rootID, spec.relative, spec.sourceKind, spec.codec, size, modified.UTC().Truncate(time.Microsecond), fingerprint,
		optionalInt(spec.bitDepth), optionalInt(spec.sampleRate), optionalInt(spec.channels))
	refreshFixtureLayers(t, application, releaseID)
	return trackID
}

func requireNoPathLeak(t *testing.T, application *integrationTestApplication, response *httptest.ResponseRecorder) {
	t.Helper()
	body := response.Body.String()
	for _, secret := range []string{application.allowedRoot, os.TempDir(), "playback-library"} {
		if strings.Contains(body, secret) {
			t.Fatalf("response leaks %q: %s", secret, body)
		}
	}
}

// 格式表要求登录；撤销会话或停用成员后，新的请求同样是 401。
func TestPostgreSQLPlaybackFormatsRequireLogin(t *testing.T) {
	application := newIntegrationTestApplication(t)
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		if response := application.request(t, method, "/api/v1/playback/formats", nil, nil, nil); response.Code != http.StatusUnauthorized {
			t.Fatalf("anonymous %s formats = HTTP %d, want 401", method, response.Code)
		}
	}
	for _, testCase := range []struct{ name, query string }{
		{"session revoked", `UPDATE sessions SET revoked_at=NOW() WHERE user_id=$1::uuid`},
		{"member disabled", `UPDATE users SET disabled_at=NOW() WHERE id=$1::uuid`},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			user := application.createUser(t, "user")
			mustExec(t, application, testCase.query, user.id)
			requireAPIError(t, application.request(t, http.MethodGet, "/api/v1/playback/formats", nil, &user, nil), http.StatusUnauthorized, "unauthorized")
		})
	}
}

// withTestRenderer 为格式合同和样本装配通过自检的真实 ffmpeg。
func withTestRenderer(t *testing.T) Option {
	t.Helper()
	tool, err := ffmpeg.Open(context.Background(), requireTestFFmpeg(t))
	if err != nil {
		t.Fatalf("打开测试渲染器失败：%v", err)
	}
	return WithRenderer(tool)
}

func TestPostgreSQLPlaybackFormatsIncludeRenderableFormats(t *testing.T) {
	application := newIntegrationTestApplication(t, withTestRenderer(t))
	user := application.createUser(t, "user")
	response := application.request(t, http.MethodGet, "/api/v1/playback/formats", nil, &user, nil)
	if response.Code != http.StatusOK || response.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("formats: HTTP %d, Cache-Control %q", response.Code, response.Header().Get("Cache-Control"))
	}
	var decoded struct {
		Items []struct {
			SourceKind string `json:"source_kind"`
			Codec      string `json:"codec"`
			Delivery   string `json:"delivery"`
		} `json:"items"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &decoded); err != nil {
		t.Fatalf("解码格式表失败：%v", err)
	}
	var got []string
	for _, item := range decoded.Items {
		got = append(got, item.SourceKind+"/"+item.Codec+" "+item.Delivery)
	}
	want := []string{
		"flac_vorbis_comment/flac original",
		"mp3_id3v2/mp3 original",
		"wav_info/pcm original",
		"m4a/aac original",
		"ogg_vorbis_comment/vorbis original",
		"opus_tags/opus original",
		"m4a/alac derived",
		"ape_apev2/ape derived",
		"wavpack_apev2/wavpack derived",
		"wavpack_apev2/wavpack_hybrid derived",
		"aiff_id3/aiff derived",
		"wav_info/ieee_float derived",
		"wav_info/wav_extensible derived",
		"dsf_id3/dsf derived",
		"dff_diin/dff derived",
		// CUE 虚拟轨按父文件编码经渲染流截取，全部属于服务端处理后的交付。
		"cue_virtual/flac derived",
		"cue_virtual/mp3 derived",
		"cue_virtual/pcm derived",
		"cue_virtual/aac derived",
		"cue_virtual/vorbis derived",
		"cue_virtual/opus derived",
		"cue_virtual/alac derived",
		"cue_virtual/ape derived",
		"cue_virtual/wavpack derived",
		"cue_virtual/wavpack_hybrid derived",
		"cue_virtual/aiff derived",
		"cue_virtual/ieee_float derived",
		"cue_virtual/wav_extensible derived",
		"cue_virtual/dsf derived",
		"cue_virtual/dff derived",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("formats =\n%s\n期望\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestPostgreSQLPlaybackFormatsAreEmptyWithoutRenderer(t *testing.T) {
	application := newIntegrationTestApplication(t)
	user := application.createUser(t, "user")
	response := application.request(t, http.MethodGet, "/api/v1/playback/formats", nil, &user, nil)
	if response.Code != http.StatusOK || response.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("formats: HTTP %d, Cache-Control %q", response.Code, response.Header().Get("Cache-Control"))
	}
	var decoded struct {
		Items []struct {
			SourceKind string  `json:"source_kind"`
			Codec      string  `json:"codec"`
			Delivery   string  `json:"delivery"`
			MIMEType   string  `json:"mime_type"`
			Codecs     *string `json:"codecs"`
		} `json:"items"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &decoded); err != nil {
		t.Fatalf("decode formats: %v", err)
	}
	var got []string
	for _, item := range decoded.Items {
		codecs := "null"
		if item.Codecs != nil {
			codecs = *item.Codecs
		}
		got = append(got, item.SourceKind+"/"+item.Codec+" "+item.Delivery+" "+item.MIMEType+" "+codecs)
	}
	// 未装配渲染器时不发布可渲染格式。
	var want []string
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("formats =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestPostgreSQLPlaybackRoutesRejectOtherMethods(t *testing.T) {
	application := newIntegrationTestApplication(t)
	user := application.createUser(t, "user")
	response := application.request(t, http.MethodPost, "/api/v1/playback/formats", map[string]any{}, &user, nil)
	requireAPIError(t, response, http.StatusMethodNotAllowed, "method_not_allowed")
	if allow := response.Header().Get("Allow"); allow != "GET, HEAD" {
		t.Fatalf("POST formats: Allow = %q, want GET, HEAD", allow)
	}
}
