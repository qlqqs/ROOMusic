package governance

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
)

// 分开意图属于艺人对。重定向身份的外部对应、忽略与抑制都沿当前闭包解析。
const sameExternalPairsSQL = visibleCandidateArtistsSQL + `, links AS (
 SELECT DISTINCT l.external_id,a.id FROM external_links l
 LEFT JOIN artist_overrides o ON o.artist_id=l.object_id JOIN visible_artists a ON a.id=coalesce(o.redirect_artist_id,l.object_id)
 WHERE l.source='musicbrainz' AND l.object_type='artist'
), separated(first_id,second_id) AS (
 SELECT least(coalesce(lo.redirect_artist_id,s.target_id),coalesce(ro.redirect_artist_id,b.id)),
 greatest(coalesce(lo.redirect_artist_id,s.target_id),coalesce(ro.redirect_artist_id,b.id))
 FROM curation_suppressions s JOIN artists b ON b.id=CASE
 WHEN s.value->>'artist_id' ~ '^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$'
 THEN (s.value->>'artist_id')::uuid END
 LEFT JOIN artist_overrides lo ON lo.artist_id=s.target_id LEFT JOIN artist_overrides ro ON ro.artist_id=b.id
 WHERE s.target_type='artist' AND s.subject='artist_merge'
 UNION ALL
 SELECT least(coalesce(lo.redirect_artist_id,lb.artist_id,lk.initial_artist_id),coalesce(ro.redirect_artist_id,rb.artist_id,rk.initial_artist_id)),
 greatest(coalesce(lo.redirect_artist_id,lb.artist_id,lk.initial_artist_id),coalesce(ro.redirect_artist_id,rb.artist_id,rk.initial_artist_id))
 FROM artist_candidate_ignores i JOIN artist_name_keys lk ON lk.id=i.left_key_id JOIN artist_name_keys rk ON rk.id=i.right_key_id
 LEFT JOIN artist_name_bindings lb ON lb.key_id=lk.id LEFT JOIN artist_name_bindings rb ON rb.key_id=rk.id
 LEFT JOIN artist_overrides lo ON lo.artist_id=coalesce(lb.artist_id,lk.initial_artist_id)
 LEFT JOIN artist_overrides ro ON ro.artist_id=coalesce(rb.artist_id,rk.initial_artist_id)
), pairs AS (
 SELECT a.external_id,a.id AS first_id,b.id AS second_id FROM links a JOIN links b ON b.external_id=a.external_id AND a.id<b.id
 WHERE NOT EXISTS(SELECT FROM separated s WHERE s.first_id=a.id AND s.second_id=b.id)
)`

type artistCandidateBlock struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}
type sameExternalCandidate struct {
	ExternalID string                  `json:"external_id"`
	Artists    []catalog.ArtistSummary `json:"artists"`
	Blocked    *artistCandidateBlock   `json:"blocked"`
}
type sameExternalCandidateRow struct {
	Kind         string                `json:"kind"`
	KeyPairs     []ArtistKeyPair       `json:"key_pairs"`
	SameExternal sameExternalCandidate `json:"same_external"`
}

const sameExternalOrder = `external_id COLLATE "C",first_id,second_id`

func readSameExternal(ctx context.Context, tx *sql.Tx, page, size int, positions ...int) ([]sameExternalCandidateRow, error) {
	window, args := candidateWindow("pairs", sameExternalOrder, page, size, positions)
	rows, err := tx.QueryContext(ctx, sameExternalPairsSQL+` SELECT external_id,first_id,second_id FROM (`+window+`) p ORDER BY `+sameExternalOrder, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []sameExternalCandidateRow{}
	var ids []string
	for rows.Next() {
		var externalID, a, b string
		if err := rows.Scan(&externalID, &a, &b); err != nil {
			return nil, err
		}
		ids = append(ids, a, b)
		items = append(items, sameExternalCandidateRow{Kind: "same_external", KeyPairs: []ArtistKeyPair{}, SameExternal: sameExternalCandidate{ExternalID: externalID, Artists: []catalog.ArtistSummary{{ID: a}, {ID: b}}}})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	summaries, err := catalog.NewStore(tx).LoadArtistSummaries(ctx, ids)
	if err != nil {
		return nil, err
	}
	for i := range items {
		item := &items[i].SameExternal
		a, b := item.Artists[0].ID, item.Artists[1].ID
		for j, artist := range item.Artists {
			summary, ok := summaries[artist.ID]
			if !ok {
				return nil, fmt.Errorf("candidate missing artist summary")
			}
			item.Artists[j] = summary
		}
		if err := autoMergeCandidateCheck(ctx, tx, a, b, item.ExternalID); err != nil {
			status, code, message := operations.Problem(err)
			if status != 409 {
				return nil, err
			}
			item.Blocked = &artistCandidateBlock{Code: code, Message: message.In(i18n.FromContext(ctx))}
		}
	}
	return items, nil
}

func autoMergeCandidateCheck(ctx context.Context, tx *sql.Tx, a, b, externalID string) error {
	if MusicBrainzSpecialArtist(externalID) {
		return operations.Conflict("no_strong_evidence", i18n.T("特殊用途艺人不能作为合并依据。", "You can't use a special-purpose artist as evidence for a merge."))
	}
	if err := checkArtistEvidence(ctx, tx, a, b, externalID, ""); err != nil {
		return err
	}
	if err := CheckArtistSeparation(ctx, tx, a, b); err != nil {
		return err
	}
	target, err := autoMergeTarget(ctx, tx, a, b)
	if err != nil {
		return err
	}
	artists, err := loadArtistIdentities(ctx, tx, []string{a, b})
	if err != nil {
		return err
	}
	source := a
	if target == a {
		source = b
	}
	_, err = planArtistMerge(ctx, tx, artists[target], artists[source])
	return err
}
