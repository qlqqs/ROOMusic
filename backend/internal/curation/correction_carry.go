package curation

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"maps"
	"slices"
)

// expandCorrectionItems 计算 ids 所在的修正范围，再把与结果重叠的旧范围成员补进来重算，直到成员不再增加。
// 返回种子加全部结果成员：只被结果连进来的旧范围，也要靠这份名单找到。
// 新专辑并入别人的范围、旧范围拆开时，旧范围的全部成员都要一起投影，结果才能带到新编号上。
func expandCorrectionItems(ctx context.Context, tx *sql.Tx, ids []string, load func([]string) ([]FillItem, error)) ([]string, []FillItem, error) {
	members, err := storedCorrectionMembers(ctx, tx, ids)
	if err != nil {
		return nil, nil, err
	}
	for {
		items, err := load(members)
		if err != nil {
			return nil, nil, err
		}
		known := slices.Clone(members)
		for _, item := range items {
			for _, id := range fillMembers(item) {
				known = appendOnce(known, id)
			}
		}
		stored, err := storedCorrectionMembers(ctx, tx, known)
		if err != nil {
			return nil, nil, err
		}
		added := false
		for _, id := range stored {
			if !slices.Contains(known, id) {
				known, added = append(known, id), true
			}
		}
		if !added {
			return known, items, nil
		}
		members = known
	}
}

func storedCorrectionMembers(ctx context.Context, tx *sql.Tx, ids []string) ([]string, error) {
	rows, err := tx.QueryContext(ctx, `SELECT unnest($1::uuid[])::text UNION SELECT unnest(s.release_ids)::text
 FROM curation_correction_scopes s WHERE s.release_ids && $1::uuid[]`, ids)
	if err != nil {
		return nil, err
	}
	return correctionIDs(rows)
}

// carrySource 是编号已不在当前结果里、即将删除的旧范围。
type carrySource struct {
	key, digest, operation string
	members                []string
	busy, done, requested  bool
	entries                []map[string]json.RawMessage
	slots                  map[string]json.RawMessage
}

// owed 比较来源欠着的提问：没做完的先于做完的，同样情况下有请求时间的在先。
func (src *carrySource) owed() int {
	n := 0
	if !src.done {
		n += 2
	}
	if src.requested {
		n++
	}
	return n
}

// Source 提供答案、操作和模型，Asked 提供状态、次数和请求时间；原样带走时两者是同一个旧范围。
type carryPlan struct {
	Key     string          `json:"key"`
	Members []string        `json:"members"`
	Digest  string          `json:"digest"`
	Source  string          `json:"source"`
	Asked   string          `json:"asked"`
	Same    bool            `json:"same"`
	Result  json.RawMessage `json:"result"`
	sources []string
}

