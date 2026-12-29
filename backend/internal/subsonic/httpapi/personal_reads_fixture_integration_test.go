package httpapi

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/testsupport"
	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/personal"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres/postgrestest"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/subsonic/protocol"
)

// 按语句里的固定片段归类；对照用例先确认参照写法命中片段，避免片段失效后计数恒为零。
const (
	beginStatement          = "begin"
	groupSummariesStatement = "WITH selected_groups AS MATERIALIZED"
	trackSummariesStatement = "WITH selected_tracks AS MATERIALIZED"
	playlistStatsStatement  = "WITH RECURSIVE facts AS NOT MATERIALIZED"
	playlistItemsStatement  = "FROM personal_playlist_items WHERE user_id=$1::uuid AND playlist_id=$2::uuid ORDER BY order_key ASC LIMIT"
)

type tracedStatement struct {
	sql  string
	args []any
}

// statementTrace 按次序记下连接发出的语句，包括事务的开始与结束。
type statementTrace struct{ statements []tracedStatement }

func (trace *statementTrace) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	// 连接池复用空闲连接前会发探测语句，与被测读取无关。
	if data.SQL != "-- ping" {
		trace.statements = append(trace.statements, tracedStatement{data.SQL, data.Args})
	}
	return ctx
}

func (*statementTrace) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

func (trace *statementTrace) matching(fragment string) []tracedStatement {
	var found []tracedStatement
	for _, statement := range trace.statements {
		if strings.Contains(statement.sql, fragment) {
			found = append(found, statement)
		}
	}
	return found
}

func (trace *statementTrace) count(fragment string) int { return len(trace.matching(fragment)) }

// personalReadsFixture 是隔离 schema 上的处理器：读取走带跟踪的连接，夹具写入走另一条连接。
type personalReadsFixture struct {
	t        *testing.T
	database *sql.DB
	trace    *statementTrace
	handlers *Handlers
	rootID   string
	member   identity.User
	counter  int
}

