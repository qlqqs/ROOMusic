package program

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/metadata"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/sources"
)

const editionReviewInterval = 90 * 24 * time.Hour

var errUnverifiedEdition = errors.New("本地编号未能确认同组版本")

// 先用真实本地编号查候选；只有完整查询中唯一的同组精确命中才可接管对应。
func exactEdition(ctx context.Context, e catalog.CurationEvidence, f sources.ReleaseFinder) (*sources.Release, string, error) {
	group := e.ExternalGroupID
	if group == "" {
		return nil, "", nil
	}
	var barcodes []string
	for i, b := range e.Barcodes {
		if i < len(e.BarcodeAuthenticity) && e.BarcodeAuthenticity[i] == metadata.Real && barcodeKey(b) != "" {
			barcodes = append(barcodes, b)
		}
	}
	var queries []curation.ReleaseSearch
	if len(barcodes) > 0 {
		queries = append(queries, curation.ReleaseSearch{Barcodes: barcodes})
	}
	if e.CatalogNumber != "" && e.Authenticity["catalog_number"] == metadata.Real {
		queries = append(queries, curation.ReleaseSearch{CatalogNumber: e.CatalogNumber})
	}
	var match *sources.Release
	var method string
	for _, q := range queries {
		var list releaseList
		var err error
		if pf, ok := f.(curation.ReleasePageFinder); ok {
			page, err := queryResult(pf.SearchReleasePage(ctx, q))
			if err != nil {
				return nil, "", err
			}
			if !page.Complete && (len(page.Items) > 0 || page.Count != nil && *page.Count > 0) {
				return nil, "", nil
			}
			list.items = page.Items
		} else if len(q.Barcodes) > 0 {
			list, err = barcodeCandidates(ctx, f, q.Barcodes)
		} else {
			var rows []sources.Release
			rows, err = queryResult(f.ReleasesByCatalog(ctx, q.CatalogNumber, ""))
			list = releasePages([][]sources.Release{rows})
		}
		if err != nil {
			return nil, "", err
		}
		if len(list.codes) > 0 {
			return nil, "", nil
		}
		for _, r := range uniqueReleases(list.items) {
			if r.Group.ID != "" && r.Group.ID != group || match != nil && match.ID == r.ID {
				continue
			}
			if !r.Complete || !completeRelease(&r, r.ID) {
				id := r.ID
				r, err = queryResult(f.ReleaseByID(ctx, id))
				if err != nil {
					return nil, "", err
				}
				if r.ID == "" {
					continue
				}
				if r.ID != id || !r.Complete || !completeRelease(&r, id) {
					return nil, "", sources.ErrInvalidResponse
				}
			}
			hits, m := identifierHits(q, []sources.Release{r})
			if r.Group.ID != group || len(hits) == 0 {
				continue
			}
			if match != nil {
				return nil, "", nil
			}
			match, method = &r, m
		}
	}
	return match, method, nil
}

func (w *Worker) reviewExactEdition(ctx context.Context, u *unit, e catalog.CurationEvidence, f sources.ReleaseFinder, modelUpgrade bool) (bool, error) {
	var owner string
	err := w.db.QueryRowContext(ctx, `SELECT operation_id FROM curation_edition_matches WHERE release_id=$1 AND (level='release_group' OR version_uncertain)`, e.ID).Scan(&owner)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	candidate, method, err := exactEdition(ctx, e, f)
	if err != nil {
		return false, err
	}
	if candidate != nil && candidate.ID != e.ExternalID {
		err = u.write(ctx, "replace_edition", func(batch, key string) error {
			return w.replaceEdition(ctx, u, e, owner, *candidate, method, batch, key)
		})
		if err == nil {
			return true, nil
		}
		if !errors.Is(err, errUnverifiedEdition) && !slices.Contains([]string{"revert_conflict", "suppressed", "occupied"}, failureCode(err)) {
			return false, err
		}
	}
	if modelUpgrade {
		return false, nil
	}
	state := u.releaseState
	res, err := w.db.ExecContext(ctx, `UPDATE curation_work_states s SET status='matched',result=result-'manual_recheck'-'retry',retry_count=0,requery_match_version=NULL,
 manual_requested_at=NULL,needs_work=false,next_attempt_at=$4,updated_at=now()
 WHERE subject='release' AND target_id=$1 AND generation=$2 AND updated_at=$3 AND manual_requested_at IS NOT DISTINCT FROM $5::timestamptz
 AND curation_release_file_digest(target_id)=$6 AND EXISTS (SELECT FROM curation_edition_matches WHERE release_id=$1 AND operation_id=$7)`, e.ID, state.Generation, state.UpdatedAt, w.opts.Now().Add(editionReviewInterval), state.ManualRequestedAt, e.FileDigest, owner)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if n == 0 && err == nil {
		return false, errReleaseChanged
	}
	return true, err
}

