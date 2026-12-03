package catalog

import (
	"context"
	"slices"

	"github.com/qlqq/roomusic/backend/internal/catalog/internal/releasesql"
	"github.com/qlqq/roomusic/backend/internal/catalog/metadata"
	"github.com/qlqq/roomusic/backend/internal/catalog/textnorm"
)

const localAlbumName = `casefold(normalize(btrim(f.value #>> '{}'), NFKC) COLLATE pg_unicode_fast)`
const localAlbumBucket = `md5(` + localAlbumName + `)`

// 缩短后的专辑显示名也可能来自插件，程序层记录了推导时使用的字段来源。
const localAlbumInput = `f.source NOT LIKE 'plugin:%' AND (f.layer<>'program' OR NOT
 coalesce(f.evidence @? '$[*] ? (@.source starts with "plugin:")',false))`
const localAlbumField = `f.track_id IS NULL AND f.field='album_title' AND f.shown AND btrim(f.value #>> '{}')<>'' AND ` + localAlbumInput

// LocalAlbumTitleBuckets 按固定长度的摘要分页找跨入口的同名发行。指定发行时只取其当前名字。
func LocalAlbumTitleBuckets(ctx context.Context, q Queryer, ids []string, after string) ([]string, error) {
	query := `SELECT ` + localAlbumBucket + ` FROM catalog_field_layers f JOIN releases r ON r.id=f.release_id
 WHERE ` + localAlbumField + ` AND ` + localAlbumBucket + `>$1
 GROUP BY 1 HAVING count(DISTINCT r.group_id)>1 ORDER BY 1 LIMIT 100`
	var arg any = after
	if ids != nil {
		query = `SELECT DISTINCT ` + localAlbumBucket + ` FROM catalog_field_layers f
 WHERE ` + localAlbumField + ` AND f.release_id=ANY($1::uuid[]) ORDER BY 1`
		arg = ids
	}
	rows, err := q.QueryContext(ctx, query, arg)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var buckets []string
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			return nil, err
		}
		buckets = append(buckets, key)
	}
	return buckets, rows.Err()
}

type LocalAlbumName struct {
	Title, Artist string
}

type LocalAlbumMember struct {
	ID, Group, ExternalGroup, PrimaryType string
	Fixed, IdentityConflict               bool
	Tracks                                []CurationTrack
}

type localGroupStructure struct {
	external                          string
	members                           int
	manual, fixed, conflict, unstable bool
}

func (g *localGroupStructure) observeExternal(id string) {
	if id == "" {
		return
	}
	if g.external != "" && g.external != id {
		g.conflict = true
	}
	g.external = id
}