func newPersonalReadsFixture(t *testing.T) *personalReadsFixture {
	t.Helper()
	scopedURL := postgrestest.NewSchema(t, "roomusic_test_")
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	database, err := postgres.Open(ctx, scopedURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	if err := testsupport.SetArtistProjectionVersionCurrent(ctx, database); err != nil {
		t.Fatal(err)
	}
	settings, err := pgx.ParseConfig(scopedURL)
	if err != nil {
		t.Fatal(err)
	}
	trace := &statementTrace{}
	settings.Tracer = trace
	settings.RuntimeParams["jit"] = "off"
	settings.DefaultQueryExecMode = pgx.QueryExecModeDescribeExec
	traced := stdlib.OpenDB(*settings)
	t.Cleanup(func() { _ = traced.Close() })

	validUntil := time.Date(2026, 11, 5, 4, 0, 0, 0, time.UTC)
	f := &personalReadsFixture{t: t, database: database, trace: trace, rootID: uuid.New(), handlers: &Handlers{version: "test", browse: Browse{
		Catalog: catalog.NewStore(traced), Personal: personal.NewService(traced),
		DailyMixValidUntil: func() time.Time { return validUntil }, Lifecycle: context.Background(),
	}}}
	f.exec(`INSERT INTO library_roots(id,path,status,revision) VALUES($1,'/library','active',1)`, f.rootID)
	f.member = f.user()
	return f
}

func (f *personalReadsFixture) exec(statement string, args ...any) {
	f.t.Helper()
	if _, err := f.database.ExecContext(f.t.Context(), statement, args...); err != nil {
		f.t.Fatalf("执行 %q：%v", statement, err)
	}
}

func (f *personalReadsFixture) artistsReady() {
	f.t.Helper()
	f.exec(`UPDATE catalog_projection_state SET status='ready',manifest_sealed=true,published_generation=target_generation,
 published_textnorm_version=textnorm_version,published_search_projection_version=search_projection_version WHERE capability='artists'`)
}

func (f *personalReadsFixture) user() identity.User {
	f.t.Helper()
	id := uuid.New()
	user := identity.User{ID: id, Username: "user-" + id[:8], Role: "user"}
	f.exec(`INSERT INTO users(id,username,password_hash,role) VALUES($1,$2,'test-only','user')`, id, user.Username)
	return user
}

func (f *personalReadsFixture) request(user identity.User, fields ...string) *http.Request {
	values := url.Values{}
	for i := 0; i < len(fields); i += 2 {
		values.Set(fields[i], fields[i+1])
	}
	r := httptest.NewRequest(http.MethodGet, "/rest/test?"+values.Encode(), nil)
	if err := r.ParseForm(); err != nil {
		f.t.Fatal(err)
	}
	return r.WithContext(context.WithValue(r.Context(), userKey{}, user))
}

// traced 执行一次读取，返回它发出的全部语句。
func (f *personalReadsFixture) traced(read func()) *statementTrace {
	f.trace.statements = nil
	read()
	return &statementTrace{statements: f.trace.statements}
}

func (f *personalReadsFixture) encode(format string, response protocol.Response) string {
	recorder := httptest.NewRecorder()
	protocol.Write(recorder, format, f.handlers.version, http.StatusOK, response)
	return recorder.Body.String()
}

// requireSameResponse 逐字节比较新接口与参照写法的响应，返回两边各自发出的语句。
func (f *personalReadsFixture) requireSameResponse(r *http.Request, current, legacy func(*http.Request) protocol.Response, formats ...string) (protocol.Response, *statementTrace, *statementTrace) {
	f.t.Helper()
	var got, want protocol.Response
	gotTrace := f.traced(func() { got = current(r) })
	wantTrace := f.traced(func() { want = legacy(r) })
	for _, format := range formats {
		requireSameBytes(f.t, format, f.encode(format, got), f.encode(format, want))
	}
	return got, gotTrace, wantTrace
}

func requireSameBytes(t *testing.T, name, got, want string) {
	t.Helper()
	if got == want {
		return
	}
	at := 0
	for at < min(len(got), len(want)) && got[at] == want[at] {
		at++
	}
	window := func(text string) string { return text[max(0, at-120):min(len(text), at+120)] }
	t.Fatalf("%s 响应从第 %d 字节起与改前不同\n现在：%s\n改前：%s", name, at, window(got), window(want))
}

// 编号打乱后，时间相同的条目按 ID 排的次序与插入次序不同。
const fixtureIDSQL = `(%d::text||'0000000-0000-4000-8000-'||lpad(((%s)::bigint*7919%%99991)::text,12,'0'))::uuid`

const (
	groupKind = iota + 1
	releaseKind
	mediumKind
	trackKind
	artistKind
)

func fixtureIDExpr(kind int, number string) string { return fmt.Sprintf(fixtureIDSQL, kind, number) }

func fixtureID(kind, number int) string {
	return fmt.Sprintf("%d0000000-0000-4000-8000-%012d", kind, number*7919%99991)
}

// library 批量写入 albums 张专辑，每张 perAlbum 首；曲目从 1 连续编号。
// 每 40 张有一张全部缺失，其余曲目每 37 首缺一首、每 7 首没有时长；封面、流派、外部标识只有一部分有。
func (f *personalReadsFixture) library(albums, perAlbum int) {
	f.t.Helper()
	group, release, medium := fixtureIDExpr(groupKind, "i"), fixtureIDExpr(releaseKind, "i"), fixtureIDExpr(mediumKind, "i")
	track, trackMedium := fixtureIDExpr(trackKind, "n"), fixtureIDExpr(mediumKind, "(n-1)/$2::int+1")
	f.exec(`INSERT INTO release_groups(id) SELECT `+group+` FROM generate_series(1,$1::int) i`, albums)
	f.exec(`INSERT INTO releases(id,group_id,title,artist,album_artist,year,genres,source_root_id,relative_directory,candidate_anchor,candidate_kind,created_at)
 SELECT `+release+`,`+group+`,'专辑 '||i,'艺术家 '||i%50,'专辑艺人 '||i%50,1980+i%40,CASE WHEN i%3=0 THEN ARRAY['Jazz','Blues'] ELSE '{}' END,
 $2::uuid,'dir-'||i,$2::text||':v2:'||i,'ordinary_directory','2026-10-01T00:00:00Z'::timestamptz+i*interval '1 minute' FROM generate_series(1,$1::int) i`, albums, f.rootID)
	f.exec(`INSERT INTO media(id,release_id,position,title) SELECT `+medium+`,`+release+`,1,'Medium' FROM generate_series(1,$1::int) i`, albums)
	f.exec(`INSERT INTO tracks(id,medium_id,position,title,artist,disc_number,source_root_id,relative_path,source_status,observed_at,source_kind,codec,
 bit_depth,sample_rate,channels,bitrate,source_size,duration_seconds)
 SELECT `+track+`,`+trackMedium+`,(n-1)%$2::int+1,'曲目 '||n,'艺术家 '||n%50,1,$3::uuid,'track-'||n||'.flac',
 CASE WHEN ((n-1)/$2::int+1)%40=0 OR n%37=0 THEN 'missing' ELSE 'present' END,NOW(),'flac_vorbis_comment','flac',
 16,44100,2,900,1000+n,CASE WHEN n%7=0 THEN NULL ELSE 100+n%50+0.25*(n%4) END FROM generate_series(1,$1::int*$2::int) n`, albums, perAlbum, f.rootID)
	f.exec(`INSERT INTO release_artworks(release_id,content_hash,mime_type,width,height,storage_key,source_type)
 SELECT `+release+`,lpad(i::text,64,'0'),'image/jpeg',600,600,'library-'||i||'.jpg','folder' FROM generate_series(1,$1::int) i WHERE i%3=0`, albums)
	f.exec(`INSERT INTO external_links(id,source,object_type,object_id,external_id,method,confidence)
 SELECT gen_random_uuid(),'musicbrainz','release',`+release+`,gen_random_uuid()::text,'manual','certain' FROM generate_series(1,$1::int) i WHERE i%4=0`, albums)
	testsupport.RefreshFieldLayers(f.t, f.database)
}

// album 写入一张专辑和 count 首曲目，返回曲目与封面的资源 ID。
func (f *personalReadsFixture) album(count int, cover bool, status string) ([]string, string) {
	f.t.Helper()
	f.counter++
	group, release, medium, key := uuid.New(), uuid.New(), uuid.New(), ""
	f.exec(`INSERT INTO release_groups(id) VALUES($1)`, group)
	f.exec(`INSERT INTO releases(id,group_id,title,artist,source_root_id,relative_directory,candidate_anchor,candidate_kind)
 VALUES($1,$2,'封面专辑','艺术家',$3::uuid,$4,$3::text||':v2:'||$4,'ordinary_directory')`, release, group, f.rootID, fmt.Sprintf("cover-%d", f.counter))
	f.exec(`INSERT INTO media(id,release_id,position,title) VALUES($1,$2,1,'Medium')`, medium, release)
	if cover {
		key = fmt.Sprintf("cover-%d.jpg", f.counter)
		f.exec(`INSERT INTO release_artworks(release_id,content_hash,mime_type,width,height,storage_key,source_type)
 VALUES($1,$2,'image/jpeg',600,600,$3,'folder')`, release, fmt.Sprintf("%064x", 1<<20+f.counter), key)
	}
	testsupport.RefreshFieldLayers(f.t, f.database, release)
	ids := make([]string, count)
	for i := range ids {
		ids[i] = uuid.New()
	}
	f.exec(`INSERT INTO tracks(id,medium_id,position,title,artist,disc_number,source_root_id,relative_path,source_status,observed_at,source_kind,duration_seconds)
 SELECT x.id,$2::uuid,x.ord,'曲目','艺术家',1,$3::uuid,$4||'/'||x.ord||'.flac',$5,NOW(),'flac_vorbis_comment',60
 FROM unnest($1::text[]::uuid[]) WITH ORDINALITY x(id,ord)`, ids, medium, f.rootID, fmt.Sprintf("cover-%d", f.counter), status)
	return ids, key
}

func (f *personalReadsFixture) playlist(user identity.User, name string, updated time.Time, tracks []string) string {
	f.t.Helper()
	id := uuid.New()
	f.exec(`INSERT INTO personal_playlists(id,user_id,name,track_count,created_at,updated_at) VALUES($1,$2,$3,$4,'2026-11-01T00:00:00Z',$5)`,
		id, user.ID, name, len(tracks), updated)
	f.exec(`INSERT INTO personal_playlist_items(id,user_id,playlist_id,track_id,order_key,added_at)
 SELECT gen_random_uuid(),$1::uuid,$2::uuid,x.id,x.ord*4294967296,'2026-11-01T00:00:00Z' FROM unnest($3::text[]::uuid[]) WITH ORDINALITY x(id,ord)`, user.ID, id, tracks)
	return id
}
