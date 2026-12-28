package app

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/metadata"
	"github.com/qlqq/roomusic/backend/internal/sources/musicbrainz"
)

type metricRecordedValue struct {
	value, source  string
	edition, group string
	raw            any
	before, after  json.RawMessage
}

type metricStoredLink struct {
	metricRecordedValue
	row, sourceID string
}

type metricLinkSubject struct{ kind, id string }

func metricStoredLinks(t *testing.T, app *integrationTestApplication) map[metricLinkSubject][]metricStoredLink {
	links := map[metricLinkSubject][]metricStoredLink{}
	metricReadRows(t, app, `SELECT l.id,l.object_type,l.object_id,l.source,l.external_id,
		concat_ws('/',o.origin->>'provider_kind',o.origin->>'provider',l.method),
		coalesce((SELECT x->'external_id' FROM jsonb_array_elements(o.before_state->'links') x
			WHERE x->>'object_id'=l.object_id::text AND x->>'object_type'=l.object_type AND coalesce(x->>'source',l.source)=l.source LIMIT 1),'null'::jsonb),
		coalesce((SELECT x->'external_id' FROM jsonb_array_elements(o.after_state->'links') x
			WHERE x->>'object_id'=l.object_id::text AND x->>'object_type'=l.object_type AND coalesce(x->>'source',l.source)=l.source LIMIT 1),'null'::jsonb)
		FROM external_links l LEFT JOIN operations o ON o.id=l.operation_id
		WHERE l.object_type IN ('release','release_group','release_group_match','track','artist') ORDER BY l.source,l.external_id`, func(rows *sql.Rows) {
		var key metricLinkSubject
		var link metricStoredLink
		requireCurationOK(t, rows.Scan(&link.row, &key.kind, &key.id, &link.sourceID, &link.value, &link.source, &link.before, &link.after))
		links[key] = append(links[key], link)
	})
	return links
}

func metricStoredFields(t *testing.T, app *integrationTestApplication) map[string]map[string]metricRecordedValue {
	fields := map[string]map[string]metricRecordedValue{}
	metricReadRows(t, app, `WITH vals AS (
		SELECT coalesce(a.track_id,a.release_id) id,a.field,a.value,a.operation_id op,coalesce(s.entity_id,'') edition,coalesce(g.external_id,'') group_id
		FROM catalog_automatic_values a
		LEFT JOIN release_external_values rel ON a.track_id IS NULL AND rel.release_id=a.release_id
			AND rel.field=a.field AND rel.operation_id=a.operation_id
		LEFT JOIN track_external_values tr ON tr.track_id=a.track_id AND tr.field=a.field AND tr.operation_id=a.operation_id
		LEFT JOIN external_snapshots s ON s.id=coalesce(rel.snapshot_id,tr.snapshot_id)
		LEFT JOIN operations_match_writes w ON w.operation_id=a.operation_id
		LEFT JOIN external_links g ON g.operation_id=w.match_operation_id AND g.object_id=a.release_id
			AND g.object_type='release_group_match' AND g.source='musicbrainz'
		WHERE a.writer_level IS NOT NULL OR EXISTS (SELECT FROM curation_correction_values c
			WHERE c.operation_id=a.operation_id AND coalesce(c.track_id,c.release_id)=coalesce(a.track_id,a.release_id) AND c.display_field=a.field)
	) SELECT v.id,v.field,coalesce(v.value #>> '{}','null'),v.value,v.edition,v.group_id,concat_ws('/',o.origin->>'provider_kind',o.origin->>'provider'),
		coalesce(o.before_state->'fields'->v.field->'effective', correction.before_value, 'null'::jsonb),
		coalesce(o.after_state->'fields'->v.field->'effective', correction.after_value, 'null'::jsonb)
		FROM vals v JOIN operations o ON o.id=v.op
		LEFT JOIN LATERAL (
			SELECT to_jsonb(c.before_value) before_value, to_jsonb(c.value) after_value
			FROM curation_correction_values c
			WHERE c.operation_id=v.op AND coalesce(c.track_id,c.release_id)=v.id AND c.display_field=v.field
			ORDER BY c.id DESC LIMIT 1
		) correction ON o.operation_type='model_correction' `, func(rows *sql.Rows) {
		var id, field string
		var value metricRecordedValue
		var raw json.RawMessage
		requireCurationOK(t, rows.Scan(&id, &field, &value.value, &raw, &value.edition, &value.group, &value.source, &value.before, &value.after))
		requireCurationOK(t, json.Unmarshal(raw, &value.raw))
		if fields[id] == nil {
			fields[id] = map[string]metricRecordedValue{}
		}
		fields[id][field] = value
	})
	return fields
}

