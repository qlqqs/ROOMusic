package curation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"path"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/catalog/metadata"
	"github.com/qlqq/roomusic/backend/internal/operations"
)

const correctionMode = "model_correction"

type correctionSource struct {
	FillCitation
	ModelArtist string `json:"model_artist,omitempty"`
	Directory   string `json:"directory,omitempty"`
	Path        string `json:"path,omitempty"`
	Cue         string `json:"cue,omitempty"`
}
type correctionValue struct {
	release, track, field, display, scan, value string
	unverified                                  bool
	reviewBasis                                 []FillCheck
	sources                                     []correctionSource
	split                                       *LocalSplit
}

func correctionDisplay(field string) string {
	switch field {
	case "album":
		return "title"
	case "album_type":
		return "album_types"
	case "region":
		return "country"
	case "medium":
		return "media_type"
	case "album_artist", "year", "edition", "catalog_number", "barcode", "title", "artist", "label", "genre", "release_date", "isrc":
		return field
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
		type groupKey struct {
			target, field string
			row           int
		}
		byField := map[groupKey][]int{}
		var keys []groupKey
		for i, c := range checks {
			if c.omitted || c.sameFeaturedArtist {
				continue
			}
			_, member := files[c.Source.File]
			if dir := c.Source.Directory; dir != "" {
				member = directories[dir] && c.Target == r.ID
			}
			if c.Unverified {
				_, track := files[c.Target]
				member = c.Target == r.ID || track
			}
			if !member || !c.Accepted && !c.Unverified {
				continue
			}
			if IsRoleCreditField(c.Field) && !c.Unverified {
				f := files[c.Target]
				split := LocalSplit{Target: f.TrackID, Role: c.Field, Ref: f.TrackID + "/" + c.Source.Tag + "/" + strconv.Itoa(*c.Source.Occurrence), Parts: c.Parts, Joins: c.Joins}
				out = append(out, correctionValue{release: r.ID, track: f.TrackID, field: c.Field, scan: c.Scan, value: c.Value, split: &split,
					sources: []correctionSource{{FillCitation: c.Source, Path: f.Path, Cue: f.Cue}}})
				continue
			}
			k := groupKey{target: c.Target, field: c.Field}
			// 流派每一行都有独立出处，按提交顺序写入后才合成列表。
			if c.Field == "genre" || c.Unverified && !fillArtist(c.Field) {
				k.row = i
			}
			if byField[k] == nil {
				keys = append(keys, k)
			}
			byField[k] = append(byField[k], i)
		}
		for _, k := range keys {
			indices := byField[k]
			c := checks[indices[0]]
			v := correctionValue{release: r.ID, track: files[c.Target].TrackID, field: c.Field, display: correctionDisplay(c.Field), scan: c.Scan, value: c.Value}
			artistSplit := fillArtist(c.Field) && len(indices) > 1
			// 多行署名还保存姓名顺序和连接词，Different 只比较姓名集合。
			if v.display != "" && !artistSplit && !c.Different && !c.Unverified {
				continue
			}
			for _, i := range indices {
				if checks[i].Unverified {
					basis := checks[i]
					if basis.reviewBasis != nil {
						basis = *basis.reviewBasis
					}
					v.reviewBasis = append(v.reviewBasis, basis)
				}
				source := checks[i].Source
				f := files[source.File]
				src := correctionSource{FillCitation: source, Path: f.Path, Cue: f.Cue, Directory: source.Directory}
				src.FillCitation.Directory = ""
				v.sources = append(v.sources, src)
			}
			if artistSplit && len(v.reviewBasis) > 0 {
				var names []string
				for _, i := range indices {
					names = append(names, checks[i].Value)
				}
				v.value = strings.Join(names, " / ")
			} else if artistSplit {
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
				if split.Joins[0] == "" {
					// 多值标签没有原文连接词，目录显示沿用扫描的多人分隔符。
					v.value = strings.Join(split.Parts, " / ")
				}
				v.split = &split
			}
			if f := files[c.Target]; c.Field == "artist" && f.ScanTags.TitleFeaturedArtist != "" {
				var proposed []string
				for _, i := range indices {
					proposed = append(proposed, checks[i].Value)
				}
				v.addTitleGuests(f.missingTitleGuests(strings.Join(proposed, " / ")), proposed)
			}
			out = append(out, v)
		}
	}
	return out
}