// carryCorrectionScopes 为新编号的范围带上重叠旧范围的结果，返回整体原样带走、显示值不变的旧范围。
// 调用方持有目录写锁；旧范围行在这里按编号升序加锁，带走之后由调用方删除。
func carryCorrectionScopes(ctx context.Context, tx *sql.Tx, items []FillItem, added, removed []string) (map[string]bool, error) {
	if len(added) == 0 || len(removed) == 0 {
		return nil, nil
	}
	var fresh []FillItem
	var addedMembers []string
	for _, item := range items {
		if slices.Contains(added, item.ID) {
			fresh = append(fresh, item)
			addedMembers = append(addedMembers, fillMembers(item)...)
		}
	}
	sources, err := loadCarrySources(ctx, tx, removed, addedMembers)
	if err != nil || len(sources) == 0 {
		return nil, err
	}
	// 当前结果里每个发行和文件属于哪个范围，以及每个发行的文件指纹。
	owner := map[string]string{}
	files := map[string][]string{}
	for _, item := range items {
		for _, r := range item.Releases {
			owner[r.ID] = item.ID
			for _, f := range r.Files {
				owner[f.ID] = item.ID
				files[r.ID] = append(files[r.ID], fillFileSource(f))
			}
		}
	}
	unchanged := map[string]bool{}
	for _, src := range sources {
		var digest []string
		complete := true
		for _, id := range src.members {
			complete = complete && len(files[id]) > 0
			digest = append(digest, files[id]...)
		}
		unchanged[src.key] = complete && fillSourceDigest(digest) == src.digest
	}
	var plans []carryPlan
	same := map[string]bool{}
	for _, item := range fresh {
		members := fillMembers(item)
		var overlap []*carrySource
		for i := range sources {
			if slices.ContainsFunc(members, func(id string) bool { return slices.Contains(sources[i].members, id) }) {
				overlap = append(overlap, &sources[i])
			}
		}
		if len(overlap) == 0 {
			continue
		}
		plan := carryPlan{Key: item.ID, Members: members, Digest: item.Digest}
		for _, src := range overlap {
			plan.sources = append(plan.sources, src.key)
		}
		if src := overlap[0]; len(overlap) == 1 && !src.busy && unchanged[src.key] &&
			!slices.ContainsFunc(members, func(id string) bool { return !slices.Contains(src.members, id) }) {
			plan.Source, plan.Asked, plan.Same = src.key, src.key, true
			if plan.Result, err = carriedResult(item.ID, owner, overlap); err != nil {
				return nil, err
			}
			plans = append(plans, plan)
			same[item.ID] = true
			continue
		}
		// 文字或成员变了：只合并带操作的答案，交给本地复核决定沿用哪些。
		withOperation := slices.DeleteFunc(slices.Clone(overlap), func(src *carrySource) bool { return src.operation == "" })
		for _, src := range withOperation {
			if slices.ContainsFunc(src.entries, func(e map[string]json.RawMessage) bool { return entryOwner(e, src, owner) == item.ID }) {
				plan.Source = src.key
				break
			}
		}
		// 并成一个范围时，只要有来源还欠提问，新范围就仍欠着。
		asked := slices.MaxFunc(overlap, func(a, b *carrySource) int { return cmp.Compare(a.owed(), b.owed()) })
		plan.Asked = asked.key
		if plan.Source == "" && (asked.done || !asked.requested) {
			continue
		}
		if plan.Result, err = carriedResult(item.ID, owner, withOperation); err != nil {
			return nil, err
		}
		plans = append(plans, plan)
	}
	inserted, err := insertCarriedScopes(ctx, tx, plans)
	if err != nil {
		return nil, err
	}
	if err := moveCarriedValues(ctx, tx, plans, inserted); err != nil {
		return nil, err
	}
	// 旧范围的全部成员都原样落进新范围时，显示值没有变化，不刷新字段也不让识别重新排队。
	whole := map[string]bool{}
	for _, src := range sources {
		if !unchanged[src.key] {
			continue
		}
		whole[src.key] = !slices.ContainsFunc(src.members, func(id string) bool {
			key := owner[id]
			return !same[key] || !inserted[key]
		})
	}
	return whole, nil
}

func loadCarrySources(ctx context.Context, tx *sql.Tx, removed, members []string) ([]carrySource, error) {
	rows, err := tx.QueryContext(ctx, `SELECT directory_key,to_json(release_ids),source_digest,run_id IS NOT NULL,status='done',redo_requested_at IS NOT NULL,coalesce(operation_id::text,''),result
 FROM curation_correction_scopes WHERE directory_key=ANY($1::text[]) AND release_ids && $2::uuid[]
 ORDER BY directory_key COLLATE "C" FOR UPDATE`, removed, members)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []carrySource
	for rows.Next() {
		var src carrySource
		var rawMembers, rawResult []byte
		if err := rows.Scan(&src.key, &rawMembers, &src.digest, &src.busy, &src.done, &src.requested, &src.operation, &rawResult); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(rawMembers, &src.members); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(rawResult, &src.entries); err != nil {
			return nil, err
		}
		if len(src.entries) > 0 {
			if raw, ok := src.entries[0]["slot_fields"]; ok {
				if err := json.Unmarshal(raw, &src.slots); err != nil {
					return nil, err
				}
			}
		}
		out = append(out, src)
	}
	return out, rows.Err()
}

// 结果按目标归到新范围；目标对不上任何一张的，跟着原范围的第一张走。
func entryOwner(entry map[string]json.RawMessage, src *carrySource, owner map[string]string) string {
	var target string
	_ = json.Unmarshal(entry["target"], &target)
	if key, ok := owner[target]; ok {
		return key
	}
	return owner[src.members[0]]
}

