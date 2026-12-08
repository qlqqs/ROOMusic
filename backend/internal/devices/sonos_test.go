package devices

import (
	"slices"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/devices/airplay"
	"github.com/qlqq/roomusic/backend/internal/devices/upnp"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres/postgrestest"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

func TestSonosEndpointMatch(t *testing.T) {
	const room = "sonos:RINCON_02000000000101400"
	endpoint := func(mac, ip, model string, online bool) Entry {
		return Entry{Online: online, Device: Device{Kind: "airplay", UDN: "airplay:" + mac, Name: "客厅", Address: ip + ":7000", Model: model, Capabilities: Capabilities{AirPlay: &airplay.Info{DeviceID: mac}}}}
	}
	mac := endpoint("02:00:00:00:00:01", "192.168.4.5", "", true)
	same := endpoint("02:00:00:00:00:02", "192.168.4.3", "Sonos Era 100", true)
	maker := endpoint("02:00:00:00:00:03", "192.168.4.3", "Era 100", true)
	maker.Capabilities.AirPlay.Manufacturer = "Sonos, Inc."
	for _, tc := range []struct {
		name      string
		endpoints []Entry
		want      string
	}{
		{"mac", []Entry{mac}, mac.UDN}, {"model", []Entry{same}, same.UDN}, {"manufacturer", []Entry{maker}, maker.UDN},
		{"same-name", []Entry{endpoint("02:00:00:00:00:04", "192.168.4.3", "HomePod", true)}, ""},
		{"conflicting-address", []Entry{same, maker}, ""}, {"offline", []Entry{endpoint("02:00:00:00:00:04", "192.168.4.3", "Sonos", false)}, ""},
		{"prefer-mac", []Entry{same, mac}, mac.UDN},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := map[string]Entry{}
			for _, e := range tc.endpoints {
				raw[e.UDN] = e
			}
			matches := sonosMatches(raw, map[string]discoveredRoom{room: {ip: "192.168.4.3", online: true}}, nil)
			if got := matches[room].UDN; got != tc.want {
				t.Fatalf("关联 = %q，期望 %q", got, tc.want)
			}
		})
	}
}

type sonosTestRegistry struct {
	deviceRegistry
	rows []Entry
}

func (r *sonosTestRegistry) List() []Entry { return r.rows }

func TestPostgreSQLSonosDeferredAndPersistentLink(t *testing.T) {
	ctx := t.Context()
	for _, busy := range []string{"upnp", "airplay", "sonos"} {
		t.Run(busy, func(t *testing.T) {
			db, err := postgres.Open(ctx, postgrestest.NewSchema(t, "roomusic_sonos_defer_"))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			const id = "RINCON_02000000000101400"
			const physical = "sonos:" + id
			const child = "uuid:" + id + "_MR"
			const key = "airplay:02:00:00:00:00:10"
			reg := &sonosTestRegistry{rows: []Entry{{Online: true, Device: Device{UDN: "uuid:" + id, Kind: "upnp", Name: "房间", renderer: upnp.Device{Sonos: &upnp.SonosDevice{UUID: id, RendererUDN: child, Visible: true, Household: "h", IPv4: "192.168.4.2"}}}}}}
			endpoint := Entry{Online: true, Device: Device{Kind: "airplay", UDN: key, Model: "Sonos", Address: "192.168.4.2:7000", Capabilities: Capabilities{AirPlay: &airplay.Info{DeviceID: "02:00:00:00:00:10", AirPlayAddress: "192.168.4.2:7000"}}}}
			s := &Service{db: db, protocols: map[string]*protocol{"upnp": {ctx: ctx, registry: reg}}}
			s.AttachOutput(nil, "", "", nil)
			project := func() map[string]Entry {
				t.Helper()
				rows, err := s.physicalEntries(ctx, nil)
				if err != nil {
					t.Fatal(err)
				}
				return rows
			}
			if busy == "sonos" {
				if got := project()[physical]; got.UDN != physical {
					t.Fatal(got)
				}
			}
			user := uuid.New()
			if _, err := db.ExecContext(ctx, "INSERT INTO users(id,username,password_hash,role) VALUES($1,'listener','test-only','user')", user); err != nil {
				t.Fatal(err)
			}
			if err := s.replaceGrants(ctx, key, []string{user}); err != nil {
				t.Fatal(err)
			}
			occupied := map[string]string{"sonos": physical, "upnp": child, "airplay": key}[busy]
			s.output.owners[occupied] = &deviceOutput{}
			reg.rows = append(reg.rows, endpoint)
			during := project()
			if during[occupied].UDN != occupied || during[key].UDN != key {
				t.Fatalf("占用时原端点不可见 %+v", during)
			}
			var linked bool
			if err := db.QueryRow("SELECT EXISTS(SELECT FROM sonos_device_aliases WHERE airplay_key=$1)", key).Scan(&linked); err != nil || linked {
				t.Fatalf("释放前已关联=%v，错误 %v", linked, err)
			}
			delete(s.output.owners, occupied)
			if rows := project(); len(rows) != 1 || rows[physical].airplayKey != key {
				t.Fatalf("释放后 %+v", rows)
			}
			reg.rows[0].renderer.Sonos.IPv4 = "192.168.4.88"
			reg.rows[1].Address = "192.168.5.99:7000"
			s = &Service{db: db, protocols: s.protocols}
			if rows := project(); len(rows) != 1 || rows[physical].airplayKey != key {
				t.Fatalf("重启并变更 IP 后 %+v", rows)
			}
			grants, err := s.grants(ctx, " WHERE udn=$1", physical)
			if err != nil || !slices.Equal(grants[physical], []string{user}) {
				t.Fatalf("重启并变更 IP 后物理键授权=%v err=%v", grants, err)
			}
		})
	}
}