func (v *correctionValue) addTitleGuests(added, proposed []string) {
	if len(added) == 0 {
		return
	}
	v.value += " feat. " + strings.Join(added, " / ")
	// 重核时还原模型各行，引用仍只校验模型提交的那部分。
	for i, name := range proposed {
		v.sources[i].ModelArtist = name
	}
	if s := v.split; s != nil {
		// 多值标签的空连接词在合成展示中使用斜杠。
		if s.Joins[0] == "" {
			for i := range s.Joins {
				s.Joins[i] = " / "
			}
		}
		s.Parts = append(s.Parts, added...)
		s.Joins = append(s.Joins, " feat. ")
		for range added[1:] {
			s.Joins = append(s.Joins, " / ")
		}
	}
}

// 同一范围的值和出处共用一个操作编号。
func (w *Writer) CompleteCorrection(ctx context.Context, run, batch, actor, model string, original FillItem, answers []FillCheck, slots ...map[FillSlot]string) error {
	ids := fillMembers(original)
	tx, err := w.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	ctx = governance.CatalogWriteBatchContext(tx)(ctx)
	if err = governance.LockCatalogWrites(ctx, tx); err != nil {
		return err
	}
	var digest, previousOwner string
	var redo bool
	err = tx.QueryRowContext(ctx, `SELECT source_digest,coalesce(operation_id::text,''),status='done'
 FROM curation_correction_scopes WHERE directory_key=$1 AND run_id=$2 FOR UPDATE`, original.ID, run).Scan(&digest, &previousOwner, &redo)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	beforeEvidence, err := catalog.LoadCurationEvidence(ctx, tx, ids)
	if err != nil {
		return err
	}
	rebuilt, err := loadFillScopes(ctx, tx, ids, beforeEvidence, nil)
	if err != nil {
		return err
	}
	pos := slices.IndexFunc(rebuilt, func(i FillItem) bool {
		return i.ID == original.ID && i.Digest == original.Digest && i.Digest == digest && slices.Equal(fillMembers(i), ids)
	})
	if pos < 0 {
		if err = ProjectCorrectionScopes(ctx, tx, ids, beforeEvidence); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, releaseCorrectionClaims+` WHERE run_id=$1 AND directory_key=$2`, run, original.ID)
		if err != nil {
			return err
		}
		return tx.Commit()
	}
	item := rebuilt[pos]
	if len(slots) != 0 && previousOwner != "" {
		answers, err = carryCorrectionAnswers(ctx, tx, item, answers, slots[0])
		if err != nil {
			return err
		}
	}
	checks := CheckFillAnswers(item, answers)
	projectionIDs, err := storeCheckedCorrection(ctx, tx, item, checks, beforeEvidence, correctionCompletion{
		actor: actor, batch: batch, model: model, operationKey: DerivedKey(run, item.ID),
		previousOwner: previousOwner, compare: redo, modelAttempt: true,
	})
	if err != nil {
		return err
	}
	return w.commitProjectionChanges(tx, projectionIDs)
}

func carryCorrectionAnswers(ctx context.Context, tx *sql.Tx, item FillItem, answers []FillCheck, slots map[FillSlot]string) ([]FillCheck, error) {
	var kept []FillSlot
	WalkFillSlots(item.Releases, func(key FillSlot, _ int) {
		if slots[key] == "keep" {
			kept = append(kept, key)
		}
	})
	if len(kept) == 0 {
		return answers, nil
	}
	previous, err := previousCorrection(ctx, tx, item)
	if err != nil {
		return nil, err
	}
	for _, key := range kept {
		for _, c := range previous[key] {
			c.Carried = true
			answers = append(answers, c)
		}
	}
	return answers, nil
}

// asked 非空表示本地复核只沿用了部分答案：写入沿用的值，已完成的范围带着操作和结果回到等待，由模型再问一次。
type correctionCompletion struct {
	actor, batch, model, operationKey, previousOwner  string
	compare, modelAttempt, requestRedo, sourceChanged bool
	asked                                             map[FillSlot]bool
}

