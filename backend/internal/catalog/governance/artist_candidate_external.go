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
const sameExternalPairsSQL = visibleCandidateArtistsSQL + `, links AS (` + sameExternalLinksSQL + `
), separated(first_id,second_id) AS (` + suppressedPairsSQL + `
 UNION ALL` + ignoredPairsSQL + `
), ` + unseparatedPairsSQL

// sameExternalPairsForIDsSQL 只算 $1 所列外部编号的艺人对，分开决定从这些艺人及并入它们的旧身份出发读取。
const sameExternalPairsForIDsSQL = visibleCandidateArtistsSQL + `, links AS MATERIALIZED (` + sameExternalLinksSQL + ` AND l.external_id=ANY($1::text[])
), members AS MATERIALIZED (
 SELECT id FROM links UNION SELECT o.artist_id FROM artist_overrides o JOIN links l ON o.redirect_artist_id=l.id
), route_keys AS MATERIALIZED (` + artistRouteKeysSQL + `
), separated(first_id,second_id) AS MATERIALIZED (` + suppressedPairsSQL + ` AND s.target_id IN (SELECT id FROM members)
 UNION ALL` + ignoredPairsSQL + ` WHERE i.left_key_id IN (SELECT id FROM route_keys)
), ` + unseparatedPairsSQL

const sameExternalLinksSQL = `
 SELECT DISTINCT l.external_id,a.id FROM external_links l
 LEFT JOIN artist_overrides o ON o.artist_id=l.object_id JOIN visible_artists a ON a.id=coalesce(o.redirect_artist_id,l.object_id)
 WHERE l.source='musicbrainz' AND l.object_type='artist'`

const suppressedPairsSQL = `
 SELECT least(coalesce(lo.redirect_artist_id,s.target_id),coalesce(ro.redirect_artist_id,b.id)),
 greatest(coalesce(lo.redirect_artist_id,s.target_id),coalesce(ro.redirect_artist_id,b.id))
 FROM curation_suppressions s JOIN artists b ON b.id=` + suppressedArtistSQL + `
 LEFT JOIN artist_overrides lo ON lo.artist_id=s.target_id LEFT JOIN artist_overrides ro ON ro.artist_id=b.id
 WHERE s.target_type='artist' AND s.subject='artist_merge'`

const ignoredPairsSQL = `
 SELECT least(coalesce(lo.redirect_artist_id,lb.artist_id,lk.initial_artist_id),coalesce(ro.redirect_artist_id,rb.artist_id,rk.initial_artist_id)),
 greatest(coalesce(lo.redirect_artist_id,lb.artist_id,lk.initial_artist_id),coalesce(ro.redirect_artist_id,rb.artist_id,rk.initial_artist_id))
 FROM artist_candidate_ignores i JOIN artist_name_keys lk ON lk.id=i.left_key_id JOIN artist_name_keys rk ON rk.id=i.right_key_id
 LEFT JOIN artist_name_bindings lb ON lb.key_id=lk.id LEFT JOIN artist_name_bindings rb ON rb.key_id=rk.id
 LEFT JOIN artist_overrides lo ON lo.artist_id=coalesce(lb.artist_id,lk.initial_artist_id)
 LEFT JOIN artist_overrides ro ON ro.artist_id=coalesce(rb.artist_id,rk.initial_artist_id)`

