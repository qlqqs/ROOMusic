package ingest

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog/internal/projections"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

type projectionAlbum struct {
	id           string
	tracks       []string
	observations []SourceObservation
	decide       func(*OrganizedCandidate)
	bind         func(*sql.Tx, string) error
}

func newProjectionAlbum(directory string, n int) *projectionAlbum {
	a := &projectionAlbum{}
	for i := 1; i <= n; i++ {
		o := observation(fmt.Sprintf("%s/%02d.flac", directory, i), fmt.Sprintf("Song %02d", i), i)
		o.Directory, o.Album, o.AlbumArtist = directory, directory, o.Artist
		a.observations = append(a.observations, o)
	}
	return a
}

type projectionFixture struct {
	*testing.T
	db   *sql.DB
	root string
}

func newProjectionFixture(t *testing.T) *projectionFixture {
	t.Helper()
	db := feedbackDB(t)
	feedbackExec(t, db, `UPDATE catalog_projection_state SET published_generation=target_generation,
		manifest_sealed=true,status='ready'`)
	return &projectionFixture{t, db, feedbackRoot(t, db)}
}

type projectionReader interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func projectionStrings(t *testing.T, db projectionReader, query string, args ...any) []string {
	t.Helper()
	rows, err := db.QueryContext(t.Context(), query, args...)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var value string
		if err := rows.Scan(&value); err != nil {
			t.Fatal(err)
		}
		out = append(out, value)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// 参照与实际发布共用保存后的来源和归属。艺人可能由两次发布各自新建，以初始名和拼写比较关联。
func projectionBusinessRows(t *testing.T, db projectionReader) []string {
	t.Helper()
	return projectionStrings(t, db, `SELECT jsonb_build_array(kind,row)::text COLLATE "C" FROM (
	SELECT 'field' kind,to_jsonb(f) AS row FROM catalog_field_layers f
	UNION ALL SELECT 'attention',to_jsonb(i)-'detected_at' FROM catalog_attention_items i
	UNION ALL SELECT 'fact',jsonb_build_array(c.release_id,c.track_id,c.role,c.position,c.layer,n.spelling)
		FROM artist_credits c JOIN artist_names n ON n.id=c.name_id
	UNION ALL SELECT 'credit',jsonb_build_array(c.release_id,c.track_id,c.role,c.position,n.spelling,a.initial_name)
		FROM artist_effective_credits c JOIN artist_names n ON n.id=c.name_id JOIN artists a ON a.id=c.artist_id
	UNION ALL SELECT 'profile',(to_jsonb(p)-'artist_id'-'version')||jsonb_build_object('artist',a.initial_name)
		FROM artist_profiles p JOIN artists a ON a.id=p.artist_id
	UNION ALL SELECT 'name',(to_jsonb(s)-ARRAY['id','artist_id','name_id','source_artist_id'])||
		jsonb_build_object('artist',a.initial_name,'spelling',n.spelling,'source_artist',src.initial_name)
		FROM artist_search_names s JOIN artists a ON a.id=s.artist_id LEFT JOIN artist_names n ON n.id=s.name_id
		LEFT JOIN artists src ON src.id=s.source_artist_id
	UNION ALL SELECT 'candidate',jsonb_build_array(release_id,track_id,kind,
		CASE role WHEN 'album_artist' THEN left_name ELSE right_name END,
		CASE role WHEN 'album_artist' THEN right_name ELSE left_name END) FROM artist_candidate_signals
	UNION ALL SELECT 'search',to_jsonb(v)-'id' FROM catalog_search_values v
	UNION ALL SELECT 'sort',jsonb_build_array(subject_kind,subject_id,search_title,search_applied_generation,
		search_applied_input_revision=input_revision) FROM catalog_projection_subject_state
	UNION ALL SELECT 'visible_track',jsonb_build_array(t.id,m.release_id,m.position,t.source_status)
		FROM tracks t JOIN media m ON m.id=t.medium_id
	UNION ALL SELECT 'visible_search',jsonb_build_array(v.field,v.original_value,v.release_id,v.track_id)
		FROM catalog_search_values v WHERE EXISTS (SELECT FROM tracks t JOIN media m ON m.id=t.medium_id
			WHERE t.source_status='present' AND (t.id=v.track_id OR m.release_id=v.release_id))
	) rows ORDER BY 1`)
}

func (f *projectionFixture) full(tx *sql.Tx) {
	f.Helper()
	ids := projectionStrings(f.T, tx, `SELECT id::text FROM releases ORDER BY id`)
	tracks := projectionStrings(f.T, tx, `SELECT id::text FROM tracks ORDER BY id`)
	if err := projections.Refresh(f.Context(), tx, projections.Changes{Releases: ids, ArtistReleases: ids, SearchReleases: ids, SearchTracks: tracks}); err != nil {
		f.Fatal(err)
	}
}

func (f *projectionFixture) publishSetup() {
	f.Helper()
	tx, err := f.db.BeginTx(f.Context(), nil)
	if err != nil {
		f.Fatal(err)
	}
	defer tx.Rollback()
	f.full(tx)
	if err := tx.Commit(); err != nil {
		f.Fatal(err)
	}
}

func (f *projectionFixture) prepare(albums ...*projectionAlbum) *CandidateBatch {
	f.Helper()
	scan := feedbackRun(f.T, f.db)
	inputs := make([]BatchCandidate, len(albums))
	for i, a := range albums {
		c := feedbackCandidate(f.T, f.db, scan, f.root, a.id, a.tracks, a.observations...)
		if a.decide != nil {
			a.decide(&c)
		}
		inputs[i].CandidateWrite = PrepareCandidate(c, nil)
	}
	b, err := BeginCandidateBatch(f.Context(), f.db, scan, f.root, nil, inputs)
	if err != nil {
		f.Fatal(err)
	}
	f.Cleanup(b.Rollback)
	return b
}

func (f *projectionFixture) finish(b *CandidateBatch) {
	f.Helper()
	feedbackExec(f.T, b.tx, "SAVEPOINT full_reference")
	f.full(b.tx)
	want := projectionBusinessRows(f.T, b.tx)
	feedbackExec(f.T, b.tx, "ROLLBACK TO SAVEPOINT full_reference")
	if err := b.Finish(f.Context()); err != nil {
		f.Fatal(err)
	}
	got := projectionBusinessRows(f.T, f.db)
	if !slices.Equal(got, want) {
		for i := range min(len(got), len(want)) {
			if got[i] != want[i] {
				f.Errorf("投影共 %d 行，全刷 %d 行，首处差异\n按变化 %s\n全刷 %s", len(got), len(want), got[i], want[i])
				return
			}
		}
		f.Errorf("投影共 %d 行，全刷 %d 行", len(got), len(want))
	}
}

func (f *projectionFixture) scan(albums ...*projectionAlbum) {
	f.Helper()
	b := f.prepare(albums...)
	for i, a := range albums {
		id, err := b.Persist(f.Context(), i, a.bind)
		if err != nil {
			f.Fatalf("候选 %d：%v", i, err)
		}
		if a.id != "" && a.id != id {
			f.Fatalf("发行身份 %s，期望 %s", id, a.id)
		}
		a.id = id
		if len(a.tracks) == 0 {
			for _, o := range a.observations {
				var track string
				if err := b.tx.QueryRowContext(f.Context(), `SELECT id FROM tracks WHERE source_root_id=$1 AND relative_path=$2 AND source_status='present'`, f.root, o.RelativePath).Scan(&track); err != nil {
					f.Fatal(err)
				}
				a.tracks = append(a.tracks, track)
			}
		}
	}
	f.finish(b)
}

type projectionStamp struct {
	revision                         int
	searchIDs, fieldRows, artistRows string
}

func (f *projectionFixture) stamps() map[string]projectionStamp {
	f.Helper()
	rows, err := f.db.QueryContext(f.Context(), `SELECT subject_id::text,input_revision,
		COALESCE((SELECT string_agg(id::text,',' ORDER BY id) FROM catalog_search_values WHERE
			(subject_kind='release' AND release_id=subject_id) OR (subject_kind='track' AND track_id=subject_id)),''),
		COALESCE((SELECT string_agg(f.xmin::text,',' ORDER BY field,layer,source) FROM catalog_field_layers f
			WHERE (subject_kind='release' AND release_id=subject_id AND track_id IS NULL) OR (subject_kind='track' AND track_id=subject_id)),''),
		COALESCE((SELECT string_agg(c.xmin::text,',' ORDER BY role,position,name_id) FROM artist_effective_credits c
			WHERE (subject_kind='release' AND release_id=subject_id) OR (subject_kind='track' AND track_id=subject_id)),'')
		FROM catalog_projection_subject_state`)
	if err != nil {
		f.Fatal(err)
	}
	defer rows.Close()
	out := map[string]projectionStamp{}
	for rows.Next() {
		var id string
		var s projectionStamp
		if err := rows.Scan(&id, &s.revision, &s.searchIDs, &s.fieldRows, &s.artistRows); err != nil {
			f.Fatal(err)
		}
		out[id] = s
	}
	if err := rows.Err(); err != nil {
		f.Fatal(err)
	}
	return out
}

func (f *projectionFixture) operation(kind, target string) string {
	f.Helper()
	actor, id := uuid.New(), uuid.New()
	feedbackExec(f.T, f.db, `INSERT INTO users(id,username,password_hash,role) VALUES ($1,$2,'synthetic','admin')`, actor, "user-"+actor)
	feedbackExec(f.T, f.db, `INSERT INTO operations(id,actor_id,operation_type,target_type,target_id,idempotency_key,fingerprint,
	expected_revision,result_revision,before_state,after_state,response,request_id,origin)
	VALUES ($1,$2,$3,'release',$4,$1,'fixture',1,2,'{}','{}','{}','fixture','{}')`, id, actor, kind, target)
	return id
}
