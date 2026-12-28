package recommend

import (
	"database/sql"
	"fmt"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/testsupport"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres/postgrestest"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/playback/sonic"
	"github.com/qlqq/roomusic/backend/internal/similar"
)

type mixTrack struct {
	album, artist int
	title         string
	vector        sonic.Embedding
	// genre 是分数最高的流派标签，负数表示没有标签。
	genre int
}

// mixLibrary 是带声音分析结果的合成曲库，曲目 ID 按传入次序升序。
type mixLibrary struct {
	t    *testing.T
	db   *sql.DB
	user string
	ids  []string
}

func newMixLibrary(t *testing.T, tracks []mixTrack) *mixLibrary {
	t.Helper()
	db, err := postgres.Open(t.Context(), postgrestest.NewSchema(t, "daily_library_"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	l := &mixLibrary{t: t, db: db, user: uuid.New()}
	root := uuid.New()
	l.exec(`INSERT INTO library_roots(id,path) VALUES($1,'/synthetic/mix')`, root)
	l.exec(`INSERT INTO users(id,username,password_hash,role) VALUES($1,'listener','synthetic','user')`, l.user)
	l.exec(`UPDATE recommendation_settings SET daily_mix_enabled=true WHERE id=1`)
	media := map[int]string{}
	for i, track := range tracks {
		medium, ok := media[track.album]
		if !ok {
			medium = uuid.New()
			media[track.album] = medium
			group, release := uuid.New(), uuid.New()
			l.exec(`INSERT INTO release_groups(id) VALUES($1)`, group)
			l.exec(`INSERT INTO releases(id,group_id,title,artist,source_root_id,relative_directory,candidate_anchor,candidate_kind)
 VALUES($1,$2,$3::text,'艺人',$4,$3::text,$3::text,'ordinary_directory')`, release, group, fmt.Sprintf("album-%d", track.album), root)
			l.exec(`INSERT INTO media(id,release_id,position) VALUES($1,$2,1)`, medium, release)
		}
		id := fmt.Sprintf("00000000-0000-4000-8000-%012d", i+1)
		l.ids = append(l.ids, id)
		l.exec(`INSERT INTO tracks(id,medium_id,position,title,artist,source_root_id,relative_path,source_status,observed_at)
 VALUES($1::uuid,$2,$3,$4,$5,$6,$1::uuid::text,'present',now())`, id, medium, i+1, track.title, fmt.Sprintf("艺人 %d", track.artist), root)
		vector, err := sonic.EncodeEmbedding(track.vector)
		if err != nil {
			t.Fatal(err)
		}
		l.exec(`INSERT INTO track_embeddings(track_id,model,embedding,status) VALUES($1,$2,$3,'done')`, id, sonic.Model, vector)
		if track.genre >= 0 {
			var scores sonic.Tags
			scores[track.genre] = 1
			tags, err := sonic.EncodeTags(scores)
			if err != nil {
				t.Fatal(err)
			}
			l.exec(`UPDATE track_embeddings SET tags_version=$2,tags=$3 WHERE track_id=$1`, id, sonic.TagsVersion, tags)
		}
	}
	testsupport.RefreshFieldLayers(t, db)
	return l
}

func (l *mixLibrary) exec(query string, args ...any) {
	l.t.Helper()
	if _, err := l.db.ExecContext(l.t.Context(), query, args...); err != nil {
		l.t.Fatal(err)
	}
}

func (l *mixLibrary) count(query string, args ...any) int {
	l.t.Helper()
	var n int
	if err := l.db.QueryRowContext(l.t.Context(), query, args...).Scan(&n); err != nil {
		l.t.Fatal(err)
	}
	return n
}

func (l *mixLibrary) index() *similar.Index {
	l.t.Helper()
	var idx *similar.Index
	if err := l.sonic(nil).WithRecommendationIndex(l.t.Context(), func(current *similar.Index) error {
		idx = current
		return nil
	}); err != nil {
		l.t.Fatal(err)
	}
	return idx
}

// sonic 返回始终可用的声音索引服务，每次查询可用性时先执行 onAvailable。
func (l *mixLibrary) sonic(onAvailable func()) *similar.Service {
	return similar.New(catalog.NewStore(l.db), func() bool {
		if onAvailable != nil {
			onAvailable()
		}
		return true
	}, func(...string) {}, nil)
}

type fixedClock struct {
	wallClock
	now time.Time
}

func (c fixedClock) Now() time.Time { return c.now }

const mixDate = "2026-12-09"

func (l *mixLibrary) service(onAvailable func()) *Service {
	return New(l.db, l.sonic(onAvailable), time.UTC, fixedClock{now: time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)})
}

// distinctTracks 给出专辑、艺人和标题都不同的曲目，配额不限制选曲。
func distinctTracks(n int, change func(i int, track *mixTrack)) []mixTrack {
	tracks := make([]mixTrack, n)
	for i := range tracks {
		tracks[i] = mixTrack{album: i, artist: i, title: fmt.Sprintf("曲目 %d", i)}
		tracks[i].vector[i%4] = 1
		if change != nil {
			change(i, &tracks[i])
		}
	}
	return tracks
}
