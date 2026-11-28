package app

import (
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/curation"
)

func TestPostgreSQLCorrectionDirectoryTitleAndArtistSearchEvidence(t *testing.T) {
	const artist, title = "合成海湾合唱团", "合成潮汐来信"
	const directory = artist + " - " + title
	f := newCurationFixture(t)
	f.enable(t)
	app := f.application
	id, _ := seedCorrectionRelease(t, app, f.rootID, directory, directory)
	// 模拟扫描从目录推断了复合标题，却没有推断出艺人。
	mustExec(t, app, `UPDATE releases SET artist='未知艺术家',album_artist=NULL WHERE id=$1`, id)
	projectAssist(t, app, id)
	b3RequireCount(t, app, 0, `SELECT count(*) FROM curation_pending_items WHERE target_id=$1 AND kind='local_cleanup'`, id)
	projectCorrections(t, app, id)
	run, item := claimCorrection(t, f.writer)
	source := func(quote string) curation.FillCitation {
		segment := 0
		return curation.FillCitation{File: item.Releases[0].Files[0].ID, Segment: &segment, Quote: quote}
	}
	fields := []curation.FillField{
		{Target: id, Field: "album", Value: title, Source: source(title)},
		{Target: id, Field: "album_artist", Value: artist, Source: source(artist)},
	}
	completeCorrection(t, f, run, f.batch(t, "model"), item, fields...)
	evidence, err := catalog.LoadCurationEvidence(t.Context(), app.database, []string{id})
	requireCurationOK(t, err)
	search := curation.LocalSearchEvidence(evidence[id])
	if search.Title != title || search.AlbumArtist != artist ||
		search.FieldSources["title"] != "model_inferred" || search.FieldSources["album_artist"] != "model_inferred" {
		t.Fatalf("识别应读取修正的标题与艺人：%q、%q、%v", search.Title, search.AlbumArtist, search.FieldSources)
	}
	b3RequireCount(t, app, 2, `SELECT count(*) FROM (SELECT * FROM catalog_automatic_values WHERE track_id IS NULL) v JOIN operations o ON o.id=v.operation_id
		WHERE release_id=$1 AND v.writer_level=1 AND o.origin->>'mode'='model_correction'`, id)
}
