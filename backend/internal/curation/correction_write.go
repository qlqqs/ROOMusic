package curation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"path"
	"slices"
	"strconv"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/catalog/metadata"
	"github.com/qlqq/roomusic/backend/internal/operations"
)

const correctionMode = "model_correction"

type correctionSnapshot struct {
	Release string          `json:"release_id"`
	Track   string          `json:"track_id,omitempty"`
	State   json.RawMessage `json:"state"`
}

type correctionSource struct {
	FillCitation
	Directory string `json:"directory,omitempty"`
	Path      string `json:"path,omitempty"`
	Cue       string `json:"cue,omitempty"`
}
type correctionValue struct {
	release, track, field, display, scan, value string
	sources                                     []correctionSource
	split                                       *LocalSplit
}

func correctionDisplay(field string) string {
	switch field {
	case "album":
		return "title"
	case "album_artist", "year", "edition", "catalog_number", "barcode", "title", "artist":
		return field
	}
	return ""
}

// 类型和介质保留原始线索、出处与撤销语义，另存显示用的规范值。
func correctionDisplayValue(field, value string) string {
	switch field {
	case "album_type":
		if types, valid := catalog.NormalizeAlbumTypes([]string{value}); valid && len(types) == 1 {
			return types[0]
		}
	case "medium":
		return metadata.NormalizeMediaType(value)
	}
	return ""
}

func correctionWrites(item FillItem, checks []FillCheck) []correctionValue {
	var out []correctionValue
	for _, r := range item.Releases {
		files := map[string]FillFile{}
		directories := map[string]bool{}
		for _, f := range r.Files {
			files[f.ID] = f
			directories[path.Dir(f.Path)] = true
		}
		byField := map[[2]string][]int{}
		var keys [][2]string
		for i, c := range checks {
			_, member := files[c.Source.File]
			if dir := c.Source.Directory; dir != "" {
				member = directories[dir] && (c.Target == r.ID || c.Field == "group" && c.Target == dir)
			}
			if !member || !c.Accepted || (!c.Different && correctionDisplay(c.Field) != "") {
				continue
			}
			if IsRoleCreditField(c.Field) {
				f := files[c.Target]
				split := LocalSplit{Target: f.TrackID, Role: c.Field, Ref: f.TrackID + "/" + c.Source.Tag + "/" + strconv.Itoa(*c.Source.Occurrence), Parts: c.Parts, Joins: c.Joins}
				out = append(out, correctionValue{release: r.ID, track: f.TrackID, field: c.Field, scan: c.Scan, value: c.Value, split: &split,
					sources: []correctionSource{{FillCitation: c.Source, Path: f.Path, Cue: f.Cue}}})
				continue
			}
			k := [2]string{c.Target, c.Field}
			if byField[k] == nil {
				keys = append(keys, k)
			}
			byField[k] = append(byField[k], i)
		}
		for _, k := range keys {
			indices := byField[k]
			c := checks[indices[0]]
			v := correctionValue{release: r.ID, track: files[c.Target].TrackID, field: c.Field, display: correctionDisplay(c.Field), scan: c.Scan, value: c.Value}
			for _, i := range indices {
				source := checks[i].Source
				f := files[source.File]
				src := correctionSource{FillCitation: source, Path: f.Path, Cue: f.Cue, Directory: source.Directory}
				src.FillCitation.Directory = ""
				v.sources = append(v.sources, src)
			}
			if fillArtist(c.Field) && len(indices) > 1 {
				split, ok := fillArtistSplit(files[c.Source.File], checks, indices)
				if !ok {
					continue
				}
				split.Target, split.Role = r.ID, "album_artist"
				if v.track != "" {
					split.Target, split.Role = v.track, "track_artist"
				}
				split.Ref = split.Target + "/scan/" + split.Role
				v.value = split.raw()
				v.split = &split
			}
			out = append(out, v)
		}
	}
	return out
}

