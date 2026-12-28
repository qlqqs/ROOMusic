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
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/sources"
)

const editionReviewInterval = 90 * 24 * time.Hour

var errUnverifiedEdition = errors.New("本地编号未能确认同组版本")

// 先用真实本地编号查候选；只有完整查询中唯一的同组精确命中才可接管对应。
func exactEdition(ctx context.Context, e catalog.CurationEvidence, f sources.ReleaseFinder, sameGroup groupCheck) (*sources.Release, string, error) {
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
	var barcodeHits, catalogHits []sources.Release
	details := make(map[string]sources.Release)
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
			if r.Group.ID != "" {
				if same, err := sameGroup(group, r.Group.ID); err != nil {
					return nil, "", err
				} else if !same {
					continue
				}
			}
			if detail, ok := details[r.ID]; ok {
				r = detail
			} else if !r.Complete || !completeRelease(&r) {
				id := r.ID
				r, err = queryResult(f.ReleaseByID(ctx, id))
				if err != nil {
					return nil, "", err
				}
				if r.ID == "" {
					continue
				}
				if !r.Complete || !completeRelease(&r) {
					return nil, "", sources.ErrInvalidResponse
				}
			}
			details[r.ID] = r
			hits, method := identifierHits(q, []sources.Release{r})
			if len(hits) == 0 {
				continue
			}
			if same, err := sameGroup(group, r.Group.ID); err != nil {
				return nil, "", err
			} else if !same {
				continue
			}
			if method == "barcode" {
				barcodeHits = append(barcodeHits, r)
			} else {
				catalogHits = append(catalogHits, r)
			}
		}
	}
	rows, method := barcodeHits, "barcode"
	if len(rows) == 0 {
		rows, method = catalogHits, "catalog_number"
	} else if len(catalogHits) > 0 {
		// 两种编号各自唯一时必须指向同版，目录号也不能指向条码候选之外的版本。
		for _, r := range catalogHits {
			if !slices.ContainsFunc(rows, func(b sources.Release) bool { return b.ID == r.ID }) {
				return nil, "", nil
			}
		}
	}
	if len(rows) == 1 {
		return &rows[0], method, nil
	}
	var editions []verifiedEdition
	for i := range rows {
		r := &rows[i]
		var c comparison
		c.compareRelease(e, method, *r)
		c.compareTracks(e, method, *r)
		// 旧对应在换版事务内撤回后再核实。这里先排除只允许认组的版本差异。
		for _, code := range c.conflicts {
			if editionDifference(code) {
				c.accepted = append(c.accepted, code)
			}
		}
		if len(catalogHits) > 0 {
			c.catalogExact = slices.ContainsFunc(catalogHits, func(hit sources.Release) bool { return hit.ID == r.ID })
		}
		editions = append(editions, verifiedEdition{r, c})
	}
	if v, ok := preferredEdition(e, editions); ok {
		if v.comparison.catalogExact {
			method = "catalog_number"
		}
		return v.release, method, nil
	}
	return nil, "", nil
}

func (w *Worker) reviewExactEdition(ctx context.Context, u *unit, e catalog.CurationEvidence, f sources.ReleaseFinder, sameGroup groupCheck, modelUpgrade bool) (bool, string, error) {
	var owner string
	err := w.db.QueryRowContext(ctx, `SELECT operation_id FROM curation_edition_matches WHERE release_id=$1 AND (level='release_group' OR version_uncertain)`, e.ID).Scan(&owner)
	if errors.Is(err, sql.ErrNoRows) {
		return false, "", nil
	}
	if err != nil {
		return false, "", err
	}
	// 从普通识别的断点恢复时，换版复核已经完成。
	if u.matchCursor.resume == "" {
		candidate, method, err := exactEdition(ctx, e, f, sameGroup)
		if err != nil {
			return false, "", err
		}
		if candidate != nil && candidate.ID != e.ExternalID {
			replaced, err := w.tryReplaceEdition(ctx, u, e, owner, MatchResult{Method: method, Release: candidate})
			if err != nil || replaced {
				return replaced, "", err
			}
		}
	}
	if modelUpgrade || u.matchCursor.EditionUpgrade {
		return false, owner, nil
	}
	state := u.releaseState
	res, err := w.db.ExecContext(ctx, `UPDATE curation_work_states s SET status='matched',result=result-'manual_recheck'-'retry',retry_count=0,requery_match_version=NULL,
 manual_requested_at=NULL,redo_requested_at=NULL,needs_work=false,next_attempt_at=$4,updated_at=now()
 WHERE subject='release' AND target_id=$1 AND generation=$2 AND updated_at=$3 AND `+sameEditionRequestSQL+`
 AND curation_release_file_digest(target_id)=$6 AND EXISTS (SELECT FROM curation_edition_matches WHERE release_id=$1 AND operation_id=$7)`, e.ID, state.Generation, state.UpdatedAt, w.opts.Now().Add(editionReviewInterval), state.ManualRequestedAt, e.FileDigest, owner)
	if err != nil {
		return false, "", err
	}
	n, err := res.RowsAffected()
	if n == 0 && err == nil {
		return false, "", errReleaseChanged
	}
	return true, "", err
}

