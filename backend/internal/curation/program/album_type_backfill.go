package program

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/curation"
)

const AlbumTypeRuleVersion int16 = 1

func albumTypeBackfillGroup(e catalog.CurationEvidence, state curation.WorkState) string {
	if state.AlbumTypeVersion >= AlbumTypeRuleVersion || e.Corrected["album_type"] || e.Automatic["album_type"] {
		return ""
	}
	return subjectEvidence("album_type", e, state).ExternalGroupID
}

// 发行队列串行处理组查询，按组和规则版本保存结果，含上游明确没有类型的情况。
func (w *Worker) backfillGroupTypes(ctx context.Context, releaseID, groupID string) ([]string, error) {
	var types []string
	if releaseID != "" && w.opts.CachedReleaseCredits != nil {
		r, err := w.opts.CachedReleaseCredits(releaseID)
		if err != nil {
			return nil, err
		}
		if r != nil && r.Group.ID == groupID {
			types = groupAlbumTypes(r.Group)
		}
	}
	if len(types) == 0 {
		var raw []byte
		err := w.db.QueryRowContext(ctx, `SELECT to_jsonb(album_types) FROM curation_album_type_groups WHERE group_mbid=$1 AND rule_version=$2`, groupID, AlbumTypeRuleVersion).Scan(&raw)
		if err == nil {
			err = json.Unmarshal(raw, &types)
			return types, err
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		g, err := w.sources.GroupMetadata(ctx, "musicbrainz", groupID)
		if err != nil {
			return nil, sourceFailure(ctx, "musicbrainz", err)
		}
		types = groupAlbumTypes(g)
	}
	_, err := w.db.ExecContext(ctx, `INSERT INTO curation_album_type_groups(group_mbid,rule_version,album_types) VALUES($1,$2,coalesce($3::text[],'{}'))
 ON CONFLICT(group_mbid,rule_version) DO UPDATE SET album_types=excluded.album_types WHERE cardinality(curation_album_type_groups.album_types)=0 AND cardinality(excluded.album_types)>0`, groupID, AlbumTypeRuleVersion, types)
	return types, err
}

func (w *Worker) backfillAlbumType(ctx context.Context, e catalog.CurationEvidence, s curation.WorkState, groupID string) error {
	if err := w.sources.Check(ctx, "musicbrainz"); err != nil {
		return err
	}
	types, err := w.backfillGroupTypes(ctx, e.ExternalID, groupID)
	if err != nil {
		return err
	}
	if len(types) > 0 {
		intent := catalog.CorrectionIntent{Mode: catalog.CorrectionSet, Value: types}
		u := unit{w: w, subject: "album_type", id: e.ID, ruleVersion: AlbumTypeRuleVersion}
		err = u.writeInBatch(ctx, groupID, func(batch, key string) error {
			_, err := w.writer.Apply(ctx, curation.Request{
				ReleaseID: e.ID, Fields: map[string]catalog.CorrectionIntent{"album_type": intent}, OnlyEmpty: true,
				Source:  albumTypeSource(e.MatchOperationID),
				BatchID: batch, Key: key,
				CheckEvidence: func(ctx context.Context, tx *sql.Tx) error {
					entries, err := catalog.LoadCurationEvidence(ctx, tx, []string{e.ID})
					if err != nil {
						return err
					}
					if fresh := entries[e.ID]; fresh.MatchOperationID != e.MatchOperationID || albumTypeBackfillGroup(fresh, s) != groupID {
						return errReleaseChanged
					}
					return nil
				},
			})
			return err
		})
		if err != nil {
			return err
		}
	}
	result, err := w.db.ExecContext(ctx, `UPDATE curation_work_states SET album_type_version=$2,updated_at=now()
 WHERE subject='release' AND target_id=$1 AND generation=$3 AND album_type_version<$2`, e.ID, AlbumTypeRuleVersion, s.Generation)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err == nil && count == 0 {
		return errReleaseChanged
	}
	return err
}