// 评分以样本标注的发行号与录音号定位原文。具体版本可以保存其中所有外部字段，即使扫描值占据显示层。
func metricSnapshotValues(t *testing.T, app *integrationTestApplication, edition string) map[string]map[string]any {
	t.Helper()
	if edition == "" {
		return nil
	}
	var raw json.RawMessage
	err := app.database.QueryRowContext(t.Context(), `SELECT body FROM external_snapshots
 WHERE source='musicbrainz' AND entity_type='release' AND entity_id=$1 ORDER BY fetched_at DESC,request LIMIT 1`, edition).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	requireCurationOK(t, err)
	var entity musicbrainz.Entity
	requireCurationOK(t, json.Unmarshal(raw, &entity))
	recordings := map[string]string{}
	for _, medium := range entity.Media {
		for _, tr := range medium.Tracks {
			if tr.Recording != nil {
				recordings[tr.ID] = tr.Recording.ID
			}
		}
	}
	rows, err := musicbrainz.ReleaseFieldValues(raw, recordings, catalog.NormalizeAlbumTypes, metadata.MissingLabelValue)
	requireCurationOK(t, err)
	values := map[string]map[string]any{}
	for _, row := range rows {
		if values[row.TrackID] == nil {
			values[row.TrackID] = map[string]any{}
		}
		var value any
		requireCurationOK(t, json.Unmarshal(row.Value, &value))
		values[row.TrackID][row.Field] = value
	}
	return values
}

func (v metricRecordedValue) matchesSnapshot(edition, field string, values map[string]any) bool {
	want, ok := values[field]
	return ok && v.edition != "" && v.edition == edition && reflect.DeepEqual(v.raw, want)
}

// 组级只核对标注的发行组可提供的公共字段。部分曲表只可补类型和首发年份。
func metricGroupFields(s metricSample, group, rule string) map[string]string {
	if group == "" {
		return nil
	}
	for _, r := range s.External.Releases {
		if r.Group != group {
			continue
		}
		fields := map[string]string{"album_types": `["Album"]`}
		if len(r.Date) >= 4 {
			fields["year"] = r.Date[:4]
		}
		if rule != "partial_subset" && rule != "partial_superset" {
			fields["title"] = r.GroupTitle
			artists := map[string]string{}
			for _, artist := range s.External.Artists {
				artists[artist.ID] = artist.Name
			}
			fields["album_artist"] = metricCreditName(artists, r.Artist, r.Credits)
		}
		return fields
	}
	return nil
}

// metricEffectiveFields 用有效值视图读取一个评分对象的必需字段，保留 SQL NULL。
func metricEffectiveFields(t *testing.T, app *integrationTestApplication, subject metricObject, fields []string) map[string]sql.NullString {
	t.Helper()
	view := "release_effective"
	if subject.kind == "track" {
		view = "track_effective"
	}
	rows, err := app.database.QueryContext(t.Context(), `
		SELECT field,to_jsonb(e)->>(CASE field WHEN 'genre' THEN 'genres' ELSE field END)
		FROM `+view+` e CROSS JOIN unnest($2::text[]) AS f(field) WHERE e.id=$1::uuid`, subject.id, fields)
	requireCurationOK(t, err)
	defer rows.Close()
	values := make(map[string]sql.NullString, len(fields))
	for rows.Next() {
		var field string
		var value sql.NullString
		requireCurationOK(t, rows.Scan(&field, &value))
		values[field] = value
	}
	requireCurationOK(t, rows.Err())
	return values
}

