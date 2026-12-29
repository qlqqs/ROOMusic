package governance

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
)

// 候选的归属必须按证据作用域解析；不能把名字键的全局归属当作曲目的归属，所以证据范围内有人工覆盖的信号不参与。
// 排除用 NOT EXISTS：覆盖表常常是空的，左连接后再取空会被估成一行，后面的连接随之退化成逐行全扫。
var artistCandidateResolvedSQL = "WITH " + resolvedCandidates("")

// artistCandidatesForPairsSQL 只解析两端名字键都可能属于 $1、$2 所列艺人的信号，$1、$2 按位置配对。
// 解析结果可能含别的艺人对，使用方须按艺人对再筛选。
var artistCandidatesForPairsSQL = `WITH route_keys AS MATERIALIZED (` + artistClosuresSQL + ` ` + artistRouteKeysSQL + `), ` +
	resolvedCandidates(` WHERE left_key_id IN (SELECT id FROM route_keys) AND right_key_id IN (SELECT id FROM route_keys)`)

// resolvedCandidates 解析 scope 选中的信号。scope 分别写进两张信号表的查询，合并之后再筛选会丢失各表的统计信息，行数被严重高估。
func resolvedCandidates(scope string) string {
	return `resolved AS (
 SELECT s.id,s.left_key_id,s.right_key_id,s.kind,s.release_id,s.alias_release_id,s.track_id,s.role,s.left_name,s.right_name,s.bracket_key_id,s.alias_part,
 COALESCE(lo.redirect_artist_id,lb.artist_id,lk.initial_artist_id) AS left_artist_id,
 COALESCE(ro.redirect_artist_id,rb.artist_id,rk.initial_artist_id) AS right_artist_id
 FROM (
 SELECT id,left_key_id,right_key_id,kind,release_id,NULL::uuid AS alias_release_id,track_id,role,left_name,right_name,
 NULL::uuid AS bracket_key_id,NULL::text AS alias_part FROM artist_candidate_signals` + scope + `
 UNION ALL
 SELECT id,left_key_id,right_key_id,'bracket_alias',release_id,alias_release_id,NULL::uuid,NULL::text,left_name,right_name,
 bracket_key_id,alias_part FROM artist_alias_signals` + scope + `
 ) s
 JOIN artist_name_keys lk ON lk.id=s.left_key_id JOIN artist_name_keys rk ON rk.id=s.right_key_id
 LEFT JOIN artist_name_bindings lb ON lb.key_id=lk.id LEFT JOIN artist_name_bindings rb ON rb.key_id=rk.id
 LEFT JOIN artist_overrides lo ON lo.artist_id=COALESCE(lb.artist_id,lk.initial_artist_id)
 LEFT JOIN artist_overrides ro ON ro.artist_id=COALESCE(rb.artist_id,rk.initial_artist_id)
 WHERE (s.track_id IS NULL OR EXISTS(SELECT 1 FROM tracks t WHERE t.id=s.track_id AND t.source_status='present'))
 AND NOT EXISTS (
 SELECT 1 FROM unnest(ARRAY[s.release_id,COALESCE(s.alias_release_id,s.release_id)]) AS required(release_id)
 WHERE NOT EXISTS (SELECT 1 FROM tracks t JOIN media m ON m.id=t.medium_id
 WHERE m.release_id=required.release_id AND t.source_status='present'))
 AND NOT EXISTS (SELECT FROM artist_assignment_overrides scoped WHERE scoped.track_id=s.track_id AND scoped.key_id IN (s.left_key_id,s.right_key_id))
 AND NOT EXISTS (SELECT FROM artist_assignment_overrides scoped
 WHERE scoped.release_id=ANY(ARRAY[s.release_id,COALESCE(s.alias_release_id,s.release_id)]) AND scoped.key_id IN (s.left_key_id,s.right_key_id))
 AND (s.track_id IS NOT NULL OR NOT EXISTS (
 SELECT 1 FROM artist_assignment_overrides scoped JOIN tracks st ON st.id=scoped.track_id
 JOIN media sm ON sm.id=st.medium_id WHERE sm.release_id=ANY(ARRAY[s.release_id,COALESCE(s.alias_release_id,s.release_id)]) AND st.source_status='present'
 AND scoped.key_id IN (s.left_key_id,s.right_key_id)))
)`
}

func (g *ArtistGovernance) CandidateIgnoreExecutor(request ArtistCandidateIgnoreRequest) operations.Executor {
	return func(ctx context.Context, tx *sql.Tx, operationID string) (operations.Outcome, error) {
		if err := request.Normalize(); err != nil {
			return operations.Outcome{}, err
		}
		if err := lockArtistCatalog(ctx, tx); err != nil {
			return operations.Outcome{}, err
		}
		if request.ArtistID == request.OtherArtistID {
			return operations.Outcome{}, operations.Conflict("same_artist", i18n.T("不能选择同一位艺人。", "Select two different artists."))
		}
		identities, err := lockArtists(ctx, tx, request.ArtistID, request.OtherArtistID)
		if err != nil {
			return operations.Outcome{}, err
		}
		artist, other := identities[request.ArtistID], identities[request.OtherArtistID]
		if err := checkArtist(artist, request.ExpectedRevision, false); err != nil {
			return operations.Outcome{}, err
		}
		if err := checkArtist(other, request.OtherExpectedRevision, false); err != nil {
			return operations.Outcome{}, err
		}
		before, after := emptyArtistState(), emptyArtistState()
		before.Artists = []artistIdentity{artist, other}
		if request.ExternalID != "" {
			after.MergeSuppressionID, err = ignoreExternalPair(ctx, tx, operationID, request, artist, other)
		} else {
			err = setNamePairIgnores(ctx, tx, operationID, request, artist, other, &before, &after)
		}
		if err != nil {
			return operations.Outcome{}, err
		}
		if err := incrementArtists(ctx, tx, []string{artist.ID, other.ID}); err != nil {
			return operations.Outcome{}, err
		}
		for _, a := range before.Artists {
			a.Revision++
			after.Artists = append(after.Artists, a)
		}
		after.Changes = map[string]any{"kind": operations.TypeArtistCandidateIgnore, "other_artist": artistNameSnapshot(other), "ignored": *request.Ignored}
		return operations.Outcome{TargetType: operations.TargetArtist, TargetID: artist.ID, Targets: artistTargets(other.ID), ExpectedRevision: artist.Revision, ResultRevision: artist.Revision + 1, Before: before, After: after,
			Response: map[string]any{"operation_id": operationID, "artist_id": artist.ID, "revision": artist.Revision + 1, "other_revision": other.Revision + 1, "ignored": *request.Ignored}}, nil
	}
}

