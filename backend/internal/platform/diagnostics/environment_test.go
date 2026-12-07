package diagnostics

import (
	"reflect"
	"testing"
)

func TestStewardMountInfo(t *testing.T) {
	sample := `39 25 0:37 /shares/Music\040Files /music\040library ro,nosuid shared:4 - nfs server:/My\040Share rw,vers=4
40 25 8:1 / /deploy rw,relatime - ext4 /dev/vda1 ro,errors=remount-ro
41 25 0:40 / /run rw,nosuid - tmpfs tmpfs rw,size=4096k
malformed line`
	want := []mount{
		{Point: "/music library", Root: "/shares/Music Files", Type: "nfs", Source: "server:/My Share", ReadOnly: true},
		{Point: "/deploy", Root: "/", Type: "ext4", Source: "/dev/vda1", ReadOnly: true},
		{Point: "/run", Root: "/", Type: "tmpfs", Source: "tmpfs"},
	}
	if got := parseMountInfo(sample); !reflect.DeepEqual(got, want) {
		t.Errorf("挂载解析得到 %+v，期望 %+v", got, want)
	}
}

func TestStewardProcessIdentity(t *testing.T) {
	got := processIdentity("Name:\troomusic\nUid:\t1002\t1002\t1002\t1002\nGid:\t1003\t1003\t1003\t1003\nGroups:\t1003 1050\nCapEff:\t0000008000000401\n")
	want := map[string]any{
		"uid":     []uint64{1002, 1002, 1002, 1002},
		"gid":     []uint64{1003, 1003, 1003, 1003},
		"groups":  []uint64{1003, 1050},
		"cap_eff": []string{"CAP_CHOWN", "CAP_NET_BIND_SERVICE", "CAP_BPF"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("进程身份得到 %v，期望 %v", got, want)
	}
}
