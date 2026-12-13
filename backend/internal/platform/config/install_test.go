package config

import "testing"

func TestDetectInstall(t *testing.T) {
	for _, tc := range []struct {
		name  string
		env   map[string]string
		files map[string]bool
		want  string
	}{
		{name: "飞牛", env: map[string]string{"ROOMUSIC_BROWSE_ROOTS_FILE": "/test/browse-roots"}, want: InstallFnos},
		{name: "Docker", files: map[string]bool{"/.dockerenv": true}, want: InstallContainer},
		{name: "Podman", files: map[string]bool{"/run/.containerenv": true}, want: InstallContainer},
		{name: "其他", want: InstallOther},
		{
			name:  "飞牛优先于容器",
			env:   map[string]string{"ROOMUSIC_BROWSE_ROOTS_FILE": "/test/browse-roots"},
			files: map[string]bool{"/.dockerenv": true, "/run/.containerenv": true},
			want:  InstallFnos,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := detectInstall(
				func(key string) string { return tc.env[key] },
				func(path string) bool { return tc.files[path] },
			)
			if got != tc.want {
				t.Errorf("安装方式 = %q，预期 %q", got, tc.want)
			}
		})
	}
}

func TestDatabaseType(t *testing.T) {
	for _, tc := range []struct {
		name string
		url  string
		want string
	}{
		{name: "内置数据库", want: DatabaseEmbedded},
		{name: "外部数据库", url: "postgres://example.test/roomusic", want: DatabaseExternal},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("ROOMUSIC_DATABASE_URL", tc.url)
			if got := DatabaseType(); got != tc.want {
				t.Errorf("数据库类型 = %q，预期 %q", got, tc.want)
			}
		})
	}
}