// LocalAlbumCandidates 同桶内按完整规范名和署名分开。先检查整个入口的人工决定和外部身份；
// 只为来自不同入口的同名同艺人版本读取在库曲目，顺序按加入时间、发行编号固定。
func LocalAlbumCandidates(ctx context.Context, q Queryer, bucket string) (map[LocalAlbumName][]LocalAlbumMember, error) {
	if err := textnorm.LoadEmbedded(); err != nil {
		return nil, err
	}
	rows, err := q.QueryContext(ctx, `WITH named AS MATERIALIZED (
 SELECT f.release_id,r.group_id,r.artist AS scan_artist,`+localAlbumName+` AS name
 FROM catalog_field_layers f JOIN releases r ON r.id=f.release_id JOIN curation_eligible_releases e ON e.id=r.id
 WHERE `+localAlbumField+` AND `+localAlbumBucket+`=$1 AND NOT EXISTS(SELECT FROM scan_runs WHERE status='running')),
 plugin_fields AS (
 SELECT f.release_id,f.field FROM named n JOIN catalog_field_layers f ON f.release_id=n.release_id
 WHERE f.track_id IS NULL AND f.field IN ('album_artist','album_types') AND f.shown AND NOT (`+localAlbumInput+`)),
 fallback AS (
 SELECT p.release_id,p.field,v.layer,v.value FROM plugin_fields p LEFT JOIN LATERAL (
   SELECT f.layer,f.value FROM catalog_field_layers f
   LEFT JOIN curation_identification_order o ON f.layer='external' AND o.source=f.source
   WHERE f.release_id=p.release_id AND f.track_id IS NULL AND f.field=p.field AND f.valid AND `+localAlbumInput+`
   ORDER BY f.rank,o.priority NULLS LAST,f.source COLLATE "C" LIMIT 1
 ) v ON true)
 SELECT releases.id,releases.group_id,coalesce(n.name,''),
 CASE WHEN aa.release_id IS NULL THEN coalesce(nullif(releases.album_artist,''),releases.artist,'')
 ELSE coalesce(nullif(aa.value #>> '{}',''),CASE WHEN aa.layer IS NULL OR aa.layer='scan' THEN n.scan_artist END,'') END,
 coalesce((SELECT lower(btrim(typ)) FROM unnest(CASE WHEN atyp.release_id IS NULL THEN releases.album_types
 ELSE ARRAY(SELECT jsonb_array_elements_text(nullif(atyp.value,'null'))) END) typ
 WHERE lower(btrim(typ)) IN ('album','ep','single','broadcast','other') LIMIT 1),''),
 coalesce(rg.external_group_id,''),coalesce(gm.external_id,''),coalesce(gl.external_id,''),rl.object_id IS NOT NULL,
 `+releasesql.SavedAlbumGroup+`,
 stable.id IS NULL AND EXISTS(SELECT FROM curation_eligible_releases e WHERE e.id=releases.id),
 coalesce((SELECT CASE WHEN o.origin->>'source'='curation' AND NOT o.origin ? 'confirmed_by' THEN 'curation' ELSE 'manual' END
   FROM operations o WHERE o.operation_type='release_group_change' AND o.target_type='release' AND o.target_id=releases.id
   AND NOT EXISTS(SELECT FROM operations u WHERE u.reverts_operation_id=o.id) ORDER BY o.result_revision DESC LIMIT 1),'')
 FROM (SELECT DISTINCT group_id FROM named) g JOIN release_groups ON release_groups.id=g.group_id
 JOIN release_effective releases ON releases.group_id=g.group_id
 LEFT JOIN fallback aa ON aa.release_id=releases.id AND aa.field='album_artist'
 LEFT JOIN fallback atyp ON atyp.release_id=releases.id AND atyp.field='album_types'
 LEFT JOIN named n ON n.release_id=releases.id LEFT JOIN curation_stable_releases stable ON stable.id=releases.id
 LEFT JOIN external_links gl ON gl.source='musicbrainz'
 AND gl.object_type='release_group' AND gl.object_id=releases.group_id `+curationReleaseLinkJoin+`
 WHERE (SELECT count(DISTINCT group_id) FROM named)>1 ORDER BY releases.created_at,releases.id`, bucket)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	groups := map[string]*localGroupStructure{}
	peers := map[LocalAlbumName][]LocalAlbumMember{}
	for rows.Next() {
		var m LocalAlbumMember
		var title, artist, releaseGroup, matchedGroup, groupLink, latest string
		var releaseLink, saved, unstable bool
		if err := rows.Scan(&m.ID, &m.Group, &title, &artist, &m.PrimaryType, &releaseGroup, &matchedGroup, &groupLink, &releaseLink, &saved, &unstable, &latest); err != nil {
			return nil, err
		}
		g := groups[m.Group]
		if g == nil {
			g = &localGroupStructure{}
			groups[m.Group] = g
		}
		g.members++
		g.unstable = g.unstable || unstable
		g.manual = g.manual || latest == "manual"
		g.fixed = g.fixed || saved || latest != "" || releaseLink || matchedGroup != "" || groupLink != ""
		g.conflict = g.conflict || releaseLink && releaseGroup == "" && matchedGroup == ""
		for _, id := range []string{releaseGroup, matchedGroup, groupLink} {
			g.observeExternal(id)
		}
		if metadata.FieldAuthenticity("album", title, "", false, false) == metadata.Placeholder ||
			metadata.FieldAuthenticity("album_artist", artist, "", false, false) == metadata.Placeholder || metadata.IsCompilationPlaceholder(artist) {
			continue
		}
		name := LocalAlbumName{Title: title, Artist: textnorm.Text(artist)}
		if name.Artist == "" {
			continue
		}
		peers[name] = append(peers[name], m)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	var ids []string
	evidence := map[string]CurationEvidence{}
	for name, members := range peers {
		// 一个仍在复制的版本可能让同名的几个入口产生歧义，等它的曲表稳定后一起核对。
		if slices.ContainsFunc(members, func(m LocalAlbumMember) bool { return groups[m.Group].unstable }) {
			delete(peers, name)
			continue
		}
		members = slices.DeleteFunc(members, func(m LocalAlbumMember) bool { return groups[m.Group].manual })
		if len(members) < 2 || !slices.ContainsFunc(members, func(m LocalAlbumMember) bool { return m.Group != members[0].Group }) {
			delete(peers, name)
			continue
		}
		peers[name] = members
		for _, m := range members {
			ids = append(ids, m.ID)
			evidence[m.ID] = CurationEvidence{}
		}
	}
	if len(ids) == 0 {
		return peers, nil
	}
	if err := loadCurationTracks(ctx, q, ids, evidence, false); err != nil {
		return nil, err
	}
	for _, members := range peers {
		for i := range members {
			m := &members[i]
			m.Tracks = evidence[m.ID].Tracks
			g := groups[m.Group]
			m.Fixed = g.members > 1 || g.fixed
			for _, track := range m.Tracks {
				for _, id := range track.Identifiers[metadata.IdentifierMBReleaseGroup] {
					g.observeExternal(id)
				}
			}
		}
	}
	for _, members := range peers {
		for i := range members {
			g := groups[members[i].Group]
			members[i].IdentityConflict = g.conflict
			members[i].ExternalGroup = g.external
		}
	}
	return peers, nil
}

// ReleaseMatchesCurrentGroup 判断当前入口和成员自己的 MusicBrainz 发行组对应是否一致。
func ReleaseMatchesCurrentGroup(ctx context.Context, q Queryer, id string) (bool, error) {
	var confirmed bool
	err := q.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM releases JOIN external_links gl ON gl.source='musicbrainz'
 AND gl.object_type='release_group' AND gl.object_id=releases.group_id `+curationReleaseLinkJoin+`
 WHERE releases.id=$1 AND gl.external_id=coalesce(rg.external_group_id,gm.external_id))`, id).Scan(&confirmed)
	return confirmed, err
}