// 调用方持有目录写锁和范围行锁。模型完成与本地复核共用整轮替换和投影刷新。
func storeCheckedCorrection(ctx context.Context, tx *sql.Tx, item FillItem, checks []FillCheck, beforeEvidence map[string]catalog.CurationEvidence, completion correctionCompletion) ([]string, error) {
	ids := fillMembers(item)
	unchanged := false
	values := correctionWrites(item, checks)
	checks = slices.DeleteFunc(checks, func(c FillCheck) bool { return c.omitted })
	var owner string
	if len(values) > 0 {
		spec := operations.Spec{Type: correctionMode, ActorID: completion.actor, Key: completion.operationKey, BatchID: completion.batch, Fingerprint: operations.Fingerprint([]any{item.ID, item.Digest, checks}), Origin: &operations.Origin{Source: "curation", ProviderKind: "model", Provider: NormalizeProvider(completion.model), Mode: correctionMode}}
		if err := checkExternalWriter(ctx, tx, spec); err != nil {
			return nil, err
		}
		compare := completion.compare && completion.previousOwner != ""
		res, _, err := operations.RunInTx(ctx, tx, spec, func(ctx context.Context, tx *sql.Tx, op string) (operations.Outcome, error) {
			if compare {
				if _, err := tx.ExecContext(ctx, "SAVEPOINT correction_redo_values"); err != nil {
					return operations.Outcome{}, err
				}
			}
			var changed []operations.Target
			for _, v := range values {
				applied, err := writeCorrectionValue(ctx, tx, item, op, v)
				if err != nil {
					return operations.Outcome{}, err
				}
				if !applied {
					continue
				}
				changed = append(changed, operations.Target{Type: "release", ID: v.release})
			}
			if compare {
				unchanged, err := compareCorrectionRedoValues(ctx, tx, item, completion.previousOwner, op)
				if err != nil {
					return operations.Outcome{}, err
				}
				if unchanged {
					if _, err = tx.ExecContext(ctx, "ROLLBACK TO SAVEPOINT correction_redo_values"); err != nil {
						return operations.Outcome{}, err
					}
				}
				if _, err = tx.ExecContext(ctx, "RELEASE SAVEPOINT correction_redo_values"); err != nil {
					return operations.Outcome{}, err
				}
				if unchanged {
					return operations.Outcome{}, errUnchangedCorrection
				}
			}
			if len(changed) == 0 {
				return operations.Outcome{}, errNoCorrection
			}
			lock, err := governance.LockAutoRelease(ctx, tx, ids[0])
			if err != nil {
				return operations.Outcome{}, err
			}
			o, err := externalOutcome(ctx, lock, nil, nil)
			o.Targets = changed
			o.Response = map[string]string{"operation_id": op}
			return o, err
		})
		switch {
		case errors.Is(err, errUnchangedCorrection):
			unchanged = true
			owner = completion.previousOwner
			if completion.sourceChanged {
				if _, err := tx.ExecContext(ctx, `UPDATE curation_correction_values SET source_digest=$2 WHERE operation_id=$1 AND directory_key=$3`, owner, item.Digest, item.ID); err != nil {
					return nil, err
				}
			}
		case err == nil, errors.Is(err, errNoCorrection):
			owner = res.OperationID
		default:
			return nil, err
		}
	}
	raw, err := marshalCorrectionChecks(item, checks, owner != "", completion.asked)
	if err != nil {
		return nil, err
	}
	// 模型答完一次，提问就还清了。本地复核不替代提问：等待中的仍等待，已完成的只在还有格要问时回到等待。
	// 等待行上的请求时间专指单张手动重试，由已完成转为等待时置空。要求重做与回到等待都从零计次，否则下一次失败就搁置。
	_, err = tx.ExecContext(ctx, `UPDATE curation_correction_scopes SET status=CASE WHEN NOT $2 AND (status='waiting' OR $8) THEN 'waiting' ELSE 'done' END,
 attempts=CASE WHEN $2 THEN least(3,attempts+1) WHEN $7 OR $8 THEN 0 ELSE attempts END,result=$3,model=$4,operation_id=nullif($5,'')::uuid,verify_version=$6,
 finished_at=CASE WHEN $2 THEN now() ELSE finished_at END,run_id=NULL,claimed_at=NULL,last_error=NULL,next_attempt_at=NULL,
 redo_requested_at=CASE WHEN $2 THEN NULL WHEN status='waiting' THEN redo_requested_at WHEN $8 THEN NULL WHEN $7 THEN coalesce(redo_requested_at,now()) ELSE redo_requested_at END
 WHERE directory_key=$1`, item.ID, completion.modelAttempt, raw, completion.model, owner, FillVerifyVersion, completion.requestRedo, completion.asked != nil)
	if err != nil {
		return nil, err
	}
	// 摘要变化时旧值已从投影撤下，即使沿用原操作也须重新发布。
	if (unchanged && !completion.sourceChanged) || (completion.compare && owner == "" && completion.previousOwner == "") {
		return nil, updateCorrectionGate(ctx, tx)
	}
	if err = refreshCorrectionFields(ctx, tx, []correctionOwner{{completion.previousOwner, ids}, {owner, ids}}, ids); err != nil {
		return nil, err
	}
	afterEvidence, err := catalog.LoadCurationEvidence(ctx, tx, ids)
	if err != nil {
		return nil, err
	}
	if err = requeueCorrectionChanges(ctx, tx, beforeEvidence, afterEvidence); err != nil {
		return nil, err
	}
	projectionIDs := ids
	if err = refreshLocalAlbumGroups(ctx, tx, ids, &projectionIDs); err != nil {
		return nil, err
	}
	return projectionIDs, updateCorrectionGate(ctx, tx)
}