func setNamePairIgnores(ctx context.Context, tx *sql.Tx, operationID string, request ArtistCandidateIgnoreRequest, artist, other artistIdentity, before, after *artistRecordState) error {
	raw, err := json.Marshal(request.KeyPairs)
	if err != nil {
		return err
	}
	var keysExist bool
	if err := tx.QueryRowContext(ctx, `SELECT NOT EXISTS (SELECT 1 FROM jsonb_to_recordset($1::jsonb) p(left_key_id uuid,right_key_id uuid)
   LEFT JOIN artist_name_keys l ON l.id=p.left_key_id LEFT JOIN artist_name_keys r ON r.id=p.right_key_id WHERE l.id IS NULL OR r.id IS NULL)`, string(raw)).Scan(&keysExist); err != nil {
		return err
	}
	if !keysExist {
		return operations.NotFound("not_found", i18n.T("名字不存在。", "Name not found."))
	}
	var valid bool
	if err := tx.QueryRowContext(ctx, artistCandidateResolvedSQL+` SELECT NOT EXISTS (
   SELECT 1 FROM jsonb_to_recordset($1::jsonb) p(left_key_id uuid,right_key_id uuid) WHERE NOT EXISTS(
    SELECT 1 FROM resolved r WHERE r.left_key_id=p.left_key_id AND r.right_key_id=p.right_key_id
    AND ((r.left_artist_id=$2::uuid AND r.right_artist_id=$3::uuid) OR (r.left_artist_id=$3::uuid AND r.right_artist_id=$2::uuid))))`, string(raw), artist.ID, other.ID).Scan(&valid); err != nil {
		return err
	}
	if !valid {
		return artistScopeChanged()
	}

	rows, err := tx.QueryContext(ctx, `SELECT p.left_key_id::text,p.right_key_id::text,i.operation_id::text
   FROM jsonb_to_recordset($1::jsonb) p(left_key_id uuid,right_key_id uuid)
   LEFT JOIN artist_candidate_ignores i ON i.left_key_id=p.left_key_id AND i.right_key_id=p.right_key_id ORDER BY p.left_key_id,p.right_key_id`, string(raw))
	if err != nil {
		return err
	}
	changed := false
	for rows.Next() {
		var s artistIgnoreState
		if err := rows.Scan(&s.LeftKeyID, &s.RightKeyID, &s.OperationID); err != nil {
			rows.Close()
			return err
		}
		before.Ignores = append(before.Ignores, s)
		if (s.OperationID != nil) != *request.Ignored {
			changed = true
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	if !changed {
		return operations.Invalid("no_changes", i18n.T("没有可修改的内容。", "There are no changes to make."))
	}
	if *request.Ignored {
		_, err = tx.ExecContext(ctx, `INSERT INTO artist_candidate_ignores(left_key_id,right_key_id,operation_id)
    SELECT p.left_key_id,p.right_key_id,$2::uuid FROM jsonb_to_recordset($1::jsonb) p(left_key_id uuid,right_key_id uuid)
    ON CONFLICT(left_key_id,right_key_id) DO NOTHING`, string(raw), operationID)
	} else {
		_, err = tx.ExecContext(ctx, `DELETE FROM artist_candidate_ignores i USING jsonb_to_recordset($1::jsonb) p(left_key_id uuid,right_key_id uuid)
    WHERE i.left_key_id=p.left_key_id AND i.right_key_id=p.right_key_id`, string(raw))
	}
	if err != nil {
		return err
	}
	for _, i := range before.Ignores {
		if *request.Ignored && i.OperationID == nil {
			i.OperationID = &operationID
		}
		if !*request.Ignored {
			i.OperationID = nil
		}
		after.Ignores = append(after.Ignores, i)
	}
	return nil
}

func ignoreExternalPair(ctx context.Context, tx *sql.Tx, operationID string, request ArtistCandidateIgnoreRequest, artist, other artistIdentity) (*string, error) {
	first, second := artist, other
	if first.ID > second.ID {
		first, second = second, first
	}
	var id string
	err := tx.QueryRowContext(ctx, sameExternalPairsSQL+` INSERT INTO curation_suppressions(target_type,target_id,subject,value_hash,value,operation_id,created_by)
 SELECT 'artist',first_id,'artist_merge',encode(sha256(convert_to(second_id::text,'UTF8')),'hex'),
 jsonb_build_object('artist_id',second_id,'name',$4::text),$5::uuid,$6::uuid
 FROM pairs WHERE external_id=$1 AND first_id=$2 AND second_id=$3
 ON CONFLICT(target_type,target_id,subject,value_hash) DO NOTHING RETURNING id`, request.ExternalID, first.ID, second.ID, second.Name, operationID, operations.ActorID(ctx)).Scan(&id)
	if err == sql.ErrNoRows {
		return nil, artistScopeChanged()
	}
	return &id, err
}
