package app

import (
	"testing"

	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

func TestPostgreSQLStewardPreviewNames(t *testing.T) {
	app := newIntegrationTestApplication(t)
	rootID, artistID := uuid.New(), uuid.New()
	mustExec(t, app, `INSERT INTO library_roots(id,path,status,revision) VALUES($1,$2,'active',1)`, rootID, app.allowedRoot)
	releaseID, _ := insertGroupedRelease(t, app, rootID, groupedRelease{
		title: "潮线以北", artist: "纸屿", tracks: []string{"present"},
	})
	mustExec(t, app, `INSERT INTO artists(id,initial_name) VALUES($1,'纸屿旧名')`, artistID)
	mustExec(t, app, `INSERT INTO artist_profiles(artist_id,auto_display_name,effective_display_name,sort_key,initial_group,version)
		VALUES($1,'纸屿旧名','纸屿','纸屿','#',1)`, artistID)
	mustExec(t, app, `INSERT INTO source_plugins(id,manifest,capabilities,sha256,wasm_hash,manifest_hash)
		VALUES('preview-fixture','{"id":"preview-fixture","name":"合成资料源"}','["artist_bio"]',
			repeat('a',64),repeat('b',64),repeat('c',64))`)

	names := stewardPreviewNames{db: app.database}
	for _, tc := range []struct {
		name, kind, id, want string
	}{
		{name: "专辑", kind: "release", id: releaseID, want: "潮线以北"},
		{name: "艺人", kind: "artist", id: artistID, want: "纸屿"},
		{name: "内置来源", kind: "source", id: "musicbrainz", want: "MusicBrainz"},
		{name: "插件来源", kind: "source", id: "plugin:preview-fixture", want: "合成资料源"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, found, err := names.Name(t.Context(), tc.kind, tc.id)
			if err != nil || !found || got != tc.want {
				t.Errorf("名称 = %q，找到 = %t，错误 = %v，期望找到 %q", got, found, err, tc.want)
			}
		})
	}
}
