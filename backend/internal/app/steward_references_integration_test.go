package app

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/platform/config"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	stewardapi "github.com/qlqq/roomusic/backend/internal/steward/httpapi"
)

const stewardReferencesURL = "/api/v1/me/steward/references"
const stewardReferencesSamples = "steward/references"

func TestPostgreSQLStewardReferenceAPISamples(t *testing.T) {
	var requests atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/musicbrainz/") || strings.HasPrefix(r.URL.Path, "/coverartarchive/") {
			requests.Add(1)
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(upstream.Close)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	app := newConfiguredIntegrationTestApplication(t, logger, config.Server{UpstreamMockURL: upstream.URL})
	member, other, admin := app.createUser(t, "user"), app.createUser(t, "user"), app.createUser(t, "admin")
	newRequest := func(body any) *httptest.ResponseRecorder {
		return app.request(t, http.MethodPost, stewardReferencesURL, body, &member, map[string]string{"X-Request-ID": sampleRequestID})
	}
	recorder := newAPISampleRecorder(t, app)
	recorder.scope = stewardReferencesSamples
	for _, secret := range []string{member.token, other.token, admin.token, app.dataDirectory, upstream.URL} {
		recorder.forbid(secret)
	}

	const title, artist, missingArtist = "合成专辑", "合成艺人", "失联艺人"
	root := searchRoot(t, app)
	visible := insertSearchRelease(t, app, root, groupedRelease{title: title, artist: artist, year: 2024, tracks: []string{"present"}})
	hidden := insertSearchRelease(t, app, root, groupedRelease{title: "不可见专辑", artist: missingArtist, tracks: []string{"missing"}})
	track := visible.trackIDs[0]
	edition, label, country := "合成首版", "合成厂牌", "JP"
	const cover = "references-cover.png"
	mustExec(t, app, `UPDATE releases SET album_artist=artist,edition=$2,label=$3,media_type='CD' WHERE id=$1`, visible.releaseID, edition, label)
	mustExec(t, app, `UPDATE tracks SET title='合成曲目',duration_seconds=123.5 WHERE id=$1`, track)
	mustExec(t, app, `INSERT INTO release_artworks(release_id,content_hash,mime_type,width,height,storage_key,source_type)
		VALUES($1,repeat('a',64),'image/png',300,300,$2,'embedded')`, visible.releaseID, cover)
	refreshFixtureLayers(t, app, visible.releaseID, hidden.releaseID)
	correction := app.request(t, http.MethodPatch, "/api/v1/releases/"+visible.releaseID+"/corrections",
		correctionBody(1, map[string]any{"country": setChange(country)}), &admin, idempotencyHeader(uuid.New()))
	if correction.Code != http.StatusOK {
		t.Fatalf("准备合成版本地区：HTTP %d，%s", correction.Code, correction.Body)
	}
	publishSearch(t, app)
	const artistByName = `SELECT id::text FROM artists WHERE initial_name=$1`
	artistID := programString(t, app, artistByName, artist)
	hiddenArtistID := programString(t, app, artistByName, missingArtist)
	playlist := (&personalFixture{t: t, app: app, user: member}).create("我的合成歌单", []string{track})
	otherPlaylist := (&personalFixture{t: t, app: app, user: other}).create("其他成员的歌单", []string{track})
	mbid, unknown := uuid.New(), uuid.New()
	const externalCover = "cached-external-cover.png"
	seedStewardReferenceSnapshots(t, app, admin.id, visible.releaseID, mbid, unknown, externalCover)

	request := stewardapi.ReferenceRequest{
		Albums: []string{strings.ToUpper(visible.groupID), visible.groupID}, Releases: []string{visible.releaseID},
		Tracks: []string{track}, Artists: []string{artistID}, Playlists: []string{playlist.ID}, ExternalReleases: []string{mbid},
	}
	var (
		year     = 2024
		duration = 123.5
		date     = "2024-05-06"
		image    = stewardapi.ReferenceArtwork{ResourceID: cover, MIME: "image/png", Width: 300, Height: 300}
	)
	want := stewardapi.ReferenceResponse{
		Albums: map[string]stewardapi.AlbumReference{visible.groupID: {
			ID: visible.groupID, Title: title, AlbumArtist: artist, Year: &year, ReleaseCount: 1,
			RepresentativeReleaseID: visible.releaseID, Formats: []string{"CD"}, Artwork: &image,
		}},
		Releases: map[string]stewardapi.ReleaseReference{visible.releaseID: {
			ID: visible.releaseID, GroupID: visible.groupID, Title: title, Edition: &edition, Year: &year,
			Country: &country, Label: &label, Formats: []string{"CD"}, TrackCount: 1, Artwork: &image,
		}},
		Tracks: map[string]stewardapi.TrackReference{track: {
			ID: track, Title: "合成曲目", Artist: artist, GroupID: visible.groupID, ReleaseID: visible.releaseID, DurationSeconds: &duration, Artwork: &image,
		}},
		Artists: map[string]stewardapi.ArtistReference{artistID: {ID: artistID, Name: artist, AlbumCount: 1}},
		Playlists: map[string]stewardapi.PlaylistReference{playlist.ID: {
			ID: playlist.ID, Name: "我的合成歌单", TrackCount: 1, Artworks: []stewardapi.ReferenceArtwork{image},
		}},
		ExternalReleases: map[string]stewardapi.ExternalReleaseReference{mbid: {
			MBID: mbid, Title: "缓存中的外部发行", Artist: "甲与乙", Date: &date, Country: "JP", Label: "厂牌甲 / 厂牌乙",
			TrackCount: 5, Formats: []string{"CD", "Vinyl"}, URL: "https://musicbrainz.org/release/" + mbid,
			Artwork: &stewardapi.ReferenceArtwork{ResourceID: externalCover, MIME: "image/png", Width: 240, Height: 200},
		}},
	}
	full := newRequest(request)
	requireStewardReferenceSummary(t, full, want)
	localIDs := []string{visible.groupID, visible.releaseID, track}
	recorder.record(stewardReferencesSamples+"/full", full, http.StatusOK, localIDs...)

	request.Albums = append(request.Albums, hidden.groupID, unknown)
	request.Releases = append(request.Releases, hidden.releaseID, unknown)
	request.Tracks = append(request.Tracks, hidden.trackIDs[0], unknown)
	request.Artists = []string{hiddenArtistID, unknown}
	request.Playlists = []string{otherPlaylist.ID, unknown}
	request.ExternalReleases = []string{unknown}
	clear(want.Artists)
	clear(want.Playlists)
	clear(want.ExternalReleases)
	partial := newRequest(request)
	requireStewardReferenceSummary(t, partial, want)
	recorder.record(stewardReferencesSamples+"/partial", partial, http.StatusOK, localIDs...)

	emptyBody := map[string][]string{"albums": {}, "releases": {}, "tracks": {}, "artists": {}, "playlists": {}, "external_releases": {}}
	empty := newRequest(emptyBody)
	clear(want.Albums)
	clear(want.Releases)
	clear(want.Tracks)
	requireStewardReferenceSummary(t, empty, want)
	recorder.record(stewardReferencesSamples+"/empty", empty, http.StatusOK)
	requireStewardReferenceSummary(t, newRequest(map[string]any{}), want)

	invalid := newRequest(map[string][]string{"albums": {"invalid"}})
	requireAPIError(t, invalid, http.StatusBadRequest, "invalid_request")
	recorder.record(stewardReferencesSamples+"/invalid", invalid, http.StatusBadRequest)
	if got := requests.Load(); got != 0 {
		t.Errorf("引用摘要命中或缺失时应只读缓存，实际发出 %d 次外部资料请求", got)
	}
	if got := countRows(t, app, `SELECT count(*) FROM external_snapshots`); got != 4 {
		t.Errorf("引用摘要改变了外部快照数，实际 %d，期望 4", got)
	}
	recorder.finish()
}

