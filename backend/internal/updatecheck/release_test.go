package updatecheck

import "testing"

func TestNewerVersion(t *testing.T) {
	for _, tc := range []struct {
		name, current, latest string
		want                  bool
	}{
		{"更高主版本", "1.9.9", "2.0.0", true},
		{"更高次版本", "1.2.9", "1.3.0", true},
		{"更高修订版本", "1.2.3", "1.2.4", true},
		{"相同版本", "1.2.3", "1.2.3", false},
		{"较低版本", "2.0.0", "1.9.9", false},
		{"多位数版本", "0.9.9", "0.10.0", true},
		{"同号正式版较新", "1.2.3-rc.1", "1.2.3", true},
		{"上游预发布忽略", "1.2.3", "2.0.0-rc.1", false},
		{"当前版本为空", "", "1.2.3", false},
		{"当前版本非法", "1.02.3", "1.3.0", false},
		{"上游版本非法", "1.2.3", "2.0", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := newerVersion(tc.current, tc.latest); got != tc.want {
				t.Errorf("newerVersion(%q, %q) = %t，期望 %t", tc.current, tc.latest, got, tc.want)
			}
		})
	}
}
