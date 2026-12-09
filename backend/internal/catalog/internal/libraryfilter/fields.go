// Package libraryfilter 将管家字段白名单与比较规则编译为目录查询。
package libraryfilter

import (
	"slices"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/catalog/internal/releasesql"
)

type field struct {
	kind, expression string
	enum             []string
	admin            bool
}

// shown 只接收本包声明的对象、字段和列；查询只取该字段唯一的显示行。
func shown(track bool, name, column string) string {
	owner := "release_id=releases.id AND track_id IS NULL"
	if track {
		owner = "track_id=t.id"
	}
	return "(SELECT " + column + " FROM catalog_field_layers WHERE " + owner + " AND shown AND field='" + name + "')"
}

func releaseText(name string) string { return shown(false, name, "value #>> '{}'") }
func trackText(name string) string   { return shown(true, name, "value #>> '{}'") }
func listValue(track bool, name string) string {
	return "ARRAY(SELECT jsonb_array_elements_text(NULLIF(" + shown(track, name, "value") + ",'null'::jsonb)))"
}

var (
	ReleaseTitle  = "coalesce(" + releaseText("title") + ",'')"
	AlbumTitle    = "coalesce(" + shown(false, "album_title", "coalesce(value #>> '{}','')") + "," + ReleaseTitle + ")"
	AlbumArtist   = releaseText("album_artist")
	ReleaseArtist = "coalesce(" + shown(false, "album_artist", "CASE WHEN layer<>'scan' THEN coalesce(value #>> '{}','') END") + ",releases.artist)"
	ReleaseYear   = "nullif(" + releaseText("year") + "::integer,0)"
	TrackTitle    = "coalesce(" + trackText("title") + ",'')"
	TrackArtist   = "coalesce(" + trackText("artist") + ",'')"
	TrackDisc     = "coalesce(" + trackText("disc_number") + "::integer,m.position)"
	TrackNumber   = "coalesce(" + shown(true, "track_number", "CASE WHEN pg_input_is_valid(value #>> '{}','integer') THEN (value #>> '{}')::integer END") + ",t.position)"
)

const latestScanAdded = `EXISTS(SELECT FROM scan_added_releases a WHERE a.release_id=releases.id
 AND a.scan_run_id=(SELECT id FROM scan_runs WHERE status='succeeded' ORDER BY finished_at DESC,id DESC LIMIT 1))`

// release_group_match 记录该版本只匹配到组；组本身的外部身份由同组版本共享。
const mbMatch = `coalesce((SELECT CASE l.object_type WHEN 'release' THEN 'release' ELSE 'release_group' END
 FROM external_links l WHERE l.source='musicbrainz' AND l.object_id=releases.id
 AND l.object_type IN ('release','release_group_match') ORDER BY l.object_type LIMIT 1),'none')`

var fields = func() map[string]field {
	f := map[string]field{
		"album.title":             {kind: "text", expression: AlbumTitle},
		"album.artist":            {kind: "text", expression: "coalesce(nullif(btrim(" + AlbumArtist + "),'')," + ReleaseArtist + ")"},
		"album.genre":             {kind: "list", expression: listValue(false, "genre")},
		"album.year":              {kind: "number", expression: ReleaseYear},
		"album.label":             {kind: "text", expression: releaseText("label")},
		"album.catalog_number":    {kind: "text", expression: releaseText("catalog_number")},
		"album.barcode":           {kind: "text", expression: releaseText("barcode")},
		"album.types":             {kind: "list", expression: listValue(false, "album_types")},
		"album.media_type":        {kind: "text", expression: releaseText("media_type")},
		"album.added_at":          {kind: "time", expression: "releases.created_at"},
		"album.latest_scan_added": {kind: "bool", expression: latestScanAdded, admin: true},
		"album.mb_match":          {kind: "enum", expression: mbMatch, enum: []string{"release", "release_group", "none"}, admin: true},
		"track.title":             {kind: "text", expression: TrackTitle},
		"track.artist":            {kind: "text", expression: TrackArtist},
		"track.artist_link": {kind: "list", expression: `ARRAY(SELECT p.effective_display_name FROM artist_effective_credits c
 JOIN artist_profiles p ON p.artist_id=c.artist_id WHERE c.track_id=t.id AND c.role='track_artist' AND ` + releasesql.ArtistRefsReady + `
 GROUP BY c.artist_id,p.effective_display_name ORDER BY min(c.position),c.artist_id)`},
		"track.number":   {kind: "number", expression: TrackNumber},
		"track.disc":     {kind: "number", expression: TrackDisc},
		"track.duration": {kind: "number", expression: "(SELECT duration_seconds FROM track_display_durations WHERE track_id=t.id AND duration_seconds>0 AND duration_seconds<'Infinity'::float8)"},
		"track.isrc":     {kind: "list", expression: listValue(true, "isrc")},
	}
	for prefix, names := range map[string]string{
		"album": "title album_artist year genre label catalog_number barcode edition album_types media_type source_type artwork country",
		"track": "title artist track_number disc_number duration_ms isrc works role_credits",
	} {
		for _, name := range strings.Fields(names) {
			expr := shown(prefix == "track", name, `CASE WHEN value NOT IN ('null'::jsonb,'""'::jsonb,'[]'::jsonb) THEN layer END`)
			f[prefix+".source."+name] = field{kind: "enum", expression: expr, enum: []string{"manual", "model", "scan", "external", "program"}, admin: true}
		}
	}
	return f
}()

func Fields(tracks bool) []string {
	var names []string
	for name := range fields {
		if tracks || strings.HasPrefix(name, "album.") {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names
}