// 一份范围的所有槽位和出处共用一个操作编号，撤销快照沿用已有的发行、曲目自动字段合同。
func (w *Writer) CompleteCorrection(ctx context.Context, run, batch, actor, model string, original FillItem, answers []FillCheck) error {
	ids := fillMembers(original)
	tx, err := w.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = governance.LockCatalogWrites(ctx, tx); err != nil {
		return err
	}
	var digest, previousOwner string
	err = tx.QueryRowContext(ctx, `SELECT source_digest,coalesce(operation_id::text,'') FROM curation_correction_scopes WHERE directory_key=$1 AND run_id=$2 FOR UPDATE`, original.ID, run).Scan(&digest, &previousOwner)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	rebuilt, err := loadFillScopes(ctx, tx, ids, nil, nil)
	if err != nil {
		return err
	}
	pos := slices.IndexFunc(rebuilt, func(i FillItem) bool {
		return i.ID == original.ID && i.Digest == original.Digest && i.Digest == digest && slices.Equal(fillMembers(i), ids)
	})
	if pos < 0 {
		if err = ProjectCorrectionScopes(ctx, tx, ids, nil); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE curation_correction_scopes SET status='waiting',run_id=NULL,claimed_at=NULL WHERE run_id=$1 AND directory_key=$2`, run, original.ID)
		if err != nil {
			return err
		}
		return tx.Commit()
	}
	beforeEvidence, err := catalog.LoadCurationEvidence(ctx, tx, ids)
	if err != nil {
		return err
	}
	item := rebuilt[pos]
	checks := CheckFillAnswers(item, answers)
	values := correctionWrites(item, checks)
	var owner string
	if len(values) > 0 {
		spec := operations.Spec{Type: correctionMode, ActorID: actor, Key: DerivedKey(run, item.ID), BatchID: batch, Fingerprint: operations.Fingerprint([]any{item.ID, item.Digest, checks}), Origin: &operations.Origin{Source: "curation", ProviderKind: "model", Provider: NormalizeProvider(model), Mode: correctionMode}}
		if err = checkExternalWriter(ctx, tx, spec); err != nil {
			return err
		}
		res, _, err := operations.RunInTx(ctx, tx, spec, func(ctx context.Context, tx *sql.Tx, op string) (operations.Outcome, error) {
			var before, after []correctionSnapshot
			var changed []operations.Target
			for _, v := range values {
				applied, b, a, err := writeCorrectionValue(ctx, tx, item, op, v)
				if err != nil {
					return operations.Outcome{}, err
				}
				if !applied {
					continue
				}
				if b != nil {
					before = append(before, correctionSnapshot{v.release, v.track, b})
					after = append(after, correctionSnapshot{v.release, v.track, a})
				}
				changed = append(changed, operations.Target{Type: "release", ID: v.release})
			}
			if len(changed) == 0 {
				return operations.Outcome{}, errNoCorrection
			}
			lock, err := governance.LockAutoRelease(ctx, tx, ids[0])
			if err != nil {
				return operations.Outcome{}, err
			}
			o, err := externalOutcome(ctx, lock, before, after)
			o.Targets = changed
			o.Response = map[string]string{"operation_id": op}
			return o, err
		})
		if err != nil && !errors.Is(err, errNoCorrection) {
			return err
		}
		owner = res.OperationID
	}
	raw, err := json.Marshal(checks)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE curation_correction_scopes SET status='done',attempts=least(3,attempts+1),result=$3,model=$4,operation_id=nullif($5,'')::uuid,finished_at=now(),run_id=NULL,claimed_at=NULL,last_error=NULL,next_attempt_at=NULL WHERE directory_key=$1 AND run_id=$2`, item.ID, run, raw, model, owner)
	if err != nil {
		return err
	}
	if err = refreshCorrectionRoleOwners(ctx, tx, []string{previousOwner, owner}, ""); err != nil {
		return err
	}
	afterEvidence, err := catalog.LoadCurationEvidence(ctx, tx, ids)
	if err != nil {
		return err
	}
	if err = requeueCorrectionChanges(ctx, tx, beforeEvidence, afterEvidence); err != nil {
		return err
	}
	if err = refreshCorrectionGroups(ctx, tx, ids, true, batch); err != nil {
		return err
	}
	if err = updateCorrectionGate(ctx, tx); err != nil {
		return err
	}
	return tx.Commit()
}

func requeueCorrectionChanges(ctx context.Context, tx *sql.Tx, beforeEvidence, afterEvidence map[string]catalog.CurationEvidence) error {
	for id, after := range afterEvidence {
		before := beforeEvidence[id]
		if ReleaseIdentityDigest(before) == ReleaseIdentityDigest(after) {
			continue
		}
		_, err := tx.ExecContext(ctx, `UPDATE curation_work_states SET needs_work=true,patrol_revision=patrol_revision+1,updated_at=now(),
 status=CASE WHEN status='matched' THEN status ELSE 'pending' END,
 next_attempt_at=CASE WHEN status='matched' THEN now() END,result=(result-'judge'-'retry') || CASE WHEN status='matched' AND $2 THEN '{"version_clues_changed":true}'::jsonb ELSE '{}' END,retry_count=0
 WHERE subject='release' AND target_id=$1 AND (status<>'matched' OR EXISTS(SELECT FROM curation_edition_matches WHERE release_id=$1 AND (level='release_group' OR version_uncertain)))`, id, before.ModelVersionClues != after.ModelVersionClues)
		if err != nil {
			return err
		}
	}
	return nil
}

var errNoCorrection = errors.New("范围内没有需要写入的修正")

