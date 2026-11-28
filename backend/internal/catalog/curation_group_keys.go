package catalog

import (
	"context"

	"github.com/qlqq/roomusic/backend/internal/catalog/metadata"
	"github.com/qlqq/roomusic/backend/internal/catalog/textnorm"
)

// CorrectionGroupMember 同时包含当前可用的键和仍由修正层持有的移动。值编号为零表示出处已失效。
type CorrectionGroupMember struct {
	ID, Group, ArtistKey              string
	ExternalGroup, GroupExternal      string
	Manual, Protected, HasReleaseLink bool
	ValueID                           int64
	JoinID, JoinActor, AnchorID       string
	MemberValueID, AnchorValueID      int64
}

// CorrectionGroupMembers 只读取同键发行的结构和有效专辑艺人，不加载曲目或封面。
func CorrectionGroupMembers(ctx context.Context, q Queryer, key string) ([]CorrectionGroupMember, error) {
	if err := textnorm.LoadEmbedded(); err != nil {
		return nil, err
	}
	rows, err := q.QueryContext(ctx, `WITH keys AS MATERIALIZED (
 SELECT k.release_id,k.value_id FROM curation_release_group_keys k JOIN curation_eligible_releases e ON e.id=k.release_id WHERE k.group_key=$1
), ids AS (SELECT release_id FROM keys UNION SELECT release_id FROM curation_owned_group_joins WHERE group_key=$1)
 SELECT releases.id,releases.group_id,coalesce(nullif(releases.album_artist,''),releases.artist,''),coalesce(k.value_id,0),
 coalesce(rg.external_group_id,gm.external_id,''),coalesce(gl.external_id,''),rl.object_id IS NOT NULL,
 coalesce(latest.manual,false),coalesce(latest.protected,false),coalesce(j.operation_id::text,''),coalesce(j.actor_id::text,''),coalesce(j.anchor_id::text,''),
 coalesce(j.member_value_id,0),coalesce(j.anchor_value_id,0)
 FROM ids JOIN release_effective releases ON releases.id=ids.release_id
 LEFT JOIN keys k ON k.release_id=releases.id LEFT JOIN curation_owned_group_joins j ON j.release_id=releases.id
 LEFT JOIN LATERAL (SELECT o.origin->>'source' IS DISTINCT FROM 'curation' AS manual, NOT o.after_state ? 'correction_key' AS protected
 FROM operations o WHERE o.operation_type='release_group_change' AND o.target_id=releases.id
 AND NOT EXISTS(SELECT FROM operations u WHERE u.reverts_operation_id=o.id)
 ORDER BY o.result_revision DESC LIMIT 1) latest ON true
 LEFT JOIN external_links gl ON gl.source='musicbrainz' AND gl.object_type='release_group' AND gl.object_id=releases.group_id`+
		curationReleaseLinkJoin+` ORDER BY releases.created_at,releases.id`, key)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CorrectionGroupMember
	for rows.Next() {
		var m CorrectionGroupMember
		var artist string
		if err = rows.Scan(&m.ID, &m.Group, &artist, &m.ValueID, &m.ExternalGroup, &m.GroupExternal, &m.HasReleaseLink, &m.Manual, &m.Protected, &m.JoinID, &m.JoinActor, &m.AnchorID, &m.MemberValueID, &m.AnchorValueID); err != nil {
			return nil, err
		}
		if metadata.FieldAuthenticity("album_artist", artist, "", false, false) != metadata.Placeholder {
			m.ArtistKey = textnorm.Text(artist)
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// ReleaseMatchesCurrentGroup 判断当前入口和成员自己的 MusicBrainz 发行组对应是否一致。
func ReleaseMatchesCurrentGroup(ctx context.Context, q Queryer, id string) (bool, error) {
	var confirmed bool
	err := q.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM releases JOIN external_links gl ON gl.source='musicbrainz'
 AND gl.object_type='release_group' AND gl.object_id=releases.group_id `+curationReleaseLinkJoin+`
 WHERE releases.id=$1 AND gl.external_id=coalesce(rg.external_group_id,gm.external_id))`, id).Scan(&confirmed)
	return confirmed, err
}