// carriedResult 合并各来源归到本范围的结果。问过的格按目标拆到本范围，写在首条；有来源没记过格时都不写，由复核按答案推断。
func carriedResult(key string, owner map[string]string, sources []*carrySource) (json.RawMessage, error) {
	entries := []map[string]json.RawMessage{}
	slots := map[string]json.RawMessage{}
	recorded := true
	for _, src := range sources {
		before := len(entries)
		for _, e := range src.entries {
			if entryOwner(e, src, owner) == key {
				e = maps.Clone(e)
				delete(e, "slot_fields")
				entries = append(entries, e)
			}
		}
		if len(entries) > before && src.slots == nil {
			recorded = false
		}
		for target, names := range src.slots {
			if owner[target] == key {
				slots[target] = names
			}
		}
	}
	if recorded && len(entries) > 0 && len(slots) > 0 {
		raw, err := json.Marshal(slots)
		if err != nil {
			return nil, err
		}
		entries[0]["slot_fields"] = raw
	}
	return json.Marshal(entries)
}

// 原样带走照抄状态、次数、模型、操作、完成时间、复核版本和重做标记；搁置的改回等待并清零次数，范围变小可能就能问成。
// 其余按文字变了处理：合并的答案待本地复核，状态和次数的规则与原地换摘要相同；没有答案的只带单张手动重试的请求，直接等待。
func insertCarriedScopes(ctx context.Context, tx *sql.Tx, plans []carryPlan) (map[string]bool, error) {
	inserted := map[string]bool{}
	if len(plans) == 0 {
		return inserted, nil
	}
	batch, err := json.Marshal(plans)
	if err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `INSERT INTO curation_correction_scopes(directory_key,release_ids,source_digest,status,attempts,model,operation_id,
 finished_at,verify_version,redo_requested_at,last_error,next_attempt_at,result)
 SELECT p.key,p.members,p.digest,`+correctionStatusAfterChange+`,
 CASE WHEN p.same AND asked.status<>'shelved' THEN asked.attempts ELSE `+correctionAttemptsAfterChange+` END,s.model,s.operation_id,s.finished_at,
 CASE WHEN p.same THEN s.verify_version WHEN s.directory_key IS NULL THEN $2 ELSE 0 END,asked.redo_requested_at,
 CASE WHEN p.same AND asked.status<>'shelved' THEN asked.last_error END,CASE WHEN p.same AND asked.status<>'shelved' THEN asked.next_attempt_at END,p.result
 FROM jsonb_to_recordset($1::jsonb) AS p(key text,members uuid[],digest text,source text,asked text,same boolean,result jsonb)
 JOIN curation_correction_scopes asked ON asked.directory_key=p.asked
 LEFT JOIN curation_correction_scopes s ON s.directory_key=p.source ORDER BY p.key COLLATE "C"
 ON CONFLICT(directory_key) DO NOTHING RETURNING directory_key`, batch, FillVerifyVersion)
	if err != nil {
		return nil, err
	}
	keys, err := correctionIDs(rows)
	for _, key := range keys {
		inserted[key] = true
	}
	return inserted, err
}

// 值行跟着改编号，“已核实”和历史也就跟着走；原样带走时，来源当前持有的值改用新摘要，显示不中断。
func moveCarriedValues(ctx context.Context, tx *sql.Tx, plans []carryPlan, inserted map[string]bool) error {
	type move struct {
		Key     string   `json:"key"`
		Source  string   `json:"source"`
		Digest  string   `json:"digest"`
		Same    bool     `json:"same"`
		Members []string `json:"members"`
	}
	var moves []move
	for _, p := range plans {
		if !inserted[p.Key] {
			continue
		}
		for _, src := range p.sources {
			moves = append(moves, move{p.Key, src, p.Digest, p.Same, p.Members})
		}
	}
	if len(moves) == 0 {
		return nil
	}
	batch, err := json.Marshal(moves)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE curation_correction_values v SET directory_key=m.key,
 source_digest=CASE WHEN m.same AND v.operation_id=s.operation_id AND v.source_digest=s.source_digest THEN m.digest ELSE v.source_digest END
 FROM (SELECT p.key,p.source,p.digest,p.same,unnest(p.members) AS release_id
       FROM jsonb_to_recordset($1::jsonb) AS p(key text,source text,digest text,same boolean,members uuid[])) m
 JOIN curation_correction_scopes s ON s.directory_key=m.source
 WHERE v.directory_key=m.source AND v.release_id=m.release_id`, batch)
	return err
}