func requireStewardReferenceSummary(t *testing.T, response *httptest.ResponseRecorder, want stewardapi.ReferenceResponse) {
	t.Helper()
	personalOK(t, response, http.StatusOK)
	var got stewardapi.ReferenceResponse
	decoder := json.NewDecoder(bytes.NewReader(response.Body.Bytes()))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&got); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		expected, err := json.Marshal(want)
		if err != nil {
			t.Fatal(err)
		}
		t.Fatalf("摘要实际 %s\n期望 %s", response.Body, expected)
	}
}

func seedStewardReferenceSnapshots(t *testing.T, app *integrationTestApplication, actor, release, mbid, unknown, cover string) {
	t.Helper()
	mustExec(t, app, `INSERT INTO curation_source_settings(source,enabled,updated_by) VALUES('musicbrainz',true,$1)
		ON CONFLICT (source) DO UPDATE SET enabled=true,updated_by=EXCLUDED.updated_by`, actor)
	latest := fmt.Sprintf(`{"id":%q,"title":"缓存中的外部发行","date":"2024-05-06","country":"JP",
		"artist-credit":[{"name":"甲","joinphrase":"与"},{"artist":{"name":"乙"}}],
		"label-info":[{"label":{"name":"厂牌甲"}},{"label":{"name":"厂牌甲"}},{"label":{"name":"厂牌乙"}}],
		"media":[{"format":"CD","track-count":3},{"format":"CD","tracks":[{}]},{"format":"Vinyl","tracks":[{}]}]}`, mbid)
	mustExec(t, app, `INSERT INTO external_snapshots(source,entity_type,entity_id,request,body,fetched_at) VALUES
		('musicbrainz','release',$1,'/old',jsonb_build_object('id',$1::text,'title','旧快照'),'2026-01-01'),
		('musicbrainz','release',$1,'/new',$2::jsonb,'2026-01-02'),
		('musicbrainz','recording',$1,'/recording',jsonb_build_object('id',$1::text,'title','同编号录音'),'2026-01-03'),
		('another-source','release',$3,'/other',jsonb_build_object('id',$3::text,'title','其他来源'),'2026-01-03')`, mbid, latest, unknown)
	operationID := uuid.New()
	mustExec(t, app, `INSERT INTO operations(id,actor_id,operation_type,target_type,target_id,idempotency_key,fingerprint,
		expected_revision,result_revision,before_state,after_state,response,request_id)
		VALUES($1,$2,'release_external_artwork','release',$3,$4,'reference-cover-fixture',2,3,'{}','{}','{}',$5)`,
		operationID, actor, release, uuid.New(), sampleRequestID)
	mustExec(t, app, `INSERT INTO release_external_artworks(release_id,content_hash,mime_type,width,height,storage_key,source,external_id,operation_id)
		VALUES($1,repeat('b',64),'image/png',240,200,$2,'coverartarchive',$3,$4)`, release, cover, mbid, operationID)
}

