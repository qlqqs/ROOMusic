package releasesql

const (
	// ReleaseSource 将有效视图保留为既有查询使用的 releases 别名。扫描与身份规划读基础表。
	ReleaseSource = `release_effective releases`

	ReleaseVisiblePredicate = `EXISTS (
		SELECT 1
		FROM tracks visible_tracks
		JOIN media visible_media ON visible_media.id = visible_tracks.medium_id
		WHERE visible_media.release_id = releases.id
		  AND visible_tracks.source_status = 'present'
	)`

	// ReleaseAttentionExpression 是“需要关注”：三类待处理问题的数目之和（见 issues.go）。
	ReleaseAttentionExpression = `(` + ReleaseOpenFieldIssues + ` + ` + ReleaseOpenGroupingIssue + ` + ` + ReleaseOpenMissingTracks + `)`

	AlbumTitleProjection = `coalesce((SELECT value #>> '{}' FROM catalog_field_layers WHERE release_id=releases.id AND track_id IS NULL AND field='album_title' AND shown),'')`

	releaseSummaryIdentityProjection = `releases.id::text,
		releases.title,
		` + AlbumTitleProjection + `,
		(SELECT value #>> '{}' FROM catalog_field_layers WHERE release_id=releases.id AND track_id IS NULL AND field='album_title' AND layer='model' AND valid),
		NULLIF(BTRIM(releases.edition), ''),
		releases.artist,
		NULLIF(BTRIM(releases.album_artist), ''),
		NULLIF(releases.year, 0),
		NULLIF(BTRIM(releases.source_type), ''),
		NULLIF(BTRIM(releases.media_type), ''),to_jsonb(releases.album_types)`

	ReleaseSummaryArtworkProjection = `release_artwork.storage_key,release_artwork.mime_type,release_artwork.width,release_artwork.height`
)

var ReleaseSummaryProjection = releaseSummaryIdentityProjection + `,
		(SELECT COUNT(DISTINCT present_medium.id)
		 FROM media present_medium
		 JOIN tracks present_track ON present_track.medium_id = present_medium.id
		 WHERE present_medium.release_id = releases.id
		   AND present_track.source_status = 'present'),
		(SELECT COUNT(*)
		 FROM tracks present_track
		 JOIN media present_medium ON present_medium.id = present_track.medium_id
		 WHERE present_medium.release_id = releases.id
		   AND present_track.source_status = 'present'),
		` + ReleaseAttentionExpression + `,` + ReleaseSummaryArtworkProjection + `,` + releaseSummaryArtistRefsProjection

const (
	ReleaseSummaryArtworkJoin = ` LEFT JOIN catalog_field_layers cover ON cover.release_id=releases.id AND cover.track_id IS NULL
      AND cover.field='artwork' AND cover.shown
    LEFT JOIN LATERAL (
      SELECT storage_key,mime_type,width,height FROM release_artworks WHERE storage_key=cover.value->>'ref'
      UNION ALL SELECT storage_key,mime_type,width,height FROM release_external_artworks WHERE storage_key=cover.value->>'ref'
      UNION ALL SELECT storage_key,mime,width,height FROM artist_manual_artworks WHERE storage_key=cover.value->>'ref'
      UNION ALL SELECT storage_key,mime,width,height FROM artist_external_artworks WHERE storage_key=cover.value->>'ref'
      LIMIT 1
    ) release_artwork ON true`

	// ReleaseGroupMemberOrder 是代表版本规则：先是管理员指定的默认版本（release_groups.default_release_id），
	// 再是年份最早（没有年份排最后）、创建时间、ID。第一项只有在默认版本是这个组的可见成员时才会让某一行排到最前：
	// 没有指定、指定的版本不可见或已被移出这个组时，它对所有成员都为真，等于没有指定（静默失效，回来时重新生效），
	// 所以生效条件不需要另写。
	ReleaseGroupMemberOrder = `(releases.id IS DISTINCT FROM (SELECT default_group.default_release_id FROM release_groups default_group WHERE default_group.id = releases.group_id)),
		(NULLIF(releases.year, 0) IS NULL), NULLIF(releases.year, 0), releases.created_at, releases.id`
)

// ScanFieldsJSON 取发行基础表的可修正字段的扫描值。
const ScanFieldsJSON = `jsonb_build_object('title',releases.title,'album_artist',releases.album_artist,'year',releases.year,
    'genre',releases.genres,'album_type',releases.album_types,'label',releases.label,'catalog_number',releases.catalog_number,
    'barcode',releases.barcode,'edition',releases.edition)`