func metricScoreValues(t *testing.T, app *integrationTestApplication, entries []metricEntry, scores []metricScore, artists []map[string]string, groupIDs, canonical map[string]string) {
	t.Helper()
	links := metricStoredLinks(t, app)
	fields := metricStoredFields(t, app)
	family := map[string][]metricStoredLink{}
	for obj, rows := range links {
		if obj.kind == "artist" {
			family[canonical[obj.id]] = append(family[canonical[obj.id]], rows...)
		}
	}

	// 在原始对象上核对错误写入；别名通过合法合并继承对应时，读取整个家族来判断完成。
	countedLinks := map[string]string{}
	checkLinks := func(i int, obj metricLinkSubject, target, want string) {
		direct := links[obj]
		for _, link := range direct {
			if link.sourceID == "musicbrainz" && link.value == want {
				continue
			}
			owner, seen := countedLinks[link.row]
			if !seen {
				owner = entries[i].sample.ID
				countedLinks[link.row] = owner
				scores[i].WrongLinks++
			}
			expected := want
			if expected == "" {
				expected = "不建立外部对应"
			}
			scores[i].issue(metricIssue{Kind: "wrong_link", Target: target, Field: obj.kind, Expected: expected, Actual: link.value, Source: link.source, CountedFor: owner, Before: link.before, After: link.after})
		}
		available := direct
		if obj.kind == "artist" {
			available = family[canonical[obj.id]]
		}
		if want != "" && len(direct) == 0 && !slices.ContainsFunc(available, func(l metricStoredLink) bool { return l.sourceID == "musicbrainz" && l.value == want }) {
			scores[i].issue(metricIssue{Kind: "missing_link", Target: target, Field: obj.kind, Expected: want, Actual: "未建立"})
		}
	}
	checkFields := func(i int, id, target string, want map[string]string, track bool, snapshot map[string]any, group string, groupFields map[string]string) {
		actual := fields[id]
		for _, field := range slices.Sorted(maps.Keys(actual)) {
			value := actual[field]
			expected, required := want[field]
			groupValue, shared := groupFields[field]
			if required && expected == value.value || !required && (value.matchesSnapshot(entries[i].sample.Expect.Release, field, snapshot) ||
				shared && groupValue != "" && groupValue == value.value && group == value.group) {
				continue
			}
			if !required {
				expected = "保留写入前的值"
			}
			scores[i].WrongFields++
			scores[i].issue(metricIssue{Kind: "wrong_field", Target: target, Field: field, Expected: expected, Actual: value.value, Before: value.before, After: value.after, Source: value.source, CountedFor: entries[i].sample.ID})
		}
		for _, field := range slices.Sorted(maps.Keys(want)) {
			if _, written := actual[field]; !written {
				q := `SELECT to_jsonb(e)->>$2::text FROM release_effective e WHERE e.id=$1`
				if track {
					q = `SELECT to_jsonb(e)->>$2::text FROM track_effective e WHERE e.id=$1`
				}
				var effective sql.NullString
				requireCurationOK(t, app.database.QueryRowContext(t.Context(), q, id, field).Scan(&effective))
				scores[i].issue(metricIssue{Kind: "missing_field", Target: target, Field: field, Expected: want[field], Actual: effective.String})
			}
		}
	}
	for i, e := range entries {
		sample, want := e.sample.ID, e.sample.Expect
		checkLinks(i, metricLinkSubject{"release", e.release}, sample, want.Release)
		checkLinks(i, metricLinkSubject{"release_group", groupIDs[e.release]}, sample, want.Group)
		groupMatch := want.GroupMatch
		// 同时允许版本或组级时，用同一组标注核对实际降级；完整指标仍按标注的首选版本评分。
		if groupMatch == "" && slices.Contains(want.Accept, "release_group") && len(links[metricLinkSubject{"release_group_match", e.release}]) > 0 {
			groupMatch = want.Group
		}
		checkLinks(i, metricLinkSubject{"release_group_match", e.release}, sample, groupMatch)
		snapshot := metricSnapshotValues(t, app, want.Release)
		checkFields(i, e.release, sample, want.Fields, false, snapshot[""], groupMatch, metricGroupFields(e.sample, groupMatch, scores[i].Match.Rule))
		for j, id := range e.tracks {
			var recording string
			if j < len(want.Recordings) {
				recording = want.Recordings[j]
			}
			track := e.sample.Local.Tracks[j]
			title := track.Title
			if title == "" {
				title = track.File
			}
			target := fmt.Sprintf("%s/track-%02d %s", sample, j+1, title)
			checkLinks(i, metricLinkSubject{"track", id}, target, recording)
			var expected map[string]string
			if j < len(want.TrackFields) {
				expected = want.TrackFields[j]
			}
			var allowed map[string]any
			if recording != "" {
				allowed = snapshot[recording]
			}
			checkFields(i, id, target, expected, true, allowed, "", nil)
		}
		for _, name := range slices.Sorted(maps.Keys(artists[i])) {
			id := artists[i][name]
			// 最终署名经过艺人重定向，同一拼写仍以扫描时记录的本地对象追溯。
			if original := e.artists[name]; original != "" {
				id = original
			}
			checkLinks(i, metricLinkSubject{"artist", id}, sample+"/artist "+name, want.Artists[name])
		}
		for _, name := range slices.Sorted(maps.Keys(want.Artists)) {
			if artists[i][name] == "" {
				scores[i].issue(metricIssue{Kind: "missing_artist", Target: sample + "/artist " + name, Field: "artist", Expected: want.Artists[name]})
			}
		}
	}
}