// 升级识别只排除本次复核操作仍持有的对应，保留独立写入的对应和人工撤销标记。
func (w *Worker) editionUpgradeEvidence(ctx context.Context, e catalog.CurationEvidence, owner string) (catalog.CurationEvidence, error) {
	ids := []string{e.ID}
	tracks := make(map[string]int)
	for i, t := range e.Tracks {
		if t.ExternalID != "" {
			ids = append(ids, t.ID)
			tracks[t.ID] = i
		}
	}
	rows, err := w.db.QueryContext(ctx, `SELECT object_type,object_id,external_id FROM external_links
 WHERE source='musicbrainz' AND object_type IN ('release','release_group_match','track') AND object_id=ANY($1::uuid[]) AND operation_id=$2`, ids, owner)
	if err != nil {
		return e, err
	}
	defer rows.Close()
	e.Tracks = slices.Clone(e.Tracks)
	for rows.Next() {
		var kind, id, external string
		if err := rows.Scan(&kind, &id, &external); err != nil {
			return e, err
		}
		switch kind {
		case "release":
			if id == e.ID && external == e.ExternalID {
				e.ExternalID = ""
			}
		case "release_group_match":
			if id == e.ID && external == e.ReleaseGroupMatchID {
				e.ReleaseGroupMatchID = ""
			}
		case "track":
			if i, ok := tracks[id]; ok && e.Tracks[i].ExternalID == external {
				e.Tracks[i].ExternalID = ""
			}
		}
	}
	if e.ExternalID == "" {
		e.ExternalGroupID = e.ReleaseGroupMatchID
	}
	return e, rows.Err()
}

// 候选的汇总冲突码按出现次数选取，须逐项确认阻挡确实只来自旧对应。
func (w *Worker) blockedOnlyByEdition(ctx context.Context, e catalog.CurationEvidence, owner string, m MatchResult) (bool, error) {
	if m.Status != "no_usable_candidates" || len(m.Candidates) == 0 {
		return false, nil
	}
	for _, c := range m.Candidates {
		if len(c.Conflicts) != 1 || c.Conflicts[0] != "existing_link" {
			return false, nil
		}
	}
	candidates := slices.Clone(m.Candidates)
	if markBlocked(e, m.Mode, candidates) != len(candidates) {
		return false, nil
	}
	search, err := w.editionUpgradeEvidence(ctx, e, owner)
	if err != nil {
		return false, err
	}
	return markBlocked(search, m.Mode, candidates) == 0, nil
}