func requeueCorrectionChanges(ctx context.Context, tx *sql.Tx, beforeEvidence, afterEvidence map[string]catalog.CurationEvidence) error {
	for id, after := range afterEvidence {
		before := beforeEvidence[id]
		if ReleaseIdentityDigest(before) == ReleaseIdentityDigest(after) {
			continue
		}
		err := governance.RequeueCorrectionEvidence(ctx, tx, id, before.ModelVersionClues != after.ModelVersionClues)
		if err != nil {
			return err
		}
	}
	return nil
}

var errNoCorrection = errors.New("范围内没有需要写入的修正")
var errUnchangedCorrection = errors.New("重做范围的修正值和出处未变")

// 先按本轮的抑制规则生成实际写入，再比较整轮的值、出处和署名拆分。旧操作可以分到几个范围，两边都只看本范围。
func compareCorrectionRedoValues(ctx context.Context, tx *sql.Tx, item FillItem, previous, current string) (bool, error) {
	targets := fillMembers(item)
	for _, r := range item.Releases {
		for _, f := range r.Files {
			targets = append(targets, f.TrackID)
		}
	}
	var unchanged bool
	err := tx.QueryRowContext(ctx, `SELECT count(DISTINCT ROW(
 ARRAY(SELECT to_jsonb(v)-ARRAY['id','operation_id','unverified','source_digest'] FROM curation_correction_values v
       WHERE v.operation_id=owner.id AND v.directory_key=$3 AND v.field<>'group'
       ORDER BY v.release_id,v.track_id,v.field,CASE WHEN v.field<>'genre' THEN v.sources END,v.id),
 ARRAY(SELECT to_jsonb(p)-'operation_id' FROM local_credit_parts p
       WHERE p.operation_id=owner.id AND p.target_id=ANY($4::uuid[]) ORDER BY p.target_id,p.role,p.source_ref)
 ))=1 FROM unnest(ARRAY[$1::uuid,$2::uuid]) owner(id)`, previous, current, item.ID, targets).Scan(&unchanged)
	return unchanged, err
}

func correctionIntent(field, value string, albumTypes []string) (catalog.CorrectionIntent, error) {
	intent := catalog.CorrectionIntent{Mode: catalog.CorrectionSet, Value: metadata.NormalizeValue(value)}
	switch field {
	case "year":
		year, err := strconv.Atoi(value)
		if err != nil {
			return intent, err
		}
		intent.Value = year
	case "album_types":
		if albumTypes == nil {
			// 升级前的单值按当时的显示值撤销。
			albumTypes = []string{value}
			if types, ok := metadata.NormalizeAlbumTypes(albumTypes); ok {
				albumTypes = types
			}
		}
		intent.Value = albumTypes
	case "genre":
		intent.Value = []string{metadata.NormalizeValue(value)}
	case "isrc":
		intent.Value = []string{strings.ReplaceAll(value, "-", "")}
	case "media_type":
		family := metadata.MediaFamily(value)
		if family == "" {
			family = metadata.NormalizeMediaType(value)
		}
		intent.Value = family
	}
	return intent, nil
}