const unseparatedPairsSQL = `pairs AS (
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

// sameExternalAt 是候选在收件箱里的时间：该编号最近建立艺人对应的时间。
const sameExternalAt = `(SELECT max(l.created_at) FROM external_links l WHERE l.source='musicbrainz'
 AND l.object_type='artist' AND l.external_id=p.external_id)`

func readSameExternal(ctx context.Context, tx *sql.Tx, page, size int) ([]sameExternalCandidateRow, error) {
	window, args := candidateWindow("pairs", sameExternalOrder, page, size)
	items, _, err := loadSameExternal(ctx, tx, sameExternalPairsSQL, window, args...)
	return items, err
}

// loadSameExternal 读取 window 从 pairs 中选出的艺人对。
func loadSameExternal(ctx context.Context, tx *sql.Tx, pairsSQL, window string, args ...any) ([]sameExternalCandidateRow, []candidatePlace, error) {
	rows, err := tx.QueryContext(ctx, pairsSQL+` SELECT external_id,first_id,second_id,to_jsonb(`+sameExternalAt+`) FROM (`+window+`) p ORDER BY `+sameExternalOrder, args...)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	items, places := []sameExternalCandidateRow{}, []candidatePlace{}
	var ids []string
	for rows.Next() {
		var place candidatePlace
		var a, b string
		if err := rows.Scan(&place.key, &a, &b, &place.at); err != nil {
			return nil, nil, err
		}
		ids = append(ids, a, b)
		places = append(places, place)
		items = append(items, sameExternalCandidateRow{Kind: "same_external", KeyPairs: []ArtistKeyPair{}, SameExternal: sameExternalCandidate{ExternalID: place.key, Artists: []catalog.ArtistSummary{{ID: a}, {ID: b}}}})
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	summaries, err := catalog.NewStore(tx).LoadArtistSummaries(ctx, ids)
	if err != nil {
		return nil, nil, err
	}
	pairs := make([][2]string, len(items))
	for i := range items {
		item := &items[i].SameExternal
		pairs[i] = [2]string{item.Artists[0].ID, item.Artists[1].ID}
		for j, artist := range item.Artists {
			summary, ok := summaries[artist.ID]
			if !ok {
				return nil, nil, fmt.Errorf("candidate missing artist summary")
			}
			item.Artists[j] = summary
		}
	}
	conflicts, err := autoMergeCandidateConflicts(ctx, tx, items, pairs)
	if err != nil {
		return nil, nil, err
	}
	for i, conflict := range conflicts {
		if conflict != nil {
			_, code, message := operations.Problem(conflict)
			items[i].SameExternal.Blocked = &artistCandidateBlock{Code: code, Message: message.In(i18n.FromContext(ctx))}
		}
	}
	return items, places, nil
}

// autoMergeCandidateConflicts 按自动合并的核对次序给出每对艺人的首个冲突，没有冲突的为 nil。
// 分开决定与并列署名整页一次核对，只包含外部对应成立的艺人对。
func autoMergeCandidateConflicts(ctx context.Context, tx *sql.Tx, items []sameExternalCandidateRow, pairs [][2]string) ([]error, error) {
	conflicts := make([]error, len(pairs))
	var linked []int
	var linkedPairs [][2]string
	for i, pair := range pairs {
		err := checkCandidateEvidence(ctx, tx, pair, items[i].SameExternal.ExternalID)
		if err != nil && !isConflict(err) {
			return nil, err
		}
		if conflicts[i] = err; err == nil {
			linked, linkedPairs = append(linked, i), append(linkedPairs, pair)
		}
	}
	separations, err := artistSeparationConflicts(ctx, tx, linkedPairs)
	if err != nil {
		return nil, err
	}
	for j, i := range linked {
		if conflicts[i] = separations[j]; conflicts[i] != nil {
			continue
		}
		if err := checkCandidateMergeScope(ctx, tx, pairs[i]); err != nil {
			if !isConflict(err) {
				return nil, err
			}
			conflicts[i] = err
		}
	}
	return conflicts, nil
}

func isConflict(err error) bool {
	status, _, _ := operations.Problem(err)
	return status == 409
}

func checkCandidateEvidence(ctx context.Context, tx *sql.Tx, pair [2]string, externalID string) error {
	if MusicBrainzSpecialArtist(externalID) {
		return operations.Conflict("no_strong_evidence", i18n.T("特殊用途艺人不能作为合并依据。", "You can't use a special-purpose artist as evidence for a merge."))
	}
	return checkArtistEvidence(ctx, tx, pair[0], pair[1], externalID, "")
}

func checkCandidateMergeScope(ctx context.Context, tx *sql.Tx, pair [2]string) error {
	a, b := pair[0], pair[1]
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
