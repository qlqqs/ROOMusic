package catalog

import (
	"context"
	"encoding/json"
	"slices"

	"github.com/qlqq/roomusic/backend/internal/catalog/internal/releasesql"
	"github.com/qlqq/roomusic/backend/internal/catalog/metadata"
)

type roleCreditArtistInput struct {
	Ordinal   int    `json:"ordinal"`
	SubjectID string `json:"subject_id"`
	Role      string `json:"role"`
	Name      string `json:"name"`
	Starts    []int  `json:"starts"`
	Ends      []int  `json:"ends"`
}

func newRoleCreditArtistInput(ordinal int, subjectID, role, name string) roleCreditArtistInput {
	input := roleCreditArtistInput{Ordinal: ordinal, SubjectID: subjectID, Role: role, Name: name}
	joins := metadata.RoleCreditJoins(name, true)
	if len(joins) == 0 {
		return input
	}
	input.Starts = make([]int, 1, len(joins)+1)
	input.Ends = make([]int, 0, len(joins)+1)
	for _, join := range joins {
		input.Starts = append(input.Starts, join[1])
		input.Ends = append(input.Ends, join[0])
	}
	input.Ends = append(input.Ends, len(name))
	return input
}

type creditArtistRefTarget struct {
	subjectID string
	credit    *ReleaseCredit
}

func (s *Store) loadCreditArtistRefs(ctx context.Context, targets []creditArtistRefTarget, projection string) error {
	const batchSize = 256
	for batch := range slices.Chunk(targets, batchSize) {
		if err := s.loadCreditArtistRefsBatch(ctx, batch, projection); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) loadCreditArtistRefsBatch(ctx context.Context, targets []creditArtistRefTarget, projection string) error {
	inputs := make([]roleCreditArtistInput, 0, len(targets))
	for i, target := range targets {
		inputs = append(inputs, newRoleCreditArtistInput(i, target.subjectID, target.credit.Role, target.credit.Name))
	}
	data, err := json.Marshal(inputs)
	if err != nil {
		return err
	}
	rows, err := s.database.QueryContext(ctx, `SELECT credits.ordinal,`+projection+releasesql.RoleCreditArtistInputs, string(data), maxArtistRefs+1)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var i int
		var refs []byte
		if err := rows.Scan(&i, &refs); err != nil {
			return err
		}
		credit := targets[i].credit
		credit.ArtistRefs, err = decodeTrackArtistRefs(refs, &credit.Name)
		if err != nil {
			return err
		}
	}
	return rows.Err()
}

func (s *Store) loadSearchRoleCreditArtists(ctx context.Context, hits []searchHit) error {
	var inputs []roleCreditArtistInput
	for i, hit := range hits {
		match := hit.Match
		if match.Field == "credit" && match.TrackID != nil && match.Role != nil {
			inputs = append(inputs, newRoleCreditArtistInput(i, *match.TrackID, *match.Role, match.Original))
		}
	}
	if len(inputs) == 0 {
		return nil
	}
	data, err := json.Marshal(inputs)
	if err != nil {
		return err
	}
	rows, err := s.database.QueryContext(ctx, `SELECT credits.ordinal,`+releasesql.SearchRoleCreditArtistIDProjection+releasesql.RoleCreditArtistInputs, string(data))
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var i int
		var artistID *string
		if err := rows.Scan(&i, &artistID); err != nil {
			return err
		}
		hits[i].Match.ArtistID = artistID
	}
	return rows.Err()
}