// 按同一份输入重新识别后才改动旧对应。未读全或无法区分的候选继续保留原对应。
func (w *Worker) finishEditionUpgrade(ctx context.Context, u *unit, e catalog.CurationEvidence, owner string, m MatchResult, sameGroup groupCheck) error {
	if err := w.ready(ctx); err != nil {
		return err
	}
	if err := w.sources.Check(ctx, "musicbrainz"); err != nil {
		return err
	}
	same := m.Status == "matched" && (e.ExternalID != "" && m.Level == "release" && m.Release != nil && m.Release.ID == e.ExternalID ||
		e.ReleaseGroupMatchID != "" && (m.GroupID == e.ReleaseGroupMatchID || m.Release != nil && m.Release.Group.ID == e.ReleaseGroupMatchID))
	onlyOwnLinks, err := w.blockedOnlyByEdition(ctx, e, owner, m)
	if err != nil {
		return err
	}
	inconclusive := onlyOwnLinks || m.Snapshot.Unverified || slices.ContainsFunc(m.Conflicts, func(code string) bool {
		switch code {
		case "list_truncated", "request_limit", "ambiguous", "too_many", "ambiguous_editions", "different_release_groups", "insufficient_evidence", "acoustid_sparse", "acoustid_spread", "isrc_spread", "disc_fuzzy":
			return true
		}
		return false
	})
	exact := m.Status == "matched" && m.Level == "release" && m.Release != nil
	inGroup := false
	if !inconclusive && exact && m.Release.ID != e.ExternalID {
		if inGroup, err = sameGroup(e.ExternalGroupID, m.Release.Group.ID); err != nil {
			return err
		}
	}
	if inGroup && e.ExternalID != "" {
		// 版本存疑的发行认到同组另一版，算没有结论。
		inconclusive = true
	} else if inGroup {
		replaced, err := w.tryReplaceEdition(ctx, u, e, owner, m)
		if err != nil {
			return err
		}
		if replaced {
			return errReleaseChanged
		}
		// 换版受阻时事务已回滚，沿用原对应和原版次差异，安排下次复核。
		same, inconclusive = false, true
	}
	state := u.releaseState
	tx, err := w.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := lockEditionEvidence(ctx, tx, w.writer, state, e, owner, true); err != nil {
		return err
	}
	review, err := previousReview(state)
	if err != nil {
		return err
	}
	// 版本线索只可缩小同组候选。此次复核未选出具体版本时，保留原对应。
	if review.VersionCluesChanged && !same {
		inconclusive = true
	}
	if same || inconclusive {
		now := w.opts.Now().UTC()
		var next *time.Time
		if inconclusive || e.ReleaseGroupMatchID != "" || m.reviewEdition() {
			at := now.Add(editionReviewInterval)
			next = &at
		}
		if _, err := tx.ExecContext(ctx, `UPDATE curation_work_states SET status='matched',rule_version=$2,match_rule_version=$2,requery_match_version=NULL,
 next_attempt_at=$3,retry_count=0,manual_requested_at=NULL,redo_requested_at=NULL,needs_work=false,
 result=(result-'retry'-'manual_recheck'-'version_clues_changed') || CASE WHEN $4 THEN jsonb_build_object('accepted_differences',coalesce($5::text[],'{}')) ELSE '{}'::jsonb END,updated_at=now()
 WHERE subject='release' AND target_id=$1`, e.ID, MatchRuleVersion, next, same, m.AcceptedDifferences); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE curation_release_match_results SET checked_at=$2,
 accepted_differences=CASE WHEN $4 THEN coalesce($5::text[],'{}') ELSE accepted_differences END,
 multiple_editions=CASE WHEN $4 THEN $6 ELSE multiple_editions END WHERE release_id=$1 AND match_operation_id=$3`,
			e.ID, now, owner, same, m.AcceptedDifferences, m.MultipleEditions); err != nil {
			return err
		}
	} else if err := w.withdrawAndRequeue(ctx, tx, e.ID, owner, "edition-upgrade-recheck", i18n.T("规则升级后重新核对不通过", "Verification failed under the updated matching rules.")); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return errReleaseChanged
}

// 撤回程序自己写的对应并重新排队，下一轮按普通识别写入新的结论。规则撤回不生成“不再提出”标记。
func (w *Worker) withdrawAndRequeue(ctx context.Context, tx *sql.Tx, id, owner, scope string, basis i18n.Text) error {
	if err := w.writer.WithdrawEditionMatch(ctx, tx, owner, scope, basis); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM curation_release_match_results WHERE release_id=$1 AND source='musicbrainz' AND match_operation_id=$2`, id, owner); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `UPDATE curation_work_states SET status='pending',generation=generation+1,result='{}',input_digest='',identity_digest=NULL,
 requery_match_version=NULL,next_attempt_at=NULL,retry_count=0,needs_work=true,updated_at=now() WHERE subject='release' AND target_id=$1`, id)
	return err
}

