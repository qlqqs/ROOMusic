package httpapi

import (
	"bufio"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/platform/postgres"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres/postgrestest"
	"github.com/qlqq/roomusic/backend/internal/zones"
)

type diagnosticPresence struct {
	connected chan [2]string
	commands  chan []byte
	offline   chan struct{}
}

func (p *diagnosticPresence) Connect(user, page string) (<-chan []byte, func()) {
	p.connected <- [2]string{user, page}
	return p.commands, func() { close(p.offline) }
}
func TestPostgreSQLClientDiagnosticEventStream(t *testing.T) {
	db, err := postgres.Open(t.Context(), postgrestest.NewSchema(t, "client_stream_"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	const user = "10000000-0000-4000-8000-000000000002"
	const page = "page-0000000000000001"
	service := zones.NewService(db, zones.Options{})
	defer service.Close()
	p := &diagnosticPresence{make(chan [2]string, 1), make(chan []byte, 1), make(chan struct{})}
	h := New(nil, service).WithPagePresence(p)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { h.events(w, r, user) }))
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", server.URL+"/api/v1/me/playback/events?page="+page, nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != 200 || res.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatal(res.Status)
	}
	select {
	case pair := <-p.connected:
		if pair != [2]string{user, page} {
			t.Fatal(pair)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	const data = `{"probe_id":"00000000-0000-4000-8000-000000000001","checks":["page"]}`
	p.commands <- []byte(data)
	reader := bufio.NewReader(res.Body)
	frame := func() string {
		t.Helper()
		var b strings.Builder
		for {
			line, err := reader.ReadString('\n')
			if err != nil {
				t.Fatal(err)
			}
			b.WriteString(line)
			if line == "\n" {
				return b.String()
			}
		}
	}
	if first := frame(); !strings.HasPrefix(first, "event: snapshot\n") {
		t.Fatalf("首帧=%s", first)
	}
	if got := frame(); got != "event: diagnostics.probe\ndata: "+data+"\n\n" {
		t.Fatalf("指令帧=%s", got)
	}
	cancel()
	select {
	case <-p.offline:
	case <-time.After(3 * time.Second):
		t.Fatal("断流后未注销")
	}
}