func writeCorrectionValue(ctx context.Context, tx *sql.Tx, item FillItem, op string, v correctionValue) (bool, error) {
	kind, id := "release", v.release
	if v.track != "" {
		kind, id = "track", v.track
	}
	legacyClue := v.field == "album_type" || v.field == "region" || v.field == "medium"
	// 沿用旧版按线索原文写入的抑制，再检查当前显示字段的值。
	if v.display == "" || legacyClue {
		blocked, err := suppressionExists(ctx, tx, kind, id, "correction_"+v.field, operations.Fingerprint(v.value))
		if err != nil || blocked {
			return false, err
		}
	}
	field := v.field
	var albumTypes []string
	if v.field == "album_type" {
		albumTypes = mergedFillAlbumTypes(v.scan, v.value)
	}
	if v.display != "" {
		intent, err := correctionIntent(v.display, v.value, albumTypes)
		if err != nil {
			return false, err
		}
		blocked, err := governance.FieldSuppressed(ctx, tx, kind, id, v.display, intent)
		if err != nil || blocked {
			return false, err
		}
		if legacyClue {
			// 0128 起撤销按显示值抑制；新规则归一或合并后，仍须尊重旧显示值的抑制。
			previous := intent
			switch v.field {
			case "album_type":
				previous, err = correctionIntent(v.display, v.value, nil)
			case "medium":
				previous.Value = metadata.NormalizeMediaType(v.value)
			}
			if err != nil {
				return false, err
			}
			if !reflect.DeepEqual(previous.Value, intent.Value) {
				blocked, err = governance.FieldSuppressed(ctx, tx, kind, id, v.display, previous)
				if err != nil || blocked {
					return false, err
				}
			}
		}
		field = v.display
		if v.field == "medium" {
			if family := metadata.MediaFamily(v.value); family != "" {
				v.value = family
			} else {
				v.value = metadata.NormalizeValue(v.value)
			}
		} else if !legacyClue {
			v.value = metadata.NormalizeValue(v.value)
		}
	} else if IsRoleCreditField(v.field) {
		field = "role_credits"
	}
	var basis []byte
	err := tx.QueryRowContext(ctx, `SELECT coalesce((SELECT scan_basis FROM catalog_layer_values
		WHERE release_id=$1 AND track_id IS NOT DISTINCT FROM nullif($2,'')::uuid
		AND field=$3 AND layer='scan'),'null'::jsonb)`, v.release, v.track, field).Scan(&basis)
	if err != nil {
		return false, err
	}
	if v.split != nil {
		field := v.display
		if field == "" {
			field = v.field
		}
		blocked, err := suppressionExists(ctx, tx, kind, id, "credit_parts_"+field, v.split.splitKey())
		if err != nil || blocked {
			return false, err
		}
		if err = storeLocalSplit(ctx, tx, op, *v.split); err != nil {
			return false, err
		}
	}
	raw, err := json.Marshal(v.sources)
	if err != nil {
		return false, err
	}
	var reviewBasis []byte
	if len(v.reviewBasis) != 0 {
		reviewBasis, err = json.Marshal(v.reviewBasis)
		if err != nil {
			return false, err
		}
	}
	// 核实状态只记在值行上：同一范围同一目标字段的同一值被核实过，整轮替换后仍算已核实。
	_, err = tx.ExecContext(ctx, `INSERT INTO curation_correction_values(directory_key,source_digest,release_id,track_id,field,display_field,before_value,value,sources,operation_id,scan_basis,album_types,unverified,review_basis)
 VALUES($1,$2,$3,nullif($4,'')::uuid,$5,nullif($6,''),$7,$8,$9,$10,$11,nullif($12::text[],ARRAY[$8::text]),
 $13 AND coalesce((SELECT p.unverified FROM curation_correction_values p WHERE p.directory_key=$1 AND p.release_id=$3
  AND p.track_id IS NOT DISTINCT FROM nullif($4,'')::uuid AND p.field=$5 AND p.value=$8 AND p.review_basis IS NOT NULL AND p.withdrawn_by IS NULL
  ORDER BY p.id DESC LIMIT 1),true),$14)`, item.ID, item.Digest, v.release, v.track, v.field, v.display, v.scan, v.value, raw, op, basis, albumTypes, reviewBasis != nil, reviewBasis)
	return err == nil, err
}

// 最近最多一百个已完成范围，在同一模型或手动重试后的窗口内按字段数计。范围以专辑为单位，二十个往往凑不够一百个字段。
const correctionWindow = `WITH recent AS (SELECT s.result FROM curation_correction_scopes s,curation_model_state m WHERE m.id AND s.status='done' AND (m.correction_since IS NULL OR s.finished_at>=m.correction_since) ORDER BY s.finished_at DESC,s.directory_key LIMIT 100), rates AS (SELECT count(*) n,count(*) FILTER(WHERE NOT (f->>'accepted')::boolean) rejected FROM recent CROSS JOIN LATERAL jsonb_array_elements(result) f WHERE f->>'field' IS DISTINCT FROM 'group'
 AND NOT coalesce((f->>'carried')::boolean,false)) `

func updateCorrectionGate(ctx context.Context, tx *sql.Tx) error {
	if _, err := tx.ExecContext(ctx, `SELECT id FROM curation_model_state WHERE id FOR UPDATE`); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, correctionWindow+`UPDATE curation_model_state SET correction_pause='correction_rejections' FROM rates WHERE id AND n>=100 AND rejected*4>n`)
	return err
}