// editionOwned 要求这次复核的对应仍在版次存疑或只认到组的结论里；全部重新查询和已有对应的核对不要求。
func lockEditionEvidence(ctx context.Context, tx *sql.Tx, writer *curation.Writer, state curation.WorkState, previous catalog.CurationEvidence, owner string, editionOwned bool) error {
	id := previous.ID
	if err := lockMatchSelection(ctx, tx, id); err != nil {
		return err
	}
	if err := writer.LockEditionReview(ctx, tx, id); err != nil {
		return err
	}
	review, err := previousReview(state)
	if err != nil {
		return err
	}
	full := stateFullRequery(state, review)
	if full {
		active, err := requeryOwner(ctx, tx, previous)
		if err != nil {
			return err
		}
		if active != owner {
			return errReleaseChanged
		}
	}
	var current bool
	err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM curation_work_states s JOIN curation_eligible_releases e ON e.id=s.target_id
 WHERE s.subject='release' AND e.id=$1 AND ($6 OR EXISTS (SELECT FROM curation_edition_matches m WHERE m.release_id=e.id
 AND m.operation_id=nullif($2,'')::uuid AND (m.version_uncertain OR m.level='release_group')))
 AND s.generation=$3 AND s.updated_at=$4 AND `+sameEditionRequestSQL+` FOR UPDATE OF s)`,
		id, owner, state.Generation, state.UpdatedAt, state.ManualRequestedAt, full || !editionOwned).Scan(&current)
	if err != nil {
		return err
	}
	if !current {
		return errReleaseChanged
	}
	entries, err := catalog.LoadCurationEvidence(ctx, tx, []string{id}, writer.ArtworkExists)
	if err != nil {
		return err
	}
	if fresh := entries[id]; fresh.FileDigest != previous.FileDigest || ReleaseDigest(fresh) != ReleaseDigest(previous) {
		return errReleaseChanged
	}
	return nil
}

func (w *Worker) tryReplaceEdition(ctx context.Context, u *unit, e catalog.CurationEvidence, owner string, m MatchResult) (bool, error) {
	step := "replace_edition"
	if m.Status == "matched" {
		step = "upgrade_to_edition"
	}
	var committed bool
	err := u.write(ctx, step, func(batch, key string) error {
		err := w.replaceEdition(ctx, u, e, owner, m, batch, key)
		committed = err == nil
		return err
	})
	if errors.Is(err, errUnverifiedEdition) || slices.Contains([]string{"revert_conflict", "suppressed", "occupied"}, failureCode(err)) {
		return false, nil
	}
	return committed, err
}

// 调用方已确认 m 里的版本与现有对应同组。
func (w *Worker) replaceEdition(ctx context.Context, u *unit, previous catalog.CurationEvidence, owner string, m MatchResult, batch, key string) error {
	edition := m.Release
	// 升级重查已有完整识别结论；精确编号查询得到的候选需要在撤回旧对应后核对。
	verified := m.Status == "matched"
	scope, basis := "exact-edition", i18n.T("本地编号精确命中同组版本", "The local ID matches an edition in the same release group.")
	if verified {
		scope, basis = "edition-upgrade-match", i18n.T("规则升级后认到确切版本", "The updated rules identified the exact edition.")
		review, err := previousReview(u.releaseState)
		if err != nil {
			return err
		}
		if stateFullRequery(u.releaseState, review) {
			scope, basis = "full-requery-edition", i18n.T("全部重新查询后认到同组确切版本", "A full lookup identified the exact edition in the same release group.")
		} else if review.VersionCluesChanged {
			basis = i18n.T("本地版本线索变化后认到确切版本", "Updated local edition information identified the exact edition.")
		}
	}
	return w.writer.MatchWrite(ctx, operations.Origin{Source: "curation"}, "", func(tx *sql.Tx, writer *curation.Writer) error {
		id := previous.ID
		state := u.releaseState
		if err := lockEditionEvidence(ctx, tx, writer, state, previous, owner, true); err != nil {
			return err
		}
		load := func() (catalog.CurationEvidence, error) {
			entries, err := catalog.LoadCurationEvidence(ctx, tx, []string{id}, writer.ArtworkExists)
			return entries[id], err
		}
		if err := writer.WithdrawEditionMatch(ctx, tx, owner, scope, basis); err != nil {
			return err
		}
		e, err := load()
		if err != nil {
			return err
		}
		if !verified {
			local := curation.LocalSearchEvidence(e)
			local.Compilation = curation.CompilationEvidence(e)
			m = DecideAlbum(local, m.Method, []sources.Release{*edition})
			if m.Level != "release" || m.Release == nil || m.Release.ID != edition.ID {
				return errUnverifiedEdition
			}
		}
		p, err := planMatch(ctx, tx, e, m)
		if err != nil {
			return err
		}
		p.links.RequireAll = true
		if verified {
			p.links.Source.BasisText = basis
		}
		write := func(ctx context.Context, step string, fn func(string, string) error) error {
			err := fn(batch, curation.DerivedKey(key, step))
			if failureCode(err) == "nothing_to_apply" {
				return nil
			}
			return err
		}
		group, err := writeMatch(ctx, writer, p, write, nil)
		if err != nil {
			return err
		}
		fresh, err := load()
		if err != nil {
			return err
		}
		if fresh.FileDigest != previous.FileDigest {
			return errReleaseChanged
		}
		if fresh.ExternalID != edition.ID {
			return errUnverifiedEdition
		}
		now := w.opts.Now().UTC()
		state.Status = "matched"
		state.Generation++
		state.Attempts++
		state.MatchRuleVersion, state.RuleVersion, state.RequeryMatchVersion = MatchRuleVersion, MatchRuleVersion, 0
		state.Result = releaseResult(outcome{status: "matched", snapshotID: p.snapshotID, group: group, trackFields: "done", match: m})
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
		return curation.SaveReleaseMatchResult(ctx, tx, id, curation.ReleaseMatchResult{SnapshotID: p.snapshotID, Source: "musicbrainz", Status: "matched", CheckedAt: &now, AcceptedDifferences: m.AcceptedDifferences})
	})
}
