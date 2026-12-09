package program

import (
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/platform/postgres/postgrestest"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

func TestPostgreSQLCatalogIndexesTrackForeignKeys(t *testing.T) {
	f := newPendingRefreshFixture(t)
	release, track := f.release(t, "外键夹具发行", "合成艺人")
	f.exec(t, `INSERT INTO tracks(id,medium_id,position,title,artist,source_root_id,relative_path,observed_at)
		SELECT md5('fk-track-'||i)::uuid,medium_id,i+2,'合成曲目','合成艺人',source_root_id,'外键夹具/'||i||'.flac',now()
		FROM tracks CROSS JOIN generate_series(1,10000) i WHERE id=$1`, track)
	device := uuid.New()
	f.exec(t, `INSERT INTO playback_devices(id,user_id,name) VALUES($1,$2,'合成设备')`, device, f.adminID)
	f.exec(t, `INSERT INTO playback_zones(id,user_id,device_id) VALUES($1,$2,$1)`, device, f.adminID)
	f.exec(t, `INSERT INTO playback_queue_entries(zone_id,entry_id,position,track_id)
		SELECT $1,gen_random_uuid(),position,id FROM tracks`, device)
	f.exec(t, `INSERT INTO artists(id,initial_name) VALUES
		(md5('fk-left')::uuid,'合成左'),(md5('fk-right')::uuid,'合成右');
		INSERT INTO artist_name_keys(id,normalization_version,normalized_key,key_hash,initial_artist_id)
		SELECT id,1,initial_name,sha256(convert_to(initial_name,'UTF8')),id FROM artists
		WHERE id IN (md5('fk-left')::uuid,md5('fk-right')::uuid)`)
	f.exec(t, `INSERT INTO artist_candidate_signals(left_key_id,right_key_id,kind,release_id,track_id,left_name,right_name)
		SELECT least(md5('fk-left')::uuid,md5('fk-right')::uuid),greatest(md5('fk-left')::uuid,md5('fk-right')::uuid),
			'album_track_one_to_one',$1,id,'合成左','合成右' FROM tracks`, release)
	postgrestest.AnalyzeSchema(t, t.Context(), f.db, "tracks", "playback_queue_entries", "artist_candidate_signals")

	for _, ref := range []struct{ table, index string }{
		{"playback_queue_entries", "playback_queue_entries_track_id_idx"},
		{"artist_candidate_signals", "artist_candidate_signals_track_id_idx"},
	} {
		t.Run(ref.table, func(t *testing.T) {
			plan, err := explainCatalogPlan(t, f.db, catalogIndexPlan{
				label: ref.table,
				query: "SELECT 1 FROM ONLY " + ref.table + " WHERE track_id=$1::uuid FOR KEY SHARE",
				args:  []any{track},
			}, true)
			requirePendingRefreshOK(t, err)
			t.Log(plan)
			if !strings.Contains(plan, ref.index) || strings.Contains(plan, "Seq Scan on "+ref.table) {
				t.Errorf("外键检查未命中 %s", ref.index)
			}
		})
	}
}
