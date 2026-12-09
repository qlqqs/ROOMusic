package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"log/slog"
	"net/http"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/platform/diagnostics/clientevents"
	"github.com/qlqq/roomusic/backend/internal/platform/diagnostics/stewardtools"
	"github.com/qlqq/roomusic/backend/internal/platform/httpserver"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres/postgrestest"
	"github.com/qlqq/roomusic/backend/internal/steward/tool"
)

func TestPostgreSQLClientDiagnosticPageRoundTrip(t *testing.T) {
	ctx := t.Context()
	db, err := postgres.Open(ctx, postgrestest.NewSchema(t, "client_probe_"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	const adminID = "10000000-0000-4000-8000-000000000001"
	for _, u := range []struct{ id, role, session string }{{adminID, "admin", adminSession}, {memberID, "user", memberSession}} {
		if _, err := db.ExecContext(ctx, "INSERT INTO users(id,username,password_hash,role) VALUES ($1,$2,'synthetic',$2)", u.id, u.role); err != nil {
			t.Fatal(err)
		}
		if _, err := db.ExecContext(ctx, "INSERT INTO sessions(token_hash,user_id,expires_at) VALUES ($1,$2,now()+interval '1 hour')", identity.HashSessionToken(u.session), u.id); err != nil {
			t.Fatal(err)
		}
	}
	pages := clientevents.NewPages(db, "index-current.js")
	mux := http.NewServeMux()
	Register(mux, identity.NewGuardWithSameHost(db), nil, clientevents.New(db, slog.Default()), pages, nil)
	f := diagnosticsFixture{handler: httpserver.Middleware(slog.Default(), mux)}
	const pageID = "page-0123456789abcdef"
	const oldPage = "page-0000000000000002"
	now := time.Now().UTC().Format(time.RFC3339Nano)
	upload := func(page, build, session string) *http.Request {
		body := fmt.Sprintf(`{"page":{"page_id":%q,"started_at":%q,"frontend_build":%q,"user_agent":"synthetic","origin":%q,"environment":{}},"events":[{"occurred_at":%q,"kind":"action","route":"/library","data":{}}]}`, page, now, build, diagnosticsTestOrigin, now)
		return diagnosticsRequest(t, "POST", eventsEndpoint, session, body)
	}
	for page, build := range map[string]string{pageID: "index-current.js", oldPage: "index-old.js"} {
		if r := f.serve(upload(page, build, memberSession)); r.Code != 204 {
			t.Fatalf("上传 %s：%d %s", page, r.Code, r.Body)
		}
	}
	requireDiagnosticsError(t, f.serve(upload(pageID, "index-current.js", adminSession)), 400, "invalid_client_events")
	commands, disconnect := pages.Connect(memberID, pageID)
	defer disconnect()
	listed, err := pages.List(ctx, memberID, false)
	if err != nil || len(listed) != 2 {
		t.Fatalf("List=%v err=%v", listed, err)
	}
	for _, page := range listed {
		current := page.PageID == pageID
		if page.FrontendCurrent != current || page.Probeable != current || page.UserID != memberID {
			t.Errorf("页面状态=%+v", page)
		}
	}
	online, err := pages.List(ctx, "user", true)
	if err != nil || len(online) != 1 || online[0].PageID != pageID {
		t.Fatalf("在线列表=%v err=%v", online, err)
	}
	registry := tool.NewRegistry()
	for _, def := range stewardtools.ClientPageTools(pages) {
		if err := registry.Register(def); err != nil {
			t.Fatal(err)
		}
	}
	var picture bytes.Buffer
	if err := jpeg.Encode(&picture, image.NewGray(image.Rect(0, 0, 1, 1)), nil); err != nil {
		t.Fatal(err)
	}
	for _, vision := range []bool{true, false} {
		t.Run(fmt.Sprintf("vision=%v", vision), func(t *testing.T) {
			wait, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			type response struct {
				result tool.Result
				err    error
			}
			done := make(chan response, 1)
			go func() {
				result, err := registry.Invoke(wait, tool.Caller{User: identity.User{ID: adminID, Role: "admin"}, CanViewImages: vision, Source: tool.SourceChat}, "probe_client_page", json.RawMessage(`{"page_id":"page-0123456789abcdef","checks":["screenshot"]}`))
				done <- response{result, err}
			}()
			var command struct {
				ID     string   `json:"probe_id"`
				Checks []string `json:"checks"`
			}
			select {
			case raw := <-commands:
				if err := json.Unmarshal(raw, &command); err != nil {
					t.Fatal(err)
				}
			case r := <-done:
				t.Fatalf("下发前返回：%v", r.err)
			case <-wait.Done():
				t.Fatal(wait.Err())
			}
			if len(command.Checks) != 1 || command.Checks[0] != "screenshot" {
				t.Fatal(command)
			}
			assertAudit := func(status string) {
				t.Helper()
				var valid bool
				if err := db.QueryRowContext(wait, `SELECT status=$2 AND page_id=$3 AND page_user_id=$4 AND requested_by=$5 AND checks=ARRAY['screenshot'] AND ((completed_at IS NULL) = ($2='pending')) FROM client_diagnostic_probes WHERE id=$1`, command.ID, status, pageID, memberID, adminID).Scan(&valid); err != nil || !valid {
					t.Fatalf("审计应为 %s，有效=%v err=%v", status, valid, err)
				}
			}
			assertAudit("pending")
			path := "/api/v1/diagnostics/probes/" + command.ID + "/result"
			r := f.serve(resultRequest(t, path, probePart{"result", `{"page_id":"page-0123456789abcdef","results":{"screenshot":{"width":1,"height":1}}}`}, probePart{"screenshot", picture.String()}))
			if r.Code != 204 {
				t.Fatalf("回传：%d %s", r.Code, r.Body)
			}
			var got response
			select {
			case got = <-done:
			case <-wait.Done():
				t.Fatal(wait.Err())
			}
			if got.err != nil {
				t.Fatal(got.err)
			}
			assertAudit("completed")
			var output struct {
				Screenshot struct {
					Attached *bool
					Bytes    int
				}
			}
			if err := json.Unmarshal(got.result.Output, &output); err != nil {
				t.Fatal(err)
			}
			if output.Screenshot.Attached == nil || *output.Screenshot.Attached != vision || output.Screenshot.Bytes != picture.Len() {
				t.Errorf("截图说明=%s", got.result.Output)
			}
			attachments := got.result.Attachments
			if vision {
				if len(attachments) != 1 || attachments[0].MIME != "image/jpeg" || !bytes.Equal(attachments[0].Data, picture.Bytes()) {
					t.Error("附件与回传截图不符")
				}
			} else if len(attachments) != 0 {
				t.Fatal("不能看图的调用收到了附件")
			}
		})
	}
	_, err = pages.Probe(ctx, clientevents.ProbeRequest{PageID: oldPage, RequestedBy: adminID, Checks: []string{"page"}})
	if !errors.Is(err, clientevents.ErrPageOffline) {
		t.Fatal(err)
	}
	var ok bool
	if err := db.QueryRowContext(ctx, `SELECT status='failed' AND error='page_offline' AND completed_at IS NOT NULL FROM client_diagnostic_probes WHERE page_id=$1`, oldPage).Scan(&ok); err != nil || !ok {
		t.Fatalf("离线审计：%v %v", ok, err)
	}
}
