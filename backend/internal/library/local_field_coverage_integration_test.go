package library

import (
	"fmt"
	"maps"
	"reflect"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/library/parser/parsertest"
)

func TestPostgreSQLScanLocalReleaseFieldValues(t *testing.T) {
	f := newLibraryFixture(t)
	root := insertScannerRoot(t, f, "local-release-fields")
	service, logs := newIncrementalTestService(t, f)

	write := func(track int, values ...string) {
		t.Helper()
		tags := append([]string{
			fmt.Sprintf("TITLE=Track %d", track), "ALBUM=Local Album", "ALBUMARTIST=Local Artist",
			"ARTIST=Local Artist", fmt.Sprintf("TRACKNUMBER=%d", track),
		}, values...)
		writeFixtureFile(t, root, fmt.Sprintf("Album/%02d.flac", track),
			parsertest.FLACWithAudio(t, [16]byte{byte(track)}, []byte{byte(track), 1, 2, 3}, tags...))
	}
	agreed := []string{"RELEASECOUNTRY=JP", "DATE=2024-03-14", "ORIGINALDATE=1998-09", "RELEASESTATUS=official", "LANGUAGE=jpn", "SCRIPT=Jpan"}
	for track := 1; track <= 3; track++ {
		write(track, agreed...)
	}
	runIncrementalTestScan(t, service, logs, root)
	track := readIncrementalTestTracks(t, f, root)["Album/01.flac"]
	if track.ReleaseID == "" {
		t.Fatal("缺少扫描产生的发行")
	}
	// 核对列表在外部匹配流程结束后展示扫描决定。
	scanReadExec(t, f, `INSERT INTO curation_work_states(subject,target_id,rule_version,input_digest,status)
		VALUES ('release',$1,1,'synthetic-release-fields','unmatched')`, track.ReleaseID)

	shown := map[string]string{"country": "JP", "release_date": "2024-03-14", "first_release_date": "1998-09"}
	stored := maps.Clone(shown)
	maps.Copy(stored, map[string]string{"status": "official", "language": "jpn", "script": "Jpan"})
	store := catalog.NewStore(f.database)
	issueStore := governance.NewStore(f.database)
	checkValues := func(t *testing.T, wantShown, wantStored map[string]string) {
		t.Helper()
		detail, err := store.LoadReleaseDetail(t.Context(), track.ReleaseID)
		if err != nil {
			t.Fatal(err)
		}
		for field, value := range map[string]*string{
			"country": detail.Country, "release_date": detail.ReleaseDate, "first_release_date": detail.FirstReleaseDate,
		} {
			want, exists := wantShown[field]
			if !exists {
				if value != nil {
					t.Errorf("%s 显示 %q，期望为空", field, *value)
				}
				continue
			}
			if value == nil || *value != want || detail.FieldLayers[field].Layer != "scan" {
				t.Errorf("%s 的详情值 = %v、来源 = %q，期望扫描值 %q", field, value, detail.FieldLayers[field].Layer, want)
			}
			assertDatabaseCount(t, f, `SELECT count(*) FROM catalog_field_layers
				WHERE release_id=$1 AND track_id IS NULL AND field=$2 AND value=to_jsonb($3::text) AND layer='scan' AND valid AND shown`,
				1, track.ReleaseID, field, want)
		}
		assertDatabaseCount(t, f, `SELECT count(*) FROM release_scan_values WHERE release_id=$1`, len(wantStored), track.ReleaseID)
		for field, want := range wantStored {
			assertDatabaseCount(t, f, `SELECT count(*) FROM release_scan_values
				WHERE release_id=$1 AND field=$2 AND value=to_jsonb($3::text)`, 1, track.ReleaseID, field, want)
		}
		for _, table := range []string{"catalog_layer_values", "catalog_field_layers"} {
			assertDatabaseCount(t, f, `SELECT count(*) FROM `+table+` WHERE release_id=$1 AND track_id IS NULL
				AND field IN ('status','language','script')`, 0, track.ReleaseID)
		}
	}
	checkIssues := func(t *testing.T, reason string) {
		t.Helper()
		issues, err := issueStore.LoadReleaseIssues(t.Context(), track.ReleaseID)
		if err != nil {
			t.Fatal(err)
		}
		got := make(map[string]string)
		for _, issue := range issues.Fields {
			if _, included := shown[issue.Field]; included && issue.Kind == "uncertain" && issue.ReasonCode != nil {
				got[issue.Field] = *issue.ReasonCode
			}
		}
		want := make(map[string]string)
		if reason != "" {
			for field := range shown {
				want[field] = reason
			}
			assertDatabaseCount(t, f, `SELECT count(*) FROM release_field_decisions WHERE release_id=$1
				AND field_key IN ('country','release_date','first_release_date') AND action='uncertain_apply' AND reason=$2`,
				len(want), track.ReleaseID, reason)
		}
		if !maps.Equal(got, want) {
			t.Errorf("发行字段“拿不准” = %v，期望 %v（实际问题 %+v）", got, want, issues.Fields)
		}
	}

	t.Run("标签一致直接显示", func(t *testing.T) {
		checkValues(t, shown, stored)
		checkIssues(t, "")
	})
	t.Run("多数值显示且进入拿不准", func(t *testing.T) {
		write(3, "RELEASECOUNTRY=GB", "DATE=2024-04", "ORIGINALDATE=1997", "RELEASESTATUS=official", "LANGUAGE=jpn", "SCRIPT=Jpan")
		runIncrementalTestScan(t, service, logs, root)
		checkValues(t, shown, stored)
		checkIssues(t, "inconsistent_candidates")
	})
	t.Run("平票清除旧值并保留拿不准", func(t *testing.T) {
		write(2, "DATE=2024", "RELEASESTATUS=official", "LANGUAGE=jpn", "SCRIPT=Jpan")
		write(3, "RELEASECOUNTRY=GB", "DATE=2024-04", "ORIGINALDATE=1997", "RELEASESTATUS=official", "LANGUAGE=jpn", "SCRIPT=Jpan")
		runIncrementalTestScan(t, service, logs, root)
		checkValues(t, nil, map[string]string{"status": "official", "language": "jpn", "script": "Jpan"})
		checkIssues(t, "tied_candidates")
	})
}