func TestPostgreSQLStewardReferenceAPIValidation(t *testing.T) {
	app := newIntegrationTestApplication(t)
	member, admin := app.createUser(t, "user"), app.createUser(t, "admin")
	call := func(t *testing.T, body any, user *integrationTestUser, origin string) *httptest.ResponseRecorder {
		return app.request(t, http.MethodPost, stewardReferencesURL, body, user, map[string]string{"X-Request-ID": sampleRequestID, "Origin": origin})
	}
	ids := make([]string, 51)
	for i := range ids {
		ids[i] = fmt.Sprintf("abcd0000-0000-4000-8000-%012d", i+1)
	}
	maximum := make(map[string][]string)
	for _, kind := range []string{"albums", "releases", "tracks", "artists", "playlists", "external_releases"} {
		maximum[kind] = append([]string{strings.ToUpper(ids[0])}, ids[:50]...)
		t.Run(kind, func(t *testing.T) {
			requireAPIError(t, call(t, map[string][]string{kind: ids}, &member, app.origin), http.StatusBadRequest, "invalid_request")
			requireAPIError(t, call(t, map[string][]string{kind: {"not-a-uuid"}}, &member, app.origin), http.StatusBadRequest, "invalid_request")
		})
	}
	t.Run("50_distinct_per_kind", func(t *testing.T) {
		personalOK(t, call(t, maximum, &member, app.origin), http.StatusOK)
	})
	t.Run("unknown_field", func(t *testing.T) {
		response := call(t, map[string][]string{"album": {ids[0]}}, &member, app.origin)
		requireAPIError(t, response, http.StatusBadRequest, "invalid_request")
	})
	t.Run("guards", func(t *testing.T) {
		body := map[string]any{}
		requireAPIError(t, call(t, body, nil, app.origin), http.StatusUnauthorized, "unauthorized")
		requireAPIError(t, call(t, body, &member, "http://other.example"), http.StatusForbidden, "origin_forbidden")
		settings := app.request(t, http.MethodPut, "/api/v1/admin/steward/settings", map[string]bool{"members_enabled": false}, &admin, nil)
		personalOK(t, settings, http.StatusOK)
		requireAPIError(t, call(t, body, &member, app.origin), http.StatusForbidden, "steward_disabled")
		personalOK(t, call(t, body, &admin, app.origin), http.StatusOK)
	})
}
