package ingest

import (
	"context"
	"database/sql"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/catalog/internal/artistgraph"
	"github.com/qlqq/roomusic/backend/internal/catalog/metadata"
)

func splittableCredit(credit metadata.Credit) bool {
	return metadata.CreditRoleOrder(strings.ToLower(metadata.NormalizeValue(credit.Role))) < 6
}

// 每个原名只拆一次，只有紧凑斜杠产生多个部分时才需要查询艺人名。
func loadCreditNames(ctx context.Context, tx *sql.Tx, candidate OrganizedCandidate) (map[string][]string, error) {
	names := map[string][]string{}
	var compact []string
	for _, tracks := range candidate.Mediums {
		for _, track := range tracks {
			for _, credit := range track.Observation.Credits {
				if _, seen := names[credit.Name]; seen || !splittableCredit(credit) {
					continue
				}
				parts := metadata.SplitCompactCreditNames(credit.Name)
				names[credit.Name] = parts
				if len(parts) > 1 {
					compact = append(compact, credit.Name)
				}
			}
		}
	}
	known, err := artistgraph.KnownNames(ctx, tx, compact)
	if err != nil {
		return nil, err
	}
	for raw := range known {
		names[raw] = []string{raw}
	}
	return names, nil
}

func splitKnownCredits(credits []metadata.Credit, names map[string][]string) []metadata.Credit {
	var expanded []metadata.Credit
	for _, credit := range credits {
		if !splittableCredit(credit) {
			expanded = append(expanded, credit)
			continue
		}
		for _, name := range names[credit.Name] {
			credit.Name = name
			expanded = append(expanded, credit)
		}
	}
	return metadata.CanonicalCredits(expanded)
}