func TestPostgreSQLScanLocalMediumTitles(t *testing.T) {
	f := newLibraryFixture(t)
	root := insertScannerRoot(t, f, "local-medium-titles")
	service, logs := newIncrementalTestService(t, f)
	for i, tc := range []struct {
		folder, key, title string
		disc, track        int
	}{
		{"Disc 1 - Directory Title", "TSST", "Overridden Tag Title", 1, 1},
		{"Disc 1 - Directory Title", "DISCSUBTITLE", "Overridden Tag Title", 1, 2},
		{"CD2", "TSST", "Shared Tag Title", 2, 1},
		{"CD2", "DISCSUBTITLE", "Shared Tag Title", 2, 2},
		{"CD3", "TSST", "Conflicting Title A", 3, 1},
		{"CD3", "DISCSUBTITLE", "Conflicting Title B", 3, 2},
	} {
		path := fmt.Sprintf("Album/%s/%02d.flac", tc.folder, tc.track)
		writeFixtureFile(t, root, path, parsertest.FLACWithAudio(t, [16]byte{byte(i + 1)}, []byte{byte(i), 1, 2, 3},
			fmt.Sprintf("TITLE=Song %d", i+1), "ALBUM=Local Album", "ARTIST=Local Artist", "ALBUMARTIST=Local Artist",
			fmt.Sprintf("DISCNUMBER=%d/3", tc.disc), fmt.Sprintf("TRACKNUMBER=%d/2", tc.track), tc.key+"="+tc.title))
	}
	runIncrementalTestScan(t, service, logs, root)
	release := readIncrementalTestTracks(t, f, root)["Album/CD2/01.flac"].ReleaseID
	if release == "" {
		t.Fatal("缺少扫描产生的多碟发行")
	}
	detail, err := catalog.NewStore(f.database).LoadReleaseDetail(t.Context(), release)
	if err != nil {
		t.Fatal(err)
	}
	type medium struct {
		position int
		tracks   int
		title    string
	}
	got := make([]medium, 0, len(detail.Media))
	for _, disc := range detail.Media {
		got = append(got, medium{disc.Position, len(disc.Tracks), disc.Title})
	}
	want := []medium{{1, 2, "Directory Title"}, {2, 2, "Shared Tag Title"}, {3, 2, "Medium"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("多碟发行的介质 = %+v，期望 %+v", got, want)
	}
}
