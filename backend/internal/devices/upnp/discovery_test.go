package upnp

import (
	"context"
	"github.com/qlqq/roomusic/backend/internal/devices/fakerenderer"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

const testRendererTarget = "urn:schemas-upnp-org:device:MediaRenderer:1"

func TestSSDPSearchPacket(t *testing.T) {
	want := "M-SEARCH * HTTP/1.1\r\nHOST: 239.255.255.250:1900\r\nMAN: \"ssdp:discover\"\r\nMX: 2\r\nST: " + testRendererTarget + "\r\n\r\n"
	if got := string(searchPacket(ssdpGroup, rendererTarget)); got != want {
		t.Fatalf("M-SEARCH = %q", got)
	}
}

func TestSSDPAnnouncements(t *testing.T) {
	now := time.Now()
	ip := netip.MustParseAddr("192.168.10.2")
	location := "http://192.168.10.2:8080/description.xml"
	tail := "USN: uuid:roomusic-test::" + testRendererTarget + "\r\n"
	alive := "NOTIFY * HTTP/1.1\r\nNT: " + testRendererTarget + "\r\nNTS: ssdp:alive\r\n" + tail
	reply := "HTTP/1.1 200 OK\r\nST: " + testRendererTarget + "\r\n" + tail
	meta := "LOCATION: " + location + "\r\nCache-Control: MAX-AGE=\"3\"\r\n\r\n"
	for _, tc := range []struct {
		name, packet    string
		notify, ok, bye bool
	}{
		{"reply", reply + meta, false, true, false},
		{"alive", alive + meta, true, true, false},
		{"byebye", "NOTIFY * HTTP/1.1\r\nNT: " + testRendererTarget + "\r\nNTS: ssdp:byebye\r\n" + tail + "\r\n", true, true, true},
		{"no expiry", reply + "LOCATION: " + location + "\r\n\r\n", false, false, false},
		{"invalid expiry", reply + "LOCATION: " + location + "\r\nCache-Control: max-age=-1\r\n\r\n", false, false, false},
		{"wrong message type", alive + meta, false, false, false},
		{"wrong device type", "HTTP/1.1 200 OK\r\nST: upnp:rootdevice\r\n" + tail + meta, false, false, false},
		{"other host", reply + "LOCATION: http://192.168.10.3/description.xml\r\nCache-Control: max-age=3\r\n\r\n", false, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := parseSSDP([]byte(tc.packet), ip, tc.notify, now)
			if ok != tc.ok {
				t.Fatalf("解析结果 = %+v, %v", got, ok)
			}
			if ok && (got.udn != "uuid:roomusic-test" || got.source != ip || got.byebye != tc.bye ||
				(!tc.bye && (got.location != location || !got.expires.Equal(now.Add(3*time.Second))))) {
				t.Fatalf("公告内容 = %+v", got)
			}
		})
	}
}

func TestRegistryExpiryAndByebye(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := NewRegistry()
		run := &discovery{ctx: t.Context(), jobs: make(chan *refresh, 4), pending: make(map[string]*refresh)}
		ip := netip.MustParseAddr("192.168.10.2")
		a := announcement{udn: "uuid:roomusic-test", source: ip, location: "http://192.168.10.2/d", expires: time.Now().Add(time.Second)}
		d := Device{UDN: a.udn, Name: "客厅", Address: a.location, peerIP: ip}
		assertOnline := func(want bool) {
			t.Helper()
			if entry, _ := r.Lookup(a.udn); entry.Online != want {
				t.Fatalf("设备在线 = %v，期望 %v", entry.Online, want)
			}
		}
		r.observe(run, a)
		r.applyRefresh(run, <-run.jobs, d, nil)
		assertOnline(true)
		time.Sleep(time.Second)
		assertOnline(false)

		a.expires = time.Now().Add(time.Minute)
		r.observe(run, a)
		r.applyRefresh(run, <-run.jobs, d, nil)
		assertOnline(true)
		time.Sleep(searchInterval)
		r.observe(run, a)
		inFlight := <-run.jobs
		r.observe(run, announcement{udn: a.udn, source: ip, byebye: true})
		assertOnline(false)
		r.applyRefresh(run, inFlight, d, nil)
		assertOnline(false)

		a.expires = time.Now().Add(time.Minute)
		r.observe(run, a)
		r.applyRefresh(run, <-run.jobs, d, nil)
		assertOnline(true)
	})
}

