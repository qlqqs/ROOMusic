package app

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/draw"
	_ "image/jpeg"
	"image/png"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/library"
	libraryapi "github.com/qlqq/roomusic/backend/internal/library/httpapi"
	"github.com/qlqq/roomusic/backend/internal/library/parser/parsertest"
	"github.com/qlqq/roomusic/backend/internal/platform/httpserver"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/steward/provider"
	"github.com/qlqq/roomusic/backend/internal/steward/runtime"
	"github.com/qlqq/roomusic/backend/internal/steward/tool"
)

const (
	coverViewFolder   = "封面.png"
	coverViewEmbedded = "曲目.flac"
	coverViewWidth    = 2048
	coverViewHeight   = 1024
)

type coverViewFixture struct {
	*c3AppFixture
	rootID    string
	root      string
	originals map[string][]byte
}

func newCoverViewFixture(t *testing.T) *coverViewFixture {
	t.Helper()
	app := newC3AppFixture(t)
	base, err := filepath.Abs(filepath.Join("..", "..", "..", "temp"))
	if err != nil {
		t.Fatal(err)
	}
	dir, err := os.MkdirTemp(base, "cover-view-test-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(dir); err != nil {
			t.Error(err)
		}
	})
	f := &coverViewFixture{c3AppFixture: app, rootID: uuid.New(), root: filepath.Join(dir, "music")}
	if err := os.MkdirAll(filepath.Join(f.root, "excluded"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.ExecContext(t.Context(), `INSERT INTO library_roots(id,path,status,revision) VALUES($1,$2,'active',1)`, f.rootID, f.root); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.ExecContext(t.Context(), `INSERT INTO library_root_exclusions(root_id,relative_path) VALUES($1,'excluded')`, f.rootID); err != nil {
		t.Fatal(err)
	}

	f.originals = map[string][]byte{
		coverViewFolder:   coverViewPNG(t, image.Rect(512, 256, 1536, 768), color.NRGBA{R: 255, A: 255}),
		coverViewEmbedded: coverViewPNG(t, image.Rect(0, 0, coverViewWidth, coverViewHeight), color.NRGBA{B: 255, A: 255}),
	}
	folder := f.originals[coverViewFolder]
	truncated := folder[:len(folder)/2]
	if _, err := png.DecodeConfig(bytes.NewReader(truncated)); err != nil {
		t.Fatalf("损坏图片夹具应保留可读的图片头：%v", err)
	}
	picture := parsertest.FLACPicture(3, "image/png", coverViewWidth, coverViewHeight, f.originals[coverViewEmbedded])
	for name, data := range map[string][]byte{
		coverViewFolder:       folder,
		coverViewEmbedded:     parsertest.FLACWithPictures(picture),
		"plain.flac":          parsertest.FLACWithPictures(),
		"broken.png":          truncated,
		"excluded/hidden.png": folder,
		"../outside.png":      folder,
	} {
		if err := os.WriteFile(filepath.Join(f.root, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("../outside.png", filepath.Join(f.root, "escape.png")); err != nil {
		t.Fatal(err)
	}

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	guard := identity.NewGuardWithSameHost(f.db)
	service := library.NewService(t.Context(), f.db, dir, logger)
	libraryapi.New(f.db, guard, service, []string{f.root}, logger).Register(f.mux)
	return f
}

func coverViewPNG(t *testing.T, painted image.Rectangle, fill color.Color) []byte {
	t.Helper()
	canvas := image.NewNRGBA(image.Rect(0, 0, coverViewWidth, coverViewHeight))
	draw.Draw(canvas, painted, image.NewUniform(fill), image.Point{}, draw.Src)
	var buf bytes.Buffer
	if err := png.Encode(&buf, canvas); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestPostgreSQLCoverViewThumbnail(t *testing.T) {
	f := newCoverViewFixture(t)
	handler := httpserver.Middleware(slog.New(slog.NewTextHandler(io.Discard, nil)), f.mux)
	for _, tc := range []struct {
		name, role, path string
		status           int
		errorCode        string
	}{
		{"folder", "admin", coverViewFolder, 200, ""},
		{"embedded", "admin", coverViewEmbedded, 200, ""},
		{"member", "user", coverViewFolder, 403, "forbidden"},
		{"parent_traversal", "admin", "../outside.png", 400, "invalid_library_path"},
		{"absolute_path", "admin", filepath.Join(filepath.Dir(f.root), "outside.png"), 400, "invalid_library_path"},
		{"symlink_escape", "admin", "escape.png", 404, "not_found"},
		{"excluded", "admin", "excluded/hidden.png", 404, "not_found"},
		{"missing", "admin", "missing.png", 404, "not_found"},
		{"no_embedded_cover", "admin", "plain.flac", 404, "not_found"},
		{"damaged", "admin", "broken.png", 422, "invalid_file"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/api/v1/library-roots/"+f.rootID+"/image?path="+url.QueryEscape(tc.path), nil)
			req.Header.Set("X-Request-ID", sampleRequestID)
			req.AddCookie(&http.Cookie{Name: identity.SessionCookieName, Value: f.cookies[tc.role]})
			got := httptest.NewRecorder()
			handler.ServeHTTP(got, req)
			requireCoverViewStatus(t, got, tc.status)
			if got.Header().Get("X-Request-ID") != sampleRequestID {
				t.Error("缩略图响应缺少请求关联 ID")
			}
			if tc.errorCode != "" {
				var body httpserver.APIError
				err := json.Unmarshal(got.Body.Bytes(), &body)
				if err != nil || body.Error.Code != tc.errorCode || body.RequestID != sampleRequestID ||
					got.Header().Get("Content-Type") != "application/json" || strings.Contains(got.Body.String(), f.root) {
					t.Fatalf("缩略图错误响应 = %s，期望 %q，解析错误 %v", got.Body, tc.errorCode, err)
				}
				return
			}
			if cache := got.Header().Get("Cache-Control"); cache != "private, max-age=300" {
				t.Errorf("缩略图缓存策略 = %q", cache)
			}
			assertCoverViewImage(t, tc.path, got.Header().Get("Content-Type"), got.Body.Bytes(), 256, 128)
		})
	}
}

func TestPostgreSQLCoverViewInvalidToolFile(t *testing.T) {
	f := newCoverViewFixture(t)
	_, err := f.registry.Invoke(t.Context(), tool.Caller{User: f.users["admin"], Source: tool.SourceChat, CanViewImages: true},
		"read_library_file", c9JSON(map[string]string{"root_id": f.rootID, "path": "broken.png"}))
	var toolErr *tool.Error
	if !errors.As(err, &toolErr) || toolErr.Code != "invalid_file" {
		t.Fatalf("工具读取损坏图片应返回 invalid_file，实际 %v", err)
	}
}

func TestPostgreSQLCoverViewConversation(t *testing.T) {
	f := newCoverViewFixture(t)
	for _, tc := range []struct {
		name, probeAnswer string
		vision            provider.VisionSupport
	}{
		{"vision_yes", "red", provider.VisionYes},
		{"vision_no", "blue", provider.VisionNo},
		{"not_probed", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			model, requests := newCoverViewModel(t, f.rootID, tc.probeAnswer)
			defer model.Close()
			const settings = "me/steward/settings"
			configured := f.request("admin", http.MethodPut, settings, "", map[string]string{
				"endpoint": model.URL, "model": "synthetic-model", "protocol": "openai", "key": "synthetic-cover-view-key",
			})
			requireCoverViewStatus(t, configured, http.StatusOK)
			if tc.probeAnswer != "" {
				probed := f.request("admin", http.MethodPost, settings+"/probe", "", map[string]string{})
				assertCoverViewSetting(t, probed, tc.vision)
				assertCoverViewSetting(t, f.request("admin", http.MethodGet, settings, "", nil), tc.vision)
			}

			created := f.request("admin", http.MethodPost, "me/steward/conversations", "", map[string]string{"title": "合成看封面"})
			requireCoverViewStatus(t, created, http.StatusCreated)
			var conversation struct{ ID string }
			if err := json.Unmarshal(created.Body.Bytes(), &conversation); err != nil || conversation.ID == "" {
				t.Fatalf("创建会话：%s，解析错误 %v", created.Body, err)
			}
			path := "me/steward/conversations/" + conversation.ID + "/messages"
			stream := f.request("admin", http.MethodPost, path, "", map[string]string{"text": "查看合成封面"})
			finished := coverViewFinished(t, stream)
			if len(finished) != 2 {
				t.Fatalf("期望取得两个文件工具结果，实际 %s", stream.Body)
			}
			canView := tc.vision == provider.VisionYes
			for _, item := range []struct{ id, path, source string }{
				{"folder", coverViewFolder, "folder"},
				{"embedded", coverViewEmbedded, "embedded"},
			} {
				call, ok := finished[item.id]
				if !ok || call.Status != "succeeded" || call.Truncated {
					t.Fatalf("工具结果 %s = %+v", item.id, call)
				}
				assertCoverViewMetadata(t, call.Output, f, item.path, item.source, canView)
			}

			first := nextCoverViewRequest(t, requests)
			assertCoverViewNoBinary(t, "首次模型请求", string(first), nil)
			toolRequest := nextCoverViewRequest(t, requests)
			payloads := coverViewRequestImages(t, toolRequest)
			if canView {
				if len(payloads) != 2 || bytes.Contains(toolRequest, []byte("（已查看图片：")) {
					t.Errorf("实时工具请求的图片数 = %d，或提前包含重放提示", len(payloads))
				}
			} else {
				if len(payloads) != 0 || !bytes.Contains(toolRequest, []byte("当前模型看不了图片")) {
					t.Error("无看图能力时应向模型发送文字说明")
				}
				assertCoverViewNoBinary(t, "文字模型请求", string(toolRequest), nil)
			}
			for _, original := range f.originals {
				payloads = append(payloads, base64.StdEncoding.EncodeToString(original))
			}
			assertCoverViewNoBinary(t, "SSE 事件", stream.Body.String(), payloads)
			assertCoverViewPersistence(t, f, conversation.ID, finished, payloads)

			replayed := f.request("admin", http.MethodPost, path, "", map[string]string{"text": "回顾上轮封面"})
			if calls := coverViewFinished(t, replayed); len(calls) != 0 {
				t.Errorf("回顾请求意外再次调用工具：%v", calls)
			}
			request := string(nextCoverViewRequest(t, requests))
			assertCoverViewNoBinary(t, "历史重放模型请求", request, payloads)
			for _, name := range []string{coverViewFolder, coverViewEmbedded} {
				if marker := "（已查看图片：" + name + "）"; strings.Contains(request, marker) != canView {
					t.Errorf("历史标记 %q 的存在状态与附图状态 %t 不一致", marker, canView)
				}
			}
			if canView {
				changed := f.request("admin", http.MethodPut, settings, "", map[string]string{"model": "synthetic-other-model"})
				assertCoverViewSetting(t, changed, provider.VisionUnknown)
			}
		})
	}
}

func requireCoverViewStatus(t *testing.T, response *httptest.ResponseRecorder, status int) {
	t.Helper()
	if response.Code != status {
		t.Fatalf("HTTP 状态 = %d，期望 %d，响应 %s", response.Code, status, response.Body)
	}
}

func assertCoverViewSetting(t *testing.T, response *httptest.ResponseRecorder, want provider.VisionSupport) {
	t.Helper()
	requireCoverViewStatus(t, response, http.StatusOK)
	var got struct {
		Probe provider.ProbeResult `json:"probe_result"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &got); err != nil || got.Probe.Vision != want {
		t.Errorf("设置的看图能力 = %q，期望 %q，解析错误 %v", got.Probe.Vision, want, err)
	}
}

func assertCoverViewImage(t *testing.T, path, mime string, raw []byte, width, height int) {
	t.Helper()
	img, format, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	r, _, b, _ := img.At(width/2, height/2).RGBA()
	wantFormat, primary, secondary := "png", r, b
	if path == coverViewEmbedded {
		wantFormat, primary, secondary = "jpeg", b, r
	}
	if format != wantFormat || mime != "image/"+wantFormat || img.Bounds().Dx() != width || img.Bounds().Dy() != height {
		t.Errorf("%s 输出图片 = %s / %s / %v，期望 %d×%d 的 %s", path, mime, format, img.Bounds(), width, height, wantFormat)
	}
	if primary < 0xf000 || secondary > 0x1000 {
		t.Errorf("%s 输出图片的中心像素颜色与夹具不一致", path)
	}
}

func assertCoverViewMetadata(t *testing.T, raw []byte, f *coverViewFixture, path, source string, attached bool) {
	t.Helper()
	var output library.LibraryFileRead
	if err := json.Unmarshal(raw, &output); err != nil {
		t.Fatal(err)
	}
	hash := sha256.Sum256(f.originals[path])
	img := output.Image
	if img == nil || img.RootID != f.rootID || img.Path != path || img.Source != source || img.Format != "png" ||
		img.Width != coverViewWidth || img.Height != coverViewHeight || img.SHA256 != hex.EncodeToString(hash[:16]) || img.Attached != attached {
		t.Fatalf("图片文字元数据不符：%s", raw)
	}
	wantNote := "当前模型看不了图片"
	if attached {
		wantNote = ""
	}
	if img.Note != wantNote {
		t.Errorf("工具结果的看图说明 = %q，期望 %q", img.Note, wantNote)
	}
}

func coverViewFinished(t *testing.T, response *httptest.ResponseRecorder) map[string]runtime.ToolFinished {
	t.Helper()
	requireCoverViewStatus(t, response, http.StatusOK)
	if !strings.HasPrefix(response.Header().Get("Content-Type"), "text/event-stream") {
		t.Fatalf("运行未返回 SSE：%s", response.Body)
	}
	finished := map[string]runtime.ToolFinished{}
	completed := false
	for line := range strings.SplitSeq(response.Body.String(), "\n") {
		raw, ok := strings.CutPrefix(line, "data: ")
		if !ok {
			continue
		}
		var event runtime.Event
		if err := json.Unmarshal([]byte(raw), &event); err != nil {
			t.Fatal(err)
		}
		if event.ToolFinished != nil {
			finished[event.ToolFinished.CallID] = *event.ToolFinished
		}
		if event.Type == runtime.EventDone && event.End != nil && event.End.Reason == runtime.EndCompleted {
			completed = true
		}
	}
	if !completed {
		t.Fatalf("看封面运行未完成：%s", response.Body)
	}
	return finished
}

func assertCoverViewNoBinary(t *testing.T, surface, value string, payloads []string) {
	t.Helper()
	for _, marker := range []string{";base64,", `"type":"base64"`, `"attachments"`, `"image_url"`} {
		if strings.Contains(value, marker) {
			t.Errorf("%s 包含图片载荷标记 %q", surface, marker)
		}
	}
	for _, payload := range payloads {
		if strings.Contains(value, payload) {
			t.Errorf("%s 包含 %d 字符的已知图片载荷", surface, len(payload))
		}
	}
}

func assertCoverViewPersistence(t *testing.T, f *coverViewFixture, id string, finished map[string]runtime.ToolFinished, payloads []string) {
	t.Helper()
	var messages, outputs string
	if err := f.db.QueryRowContext(t.Context(), `SELECT json_agg(content ORDER BY sequence)::text FROM steward_messages WHERE conversation_id = $1`, id).Scan(&messages); err != nil {
		t.Fatal(err)
	}
	if err := f.db.QueryRowContext(t.Context(), `
SELECT json_agg(c.output ORDER BY m.sequence,c.position)::text
FROM steward_tool_calls c JOIN steward_messages m ON c.message_id = m.id
WHERE m.conversation_id = $1 AND c.tool_name = 'read_library_file'`, id).Scan(&outputs); err != nil {
		t.Fatal(err)
	}
	assertCoverViewNoBinary(t, "steward_messages.content", messages, payloads)
	assertCoverViewNoBinary(t, "steward_tool_calls.output", outputs, payloads)
	var got []json.RawMessage
	if err := json.Unmarshal([]byte(outputs), &got); err != nil || len(got) != 2 {
		t.Fatalf("工具输出持久化 = %s，解析错误 %v", outputs, err)
	}
	for i, key := range []string{"folder", "embedded"} {
		if !bytes.Equal(got[i], finished[key].Output) {
			t.Errorf("%s 的数据库工具输出与 SSE 结果不同", key)
		}
	}
}

func newCoverViewModel(t *testing.T, rootID, probeAnswer string) (*httptest.Server, <-chan []byte) {
	t.Helper()
	requests := make(chan []byte, 8)
	var calls []any
	for i, item := range []struct{ id, path string }{{"folder", coverViewFolder}, {"embedded", coverViewEmbedded}} {
		calls = append(calls, map[string]any{
			"index": i, "id": item.id, "type": "function", "function": map[string]string{
				"name": "read_library_file", "arguments": string(c9JSON(map[string]string{"root_id": rootID, "path": item.path})),
			},
		})
	}
	callFrame := c9JSON(map[string]any{"choices": []any{map[string]any{
		"index": 0, "delta": map[string]any{"tool_calls": calls}, "finish_reason": "tool_calls",
	}}})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodHead:
			w.WriteHeader(http.StatusOK)
			return
		case r.Method == http.MethodGet && r.URL.Path == "/v1/models":
			io.WriteString(w, `{"data":[{"id":"synthetic-model"},{"id":"synthetic-other-model"}]}`)
			return
		case r.URL.Path == "/v1/responses":
			http.NotFound(w, r)
			return
		case r.URL.Path != "/v1/chat/completions":
			t.Errorf("意外模型请求 %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
			return
		}

		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		var request struct {
			MaxTokens int `json:"max_tokens"`
			Messages  []struct {
				Role    string          `json:"role"`
				Content json.RawMessage `json:"content"`
			} `json:"messages"`
		}
		if err := json.Unmarshal(raw, &request); err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		if bytes.Contains(raw, []byte(`"roomusic_probe"`)) {
			io.WriteString(w, "data: "+`{"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"probe","type":"function","function":{"name":"roomusic_probe","arguments":"{}"}}]},"finish_reason":"tool_calls"}]}`+"\n\ndata: [DONE]\n\n")
			return
		}
		switch request.MaxTokens {
		case 16:
			writeCoverViewModelText(w, "OK")
			return
		case 32:
			writeCoverViewModelText(w, probeAnswer)
			return
		}

		select {
		case requests <- raw:
		default:
			t.Error("收到过多模型请求")
		}
		hasToolResult := false
		var latestText string
		for _, message := range request.Messages {
			if message.Role == "tool" {
				hasToolResult = true
			}
			if message.Role == "user" && len(message.Content) > 0 && message.Content[0] == '"' {
				if err := json.Unmarshal(message.Content, &latestText); err != nil {
					t.Error(err)
				}
			}
		}
		if latestText == "查看合成封面" && !hasToolResult {
			io.WriteString(w, "data: "+string(callFrame)+"\n\ndata: [DONE]\n\n")
			return
		}
		writeCoverViewModelText(w, "合成封面回答")
	}))
	return server, requests
}

func writeCoverViewModelText(w http.ResponseWriter, answer string) {
	raw := c9JSON(map[string]any{"choices": []any{map[string]any{
		"index": 0, "delta": map[string]string{"content": answer}, "finish_reason": "stop",
	}}})
	io.WriteString(w, "data: "+string(raw)+"\n\ndata: [DONE]\n\n")
}

func nextCoverViewRequest(t *testing.T, requests <-chan []byte) []byte {
	t.Helper()
	select {
	case raw := <-requests:
		return raw
	default:
		t.Fatal("模型未收到预期请求")
		return nil
	}
}

func coverViewRequestImages(t *testing.T, raw []byte) []string {
	t.Helper()
	var request struct {
		Messages []struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(raw, &request); err != nil {
		t.Fatal(err)
	}
	var payloads []string
	var imageMessageCount int
	for _, message := range request.Messages {
		if message.Role != "user" || len(message.Content) == 0 || message.Content[0] != '[' {
			continue
		}
		imageMessageCount++
		var parts []struct {
			Type     string `json:"type"`
			Text     string `json:"text"`
			ImageURL struct {
				URL string `json:"url"`
			} `json:"image_url"`
		}
		if err := json.Unmarshal(message.Content, &parts); err != nil {
			t.Fatal(err)
		}
		if len(parts) != 4 {
			t.Fatalf("两张图片应在一个用户消息中各带一个标签，实际 %d 个内容块", len(parts))
		}
		for i, path := range []string{coverViewFolder, coverViewEmbedded} {
			label, part := parts[2*i], parts[2*i+1]
			if label.Type != "text" || label.Text != "（工具结果附带的图片："+path+"）" || part.Type != "image_url" {
				t.Fatalf("%s 的图片标签或内容类型不符", path)
			}
			dataURL, hasScheme := strings.CutPrefix(part.ImageURL.URL, "data:")
			mime, data, hasPayload := strings.Cut(dataURL, ";base64,")
			if !hasScheme || !hasPayload {
				t.Fatal("模型请求中的图片缺少 base64 数据地址")
			}
			decoded, err := base64.StdEncoding.DecodeString(data)
			if err != nil {
				t.Fatal(err)
			}
			assertCoverViewImage(t, path, mime, decoded, 1024, 512)
			payloads = append(payloads, data)
		}
	}
	if imageMessageCount > 1 {
		t.Errorf("模型收到 %d 条并行工具图片消息，期望合并为一条", imageMessageCount)
	}
	return payloads
}
