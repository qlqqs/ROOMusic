package zones

import (
	"errors"
	"testing"
)

func TestCheckGroupChangeProtocols(t *testing.T) {
	for _, test := range []struct {
		leader, member string
		want           error
	}{
		{"airplay", "airplay", nil}, {"slimproto", "slimproto", nil},
		{"airplay", "slimproto", ErrGroupUnsupported}, {"slimproto", "airplay", ErrGroupUnsupported},
		{"airplay", "cast", ErrGroupUnsupported}, {"upnp", "upnp", ErrGroupUnsupported},
	} {
		t.Run(test.leader+"-"+test.member, func(t *testing.T) {
			leader := &zoneRuntime{online: true, managedVisible: true}
			leader.device.Kind = test.leader
			leader.output = &outputSession{zone: leader, managed: true, state: "active"}
			member := &zoneRuntime{managedVisible: true}
			member.device.Kind = test.member
			if err := checkGroupChange(leader, member, true); !errors.Is(err, test.want) {
				t.Fatalf("加入结果 = %v，期望 %v", err, test.want)
			}
		})
	}
}