func TestRegistryPeriodicallyReprobesManualDevice(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		httpServer := fakeDescriptionTransport(t, nil)
		r := NewRegistry()
		ctx, cancel := context.WithCancel(t.Context())
		run := &discovery{ctx: ctx, cancel: cancel, done: make(chan struct{}), jobs: make(chan *refresh, 4), pending: make(map[string]*refresh)}
		a := "http://192.168.10.2/description.xml"
		r.run = run
		r.records[testUDN] = &record{manualAddress: a}
		go r.discover(run, nil)
		defer r.Stop()
		synctest.Wait()
		if got, found := r.Lookup(testUDN); !found || !got.Online || !got.Manual {
			t.Fatalf("首轮探测后设备 = %+v", got)
		}
		httpServer.offline.Store(true)
		time.Sleep(searchInterval)
		synctest.Wait()
		if got, _ := r.Lookup(testUDN); got.Online {
			t.Fatalf("周期探测失败后设备仍在线: %+v", got)
		}
		httpServer.offline.Store(false)
		time.Sleep(searchInterval)
		synctest.Wait()
		if got, _ := r.Lookup(testUDN); !got.Online {
			t.Fatalf("周期探测恢复后设备 = %+v", got)
		}
	})
}

func TestSonosRootAndChildAnnouncements(t *testing.T) {
	const root = "uuid:RINCON_02000000000101400"
	const child = "uuid:RINCON_02000000000201400_MR"
	ip := netip.MustParseAddr("192.168.10.2")
	loc := "http://192.168.10.2/description.xml"
	r := NewRegistry()
	run := &discovery{ctx: t.Context(), jobs: make(chan *refresh, 2), pending: map[string]*refresh{}}
	speaker, err := fakerenderer.New(fakerenderer.Options{Household: &fakerenderer.Household{ID: "H"}, Sonos: &fakerenderer.SonosRoom{UUID: strings.TrimPrefix(root, "uuid:"), Name: "客厅"}})
	if err != nil {
		t.Fatal(err)
	}
	defer speaker.Close()
	next := speaker.Handler()
	legacy := false
	fakeDescriptionTransport(t, func(http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			rec := httptest.NewRecorder()
			next.ServeHTTP(rec, req)
			data := strings.ReplaceAll(rec.Body.String(), root+"_MR", child)
			if legacy {
				data = strings.NewReplacer("&lt;ZoneGroups&gt;", "", "&lt;/ZoneGroups&gt;", "").Replace(data)
			}
			w.WriteHeader(rec.Code)
			w.Write([]byte(data))
		})
	})
	for _, entry := range []struct{ target, key string }{{zonePlayerTarget, root}, {rendererTarget, child}} {
		msg := "HTTP/1.1 200 OK\r\nST: " + entry.target + "\r\nUSN: " + entry.key + "::" + entry.target + "\r\nLOCATION: " + loc + "\r\nCache-Control: max-age=90\r\n\r\n"
		a, ok := parseSSDP([]byte(msg), ip, false, time.Now())
		if !ok {
			t.Fatalf("公告被拒绝 %s", entry.key)
		}
		r.observe(run, a)
	}
	for range 2 {
		select {
		case job := <-run.jobs:
			legacy = job.udn == child
			d, err := fetchAnnouncement(t.Context(), job.announcement)
			if err != nil || d.UDN != root || d.Sonos == nil || d.Sonos.RendererUDN != child || !d.Sonos.Visible {
				t.Fatalf("公告 %s 探测结果=%+v err=%v", job.udn, d, err)
			}
			r.applyRefresh(run, job, d, nil)
		default:
			t.Fatal("缺少描述请求")
		}
	}
	if items := r.List(); len(items) != 1 || items[0].UDN != root || !items[0].Online {
		t.Fatalf("设备列表 = %+v", items)
	}
	r.observe(run, announcement{udn: child, source: ip, byebye: true})
	if e, ok := r.Lookup(root); !ok || e.Online {
		t.Fatalf("子设备下线后根记录 = %+v", e)
	}
	r.run = run
	d, err := r.Probe(t.Context(), loc)
	if err != nil || d.UDN != root {
		t.Fatalf("手动重探根记录=%s err=%v", d.UDN, err)
	}
	r.Remember(d)
	r.refreshManual(run)
	select {
	case job := <-run.jobs:
		d, err := fetchAnnouncement(t.Context(), job.announcement)
		r.applyRefresh(run, job, d, err)
		if err != nil || !job.manual {
			t.Fatalf("手动登记的周期重探：%v", err)
		}
	default:
		t.Fatal("缺少手动地址重探")
	}
	if entries := r.List(); len(entries) != 1 || !entries[0].Online || !entries[0].Manual || entries[0].UDN != root {
		t.Fatalf("手动重探后列表=%+v", entries)
	}

}
