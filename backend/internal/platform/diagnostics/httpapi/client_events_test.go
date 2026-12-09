package httpapi

import (
	"bytes"
	"image"
	"image/jpeg"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/platform/diagnostics/clientevents"
	"github.com/qlqq/roomusic/backend/internal/platform/httpserver"
)

const eventsEndpoint = "/api/v1/diagnostics/client-events"
const resultEndpoint = "/api/v1/diagnostics/probes/00000000-0000-4000-8000-000000000001/result"

func TestDiagnosticEventUploadGuardAndJSON(t *testing.T) {
	f := newDiagnosticsFixture(t)
	for _, tc := range []struct {
		name, origin, session, body string
		status                      int
		code                        string
	}{
		{"missing origin", "", memberSession, "{}", 403, "origin_required"},
		{"wrong origin", "http://elsewhere.test", memberSession, "{}", 403, "origin_forbidden"},
		{"anonymous", diagnosticsTestOrigin, "", "{}", 401, "unauthorized"},
		{"malformed", diagnosticsTestOrigin, memberSession, "{", 400, "invalid_json"},
		{"duplicate", diagnosticsTestOrigin, memberSession, `{"events":[],"events":[]}`, 400, "invalid_json"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := diagnosticsRequest(t, "POST", eventsEndpoint, tc.session, tc.body)
			r.Header.Set("Origin", tc.origin)
			requireDiagnosticsError(t, f.serve(r), tc.status, tc.code)
		})
	}
}

type probePart struct{ name, data string }

func resultRequest(t *testing.T, path string, parts ...probePart) *http.Request {
	t.Helper()
	var buf bytes.Buffer
	form := multipart.NewWriter(&buf)
	for _, part := range parts {
		w, err := form.CreateFormFile(part.name, part.name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = io.WriteString(w, part.data); err != nil {
			t.Fatal(err)
		}
	}
	if err := form.Close(); err != nil {
		t.Fatal(err)
	}
	r := diagnosticsRequest(t, "POST", path, memberSession, buf.String())
	r.Header.Set("Content-Type", form.FormDataContentType())
	return r
}

func TestDiagnosticProbeUploadParts(t *testing.T) {
	sessions := map[string]identity.User{string(identity.HashSessionToken(memberSession)): {ID: memberID, Role: "user", Username: "member"}}
	db := openDiagnosticsTestDB(t, diagnosticsTestDB{sessions: sessions})
	mux := http.NewServeMux()
	Register(mux, identity.NewGuardWithSameHost(db), nil, nil, clientevents.NewPages(nil, ""), nil)
	f := diagnosticsFixture{handler: httpserver.Middleware(slog.Default(), mux)}
	result := probePart{"result", `{"page_id":"page-0123456789abcdef","results":{}}`}
	var jpegData bytes.Buffer
	if err := jpeg.Encode(&jpegData, image.NewGray(image.Rect(0, 0, 1, 1)), nil); err != nil {
		t.Fatal(err)
	}
	photo := probePart{"screenshot", jpegData.String()}
	for _, tc := range []struct {
		name   string
		parts  []probePart
		status int
		code   string
	}{
		{"missing", []probePart{photo}, 400, "invalid_probe_result"},
		{"repeat result", []probePart{result, result}, 400, "invalid_probe_result"},
		{"repeat screenshot", []probePart{photo, photo, result}, 400, "invalid_probe_result"},
		{"unknown", []probePart{result, {"extra", "value"}}, 400, "invalid_probe_result"},
		{"result too large", []probePart{{"result", strings.Repeat("a", (1<<20)+1)}}, 400, "invalid_probe_result"},
		{"screenshot too large", []probePart{result, {"screenshot", photo.data + strings.Repeat("a", (2<<20)+1-len(photo.data))}}, 400, "invalid_probe_result"},
		{"not waiting", []probePart{result}, 404, "not_found"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			requireDiagnosticsError(t, f.serve(resultRequest(t, resultEndpoint, tc.parts...)), tc.status, tc.code)
		})
	}
}
