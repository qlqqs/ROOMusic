package clientevents

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

const testPage = "page-0123456789abcdef"

func TestDiagnosticValidProbe(t *testing.T) {
	get := &ProbeFetch{Method: "GET", Path: "/status", Accept: strings.Repeat("a", 256)}
	for _, c := range []struct {
		checks []string
		fetch  *ProbeFetch
		valid  bool
	}{
		{[]string{"page", "cache", "storage", "player", "resources", "console", "environment", "screenshot"}, nil, true},
		{[]string{"fetch"}, get, true},
		{[]string{"fetch"}, &ProbeFetch{Method: "HEAD", Path: "/status"}, true},
		{nil, nil, false},
		{[]string{"page", "unknown"}, nil, false},
		{[]string{"fetch"}, nil, false},
		{[]string{"page"}, get, false},
		{[]string{"fetch"}, &ProbeFetch{Method: "POST", Path: "/status"}, false},
		{[]string{"fetch"}, &ProbeFetch{Method: "GET", Path: "/status", Accept: strings.Repeat("a", 257)}, false},
	} {
		if got := validProbe(ProbeRequest{PageID: testPage, Checks: c.checks, Fetch: c.fetch}); got != c.valid {
			t.Errorf("checks=%v fetch=%+v，有效=%v", c.checks, c.fetch, got)
		}
	}
}

func TestDiagnosticPageConnections(t *testing.T) {
	p := NewPages(nil, "")
	key := pageOwner{"member", testPage}
	bad, closeBad := p.Connect(key.userID, "bad")
	closeBad()
	if bad != nil {
		t.Fatal("无效编号返回了通道")
	}
	first, closeFirst := p.Connect(key.userID, key.pageID)
	latest, closeLatest := p.Connect(key.userID, key.pageID)
	if !p.dispatch(key, "probe", &waiter{}, []byte("指令")) {
		t.Fatal("未下发")
	}
	select {
	case msg := <-latest:
		if string(msg) != "指令" {
			t.Fatalf("指令=%q", msg)
		}
	default:
		t.Fatal("最新连接未收到指令")
	}
	select {
	case <-first:
		t.Fatal("旧连接也收到指令")
	default:
	}
	closeLatest()
	if !p.online(key) {
		t.Fatal("旧连接应在线")
	}
	closeFirst()
	if p.online(key) {
		t.Fatal("断开后仍在线")
	}
}

func TestDiagnosticDeliver(t *testing.T) {
	p := NewPages(nil, "")
	w := &waiter{owner: pageOwner{"member", testPage}, result: make(chan ProbeResult, 1)}
	p.waiting["probe"] = w
	raw := []byte(`{"page_id":"page-0123456789abcdef","results":{"storage":{"token":"sample"}}}`)
	for _, c := range []struct {
		name, user, probe string
		body, image       []byte
		want              error
	}{
		{"wrong user", "other", "probe", raw, nil, ErrProbeNotFound},
		{"wrong page", "member", "probe", bytes.Replace(raw, []byte(testPage), []byte("page-0000000000000001"), 1), nil, ErrProbeNotFound},
		{"not waiting", "member", "absent", raw, nil, ErrProbeNotFound},
		{"oversize result", "member", "probe", append(raw, bytes.Repeat([]byte(" "), 1<<20+1-len(raw))...), nil, ErrProbeInvalid},
		{"malformed", "member", "probe", []byte("{"), nil, ErrProbeInvalid},
		{"missing", "member", "probe", []byte("{}"), nil, ErrProbeInvalid},
		{"array", "member", "probe", []byte(`{"results":[]}`), nil, ErrProbeInvalid},
		{"not JPEG", "member", "probe", raw, []byte("PNG"), ErrProbeInvalid},
		{"oversize JPEG", "member", "probe", raw, append([]byte{0xff, 0xd8, 0xff}, make([]byte, (2<<20)-2)...), ErrProbeInvalid},
	} {
		t.Run(c.name, func(t *testing.T) {
			if err := p.Deliver(c.user, c.probe, c.body, c.image); !errors.Is(err, c.want) {
				t.Errorf("Deliver = %v，期望 %v", err, c.want)
			}
		})
	}
	if err := p.Deliver("member", "probe", raw, nil); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-w.result:
		if string(got.Results) != `{"storage":{"token":"[redacted]"}}` || got.PageID != testPage || got.ProbeID != "probe" {
			t.Errorf("结果=%+v", got)
		}
	default:
		t.Fatal("等待者没有收到结果")
	}
	if err := p.Deliver("member", "probe", raw, nil); !errors.Is(err, ErrProbeNotFound) {
		t.Errorf("重复回传=%v", err)
	}
}

func TestDiagnosticDeliverPrivateFetchBody(t *testing.T) {
	// 与浏览器 runFetch 回传的字段一致，包括重定向后的最终地址。
	for _, field := range []string{"path", "final_url"} {
		t.Run(field, func(t *testing.T) {
			p := NewPages(nil, "")
			w := &waiter{owner: pageOwner{"member", testPage}, result: make(chan ProbeResult, 1)}
			p.waiting["probe"] = w
			fetch := map[string]any{"path": "/status", "final_url": "/status", "status": 200, "body": map[string]any{"text": "合成正文", "bytes": 12}}
			fetch[field] = "/api/v1/me/steward/memories"
			raw, err := json.Marshal(map[string]any{"page_id": testPage, "results": map[string]any{"fetch": fetch}})
			if err != nil {
				t.Fatal(err)
			}
			if err := p.Deliver("member", "probe", raw, nil); err != nil {
				t.Fatal(err)
			}
			select {
			case got := <-w.result:
				if bytes.Contains(got.Results, []byte("合成正文")) || !bytes.Contains(got.Results, []byte(`"status":200`)) {
					t.Errorf("私人正文应移除，状态码应保留：%s", got.Results)
				}
			default:
				t.Fatal("未收到结果")
			}
		})
	}
}

func TestDiagnosticDeliverIncompleteJPEG(t *testing.T) {
	p := NewPages(nil, "")
	p.waiting["probe"] = &waiter{owner: pageOwner{"member", testPage}, result: make(chan ProbeResult, 1)}
	raw := []byte(`{"page_id":"page-0123456789abcdef","results":{"screenshot":{}}}`)
	if err := p.Deliver("member", "probe", raw, []byte{0xff, 0xd8, 0xff}); !errors.Is(err, ErrProbeInvalid) {
		t.Errorf("只有三字节前缀，缺少图像数据：Deliver=%v", err)
	}
}
