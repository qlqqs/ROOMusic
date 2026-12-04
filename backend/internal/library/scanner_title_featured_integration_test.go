package library

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/httpapi"
	"github.com/qlqq/roomusic/backend/internal/catalog/maintenance"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/library/parser/parsertest"
	"github.com/qlqq/roomusic/backend/internal/personal"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

func TestPostgreSQLScanTitleFeaturedArtist(t *testing.T) {
	const (
		artist       = "竇靖童"
		album        = "合成雲境"
		featuredPath = artist + " - " + album + " (2026)/01.flac"
		ordinaryPath = artist + " - " + album + " (2026)/02.flac"
		featured     = "雲朵 (feat. 九維)"
		ordinary     = "微风"
		splitPath    = "合成潮汐/01.flac"
		splitArtist  = "潮声 & 白帆"
	)
	f := newLibraryFixture(t)
	root := insertScannerRoot(t, f, "title-featured")
	service, logs := newIncrementalTestService(t, f)
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	if err := maintenance.Initialize(ctx, f.database); err != nil {
		t.Fatal(err)
	}
	writeFeaturedTrack := func(title string) {
		t.Helper()
		writeScanFixtureFile(t, root, featuredPath, parsertest.FLACWithAudio(t, [16]byte{1}, []byte{1, 2, 3},
			"TITLE="+title, "ARTIST="+artist, "ALBUM="+album, "TRACKNUMBER=1"))
	}
	writeFeaturedTrack("雲朵")
	writeScanFixtureFile(t, root, ordinaryPath, parsertest.FLACWithAudio(t, [16]byte{2}, []byte{4, 5, 6},
		"TITLE="+ordinary, "ARTIST="+artist, "ALBUM="+album, "TRACKNUMBER=2"))
	writeScanFixtureFile(t, root, splitPath, parsertest.FLACWithAudio(t, [16]byte{3}, []byte{7, 8, 9},
		"TITLE=潮来 (feat. 远灯)", "ARTIST="+splitArtist, "ALBUM=合成潮汐", "TRACKNUMBER=1"))
	runIncrementalTestScan(t, service, logs, root)
	if err := maintenance.Run(ctx, f.database, nil, maintenance.RunOptions{RefreshArtistResolutions: personal.RefreshArtistResolution}); err != nil {
		t.Fatal(err)
	}
	before := readIncrementalTestTracks(t, f, root)
	releaseID := before[featuredPath].ReleaseID
	layout := scanReadAlbumLayout(t, f, releaseID)

	store := catalog.NewStore(f.database)
	baseline, err := store.LoadTrackDetail(t.Context(), before[ordinaryPath].ID)
	if err != nil || baseline.Artist != artist || baseline.Title != ordinary || len(baseline.ArtistRefs) != 1 || baseline.ArtistRefs[0].Name != artist {
		t.Fatalf("对照曲目的初始投影 = %+v，err = %v", baseline, err)
	}
	assertAlbumArtist := func(t *testing.T) {
		t.Helper()
		release, err := store.LoadReleaseDetail(t.Context(), releaseID)
		if err != nil {
			t.Fatal(err)
		}
		if release.Artist != artist || release.AlbumArtist == nil || *release.AlbumArtist != artist || release.TrackCount != 2 {
			t.Errorf("发行艺人、专辑艺人或曲目数不符：%+v", release.ReleaseSummary)
		}
		assertDatabaseCount(t, f, `SELECT count(*) FROM release_field_decisions WHERE release_id=$1
			AND field_key IN ('artist','album_artist') AND selected_value=to_jsonb($2::text)
			AND selected_source='artist_distribution' AND rule_id='artist_distribution_v3' AND confidence='high'`, 2, releaseID, artist)
	}
	assertAlbumArtist(t)

	writeFeaturedTrack(featured)
	runIncrementalTestScan(t, service, logs, root)
	t.Run("release_inference_and_grouping", func(t *testing.T) {
		assertAlbumArtist(t)
		if got := scanReadAlbumLayout(t, f, releaseID); got != layout {
			t.Errorf("补全嘉宾后发行归组或曲目身份改变，扫描前 %s，扫描后 %s", layout, got)
		}
		assertDatabaseCount(t, f, `SELECT count(*) FROM releases WHERE source_root_id=$1 AND title=$2`, 1, root.ID, album)
	})
	t.Run("track_detail", func(t *testing.T) {
		userID, token := uuid.New(), identity.GenerateSessionToken()
		scanReadExec(t, f, `INSERT INTO users(id,username,password_hash,role) VALUES($1,'title-featured','test-only','user')`, userID)
		scanReadExec(t, f, `INSERT INTO sessions(token_hash,user_id,expires_at) VALUES($1,$2,now()+interval '1 hour')`, identity.HashSessionToken(token), userID)
		mux := http.NewServeMux()
		httpapi.New(f.database, identity.NewGuard(f.database, false, "http://roomusic.test"), service.dataDirectory, nil).Register(mux)
		getTrack := func(id string) catalog.ReleaseTrack {
			t.Helper()
			request := httptest.NewRequest(http.MethodGet, "http://roomusic.test/api/v1/tracks/"+id, nil)
			request.AddCookie(&http.Cookie{Name: identity.SessionCookieName, Value: token})
			response := httptest.NewRecorder()
			mux.ServeHTTP(response, request)
			var track catalog.ReleaseTrack
			if response.Code != http.StatusOK {
				t.Fatalf("曲目接口返回 %d：%s", response.Code, response.Body.String())
			}
			if err := json.Unmarshal(response.Body.Bytes(), &track); err != nil {
				t.Fatal(err)
			}
			return track
		}
		track := getTrack(before[featuredPath].ID)
		if track.Title != featured || track.Artist != artist+" feat. 九維" {
			t.Errorf("曲目接口的曲名与艺人 = %q / %q", track.Title, track.Artist)
		}
		refs := track.ArtistRefs
		hasGuest := slices.ContainsFunc(refs, func(ref catalog.ArtistRef) bool {
			return ref.Name == "九維" && uuid.Valid(ref.ArtistID) && ref.ArtistID != baseline.ArtistRefs[0].ArtistID
		})
		if len(refs) != 2 || !slices.Contains(refs, baseline.ArtistRefs[0]) || !hasGuest {
			t.Errorf("曲目接口的艺人链接 = %+v，期望各有一项指向主艺人 %q 和嘉宾九維", refs, artist)
		}
		other := getTrack(before[ordinaryPath].ID)
		if other.Title != baseline.Title || other.Artist != baseline.Artist || !slices.Equal(other.ArtistRefs, baseline.ArtistRefs) {
			t.Errorf("对照曲目的曲名、艺人或链接改变：%+v", other)
		}
	})

	tx, err := f.database.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	items, err := curation.LoadFillItems(t.Context(), tx, 2)
	if err != nil {
		t.Fatal(err)
	}
	checkArtistTags := func(t *testing.T, trackID, credit, raw string, names ...string) []curation.FillCheck {
		t.Helper()
		for _, item := range items {
			for _, release := range item.Releases {
				for _, file := range release.Files {
					if file.TrackID != trackID {
						continue
					}
					if file.ScanTags.TitleFeaturedArtist != credit || !slices.Equal(file.Tags["ARTIST"], []string{raw}) || !slices.Equal(file.Real["artist"], []string{raw}) {
						t.Fatalf("整理输入未保留补全署名与原始标签：%+v", file)
					}
					var fields []curation.FillField
					for _, name := range names {
						fields = append(fields, curation.FillField{Target: file.ID, Field: "artist", Value: name,
							Source: curation.FillCitation{File: file.ID, Tag: "ARTIST", Quote: name}})
					}
					checks := curation.CheckFillFields(item, fields)
					for _, check := range checks {
						if !check.Accepted || check.Reason != "" {
							t.Errorf("原始标签引文 %q 未通过校验：%+v", check.Source.Quote, check)
						}
					}
					return checks
				}
			}
		}
		t.Fatalf("整理输入缺少曲目 %s", trackID)
		return nil
	}
	t.Run("fill_original_artist_tag", func(t *testing.T) {
		checks := checkArtistTags(t, before[featuredPath].ID, artist+" feat. 九維", artist, artist)
		if checks[0].Different {
			t.Errorf("模型照录原始 ARTIST %q 被判为艺人修正：%+v", artist, checks[0])
		}
	})
	t.Run("fill_split_original_artist_tag", func(t *testing.T) {
		checkArtistTags(t, before[splitPath].ID, splitArtist+" feat. 远灯", splitArtist, "潮声", "白帆")
	})
}