func (w *Worker) replaceEdition(ctx context.Context, u *unit, previous catalog.CurationEvidence, owner string, edition sources.Release, method, batch, key string) error {
	return w.writer.MatchWrite(ctx, operations.Origin{Source: "curation"}, "", func(tx *sql.Tx, writer *curation.Writer) error {
		id := previous.ID
		if err := lockMatchSelection(ctx, tx, id); err != nil {
			return err
		}
		if err := writer.LockEditionReview(ctx, tx, id); err != nil {
			return err
		}
		var current bool
		state := u.releaseState
		err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM curation_work_states s JOIN curation_eligible_releases e ON e.id=s.target_id
 JOIN curation_edition_matches m ON m.release_id=e.id WHERE s.subject='release' AND e.id=$1 AND m.operation_id=$2 AND (m.version_uncertain OR m.level='release_group')
 AND s.generation=$3 AND s.updated_at=$4 AND manual_requested_at IS NOT DISTINCT FROM $5::timestamptz FOR UPDATE OF s)`, id, owner, state.Generation, state.UpdatedAt, state.ManualRequestedAt).Scan(&current)
		if err != nil {
			return err
		}
		if !current {
			return errReleaseChanged
		}
		load := func() (catalog.CurationEvidence, error) {
			entries, err := catalog.LoadCurationEvidence(ctx, tx, []string{id}, writer.ArtworkExists)
			return entries[id], err
		}
		e, err := load()
		if err != nil {
			return err
		}
		if ReleaseDigest(e) != ReleaseDigest(previous) || e.FileDigest != previous.FileDigest || e.ExternalGroupID != edition.Group.ID {
			return errReleaseChanged
		}
		if err = writer.WithdrawEditionMatch(ctx, tx, owner); err != nil {
			return err
		}
		e, err = load()
		if err != nil {
			return err
		}
		local := curation.LocalSearchEvidence(e)
		local.Compilation = curation.CompilationEvidence(e)
		m := DecideAlbum(local, method, []sources.Release{edition})
		if m.Level != "release" || m.Release == nil || m.Release.ID != edition.ID {
			return errUnverifiedEdition
		}
		p, err := planMatch(ctx, tx, e, m)
		if err != nil {
			return err
		}
		p.links.RequireAll = true
		write := func(ctx context.Context, step string, fn func(string, string) error) error {
			err := fn(batch, curation.DerivedKey(key, step))
			if failureCode(err) == "nothing_to_apply" {
				return nil
			}
			return err
		}
		group, err := writeMatch(ctx, tx, writer, p, write, nil)
		if err != nil {
			return err
		}
		fresh, err := load()
		if err != nil {
			return err
		}
		if fresh.ExternalID != edition.ID || fresh.FileDigest != previous.FileDigest {
			return errReleaseChanged
		}
		now := w.opts.Now().UTC()
		state.Status = "matched"
		state.Generation++
		state.Attempts++
		state.MatchRuleVersion, state.RuleVersion, state.RequeryMatchVersion = MatchRuleVersion, MatchRuleVersion, 0
		state.Result = releaseResult(outcome{status: "matched", group: group, trackFields: "done", match: m})
		state.NextAttemptAt = nil
		state.RetryCount = 0
		if m.reviewEdition() {
			next := now.Add(editionReviewInterval)
			state.NextAttemptAt = &next
		}
		releaseInputs(fresh).record(&state)
		if err = curation.SaveWorkState(ctx, tx, state); err != nil {
			return err
		}
		if err = saveNameDifferences(ctx, tx, fresh, m); err != nil {
			return err
		}
		return curation.SaveReleaseMatchResult(ctx, tx, id, curation.ReleaseMatchResult{Source: "musicbrainz", Status: "matched", CheckedAt: &now, AcceptedDifferences: m.AcceptedDifferences})
	})
}