func writeCorrectionValue(ctx context.Context, tx *sql.Tx, item FillItem, op string, v correctionValue) (bool, json.RawMessage, json.RawMessage, error) {
	kind, id := "release", v.release
	if v.track != "" {
		kind, id = "track", v.track
	}
	raw, err := json.Marshal(v.sources)
	if err != nil {
		return false, nil, nil, err
	}
	var before, after []byte
	if v.display == "" {
		subject, hash := "correction_"+v.field, operations.Fingerprint(v.value)
		if v.split != nil {
			subject, hash = "credit_parts_"+v.field, v.split.splitKey()
		}
		blocked, err := suppressionExists(ctx, tx, kind, id, subject, hash)
		if err != nil || blocked {
			return false, nil, nil, err
		}
		if v.split != nil {
			if err = storeLocalSplit(ctx, tx, op, *v.split); err != nil {
				return false, nil, nil, err
			}
		}
	} else {
		b, a, ok, err := writeCorrectionField(ctx, tx, op, kind, id, v, raw)
		if err != nil || !ok {
			return false, nil, nil, err
		}
		before, after = b, a
		v.value = metadata.NormalizeValue(v.value)
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO curation_correction_values(directory_key,source_digest,release_id,track_id,field,display_field,before_value,value,sources,operation_id,display_value)
 VALUES($1,$2,$3,nullif($4,'')::uuid,$5,nullif($6,''),coalesce($11::jsonb->'fields'->$6->>'effective',$7),$8,$9,$10,nullif($12,''))`, item.ID, item.Digest, v.release, v.track, v.field, v.display, v.scan, v.value, raw, op, before, correctionDisplayValue(v.field, v.value))
	return err == nil, before, after, err
}

// 最近最多二十个已完成范围，在同一模型或手动重试后的窗口内按字段数计。
const correctionWindow = `WITH recent AS (SELECT s.result FROM curation_correction_scopes s,curation_model_state m WHERE m.id AND s.status='done' AND (m.correction_since IS NULL OR s.finished_at>=m.correction_since) ORDER BY s.finished_at DESC,s.directory_key LIMIT 20), rates AS (SELECT count(*) n,count(*) FILTER(WHERE NOT (f->>'accepted')::boolean) rejected FROM recent CROSS JOIN LATERAL jsonb_array_elements(result) f) `

func updateCorrectionGate(ctx context.Context, tx *sql.Tx) error {
	if _, err := tx.ExecContext(ctx, `SELECT id FROM curation_model_state WHERE id FOR UPDATE`); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, correctionWindow+`UPDATE curation_model_state SET correction_pause='correction_rejections' FROM rates WHERE id AND n>=100 AND rejected*4>n`)
	return err
}

func writeCorrectionField(ctx context.Context, tx *sql.Tx, op, kind, id string, v correctionValue, sources json.RawMessage) ([]byte, []byte, bool, error) {
	var target autoFieldTarget
	var err error
	defs := catalog.CorrectableFields
	normalize := governance.NormalizeAutoFields
	if kind == "track" {
		target, err = governance.LockAutoTrack(ctx, tx, id)
		defs = catalog.TrackCorrectableFields
		normalize = governance.NormalizeTrackAutoFields
	} else {
		target, err = governance.LockAutoRelease(ctx, tx, id)
	}
	if err != nil {
		return nil, nil, false, err
	}
	manual, err := loadManualFields(ctx, tx, kind, id)
	if err != nil {
		return nil, nil, false, err
	}
	if _, ok := manual[v.display]; ok {
		return nil, nil, false, nil
	}
	var value any = v.value
	if v.display == "year" {
		value, err = strconv.Atoi(v.value)
		if err != nil {
			return nil, nil, false, err
		}
	}
	intents, err := normalize(map[string]catalog.CorrectionIntent{v.display: {Mode: catalog.CorrectionSet, Value: value}})
	if err != nil {
		return nil, nil, false, err
	}
	fields, applied, err := filterAutoFields(ctx, tx, kind, id, defs, target, intents, false, catalog.LevelModelLocal)
	if err != nil {
		return nil, nil, false, err
	}
	if applied.Skipped[v.display] == "unchanged" {
		current, _ := target.Current(v.display)
		var same bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM curation_correction_values WHERE operation_id=$1 AND coalesce(track_id,release_id)=$2 AND display_field=$3 AND sources=$4::jsonb)`, current.OperationID, id, v.display, sources).Scan(&same); err != nil {
			return nil, nil, false, err
		}
		if !same {
			fields = intents
		}
	}
	if len(fields) == 0 {
		return nil, nil, false, nil
	}
	if v.split != nil {
		s := v.split
		blocked, err := suppressionExists(ctx, tx, kind, id, "credit_parts_"+v.display, s.splitKey())
		if err != nil || blocked {
			return nil, nil, false, err
		}
		if err = storeLocalSplit(ctx, tx, op, *s); err != nil {
			return nil, nil, false, err
		}
	}
	o, err := target.Write(ctx, op, fields, catalog.LevelModelLocal, nil)
	if err != nil {
		return nil, nil, false, err
	}
	if fillArtist(v.field) {
		if err = refreshFieldArtistLinks(ctx, tx, v.release, op, nil); err != nil {
			return nil, nil, false, err
		}
	}
	before, err := json.Marshal(o.Before)
	if err != nil {
		return nil, nil, false, err
	}
	after, err := json.Marshal(o.After)
	return before, after, err == nil, err
}
