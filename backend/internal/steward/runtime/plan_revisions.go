package runtime

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
)

// 版本属于执行器实际锁定的对象。曲目修正虽然按发行列入操作历史，却使用曲目自己的版本。
type revisionTarget struct{ kind, id string }

type revisionField struct {
	kind, id, expected, result string
}

var releaseRevision = revisionField{"release", "release_id", "expected_revision", "revision"}
var artistRevision = revisionField{"artist", "artist_id", "expected_revision", "revision"}

func revisionFields(name string, input map[string]json.RawMessage) []revisionField {
	primary := releaseRevision
	var secondary revisionField
	switch name {
	case "review_release_issue", "change_release_group", "correct_release", "api_review_issue", "api_correct_release", "api_change_group":
	case "correct_track":
		primary = revisionField{"track", "track_id", "expected_revision", "revision"}
	case "set_default_release":
		primary = revisionField{"release_group", "group_id", "expected_revision", "revision"}
	case "claim_release", "api_claim_release":
		secondary = revisionField{"release", "source_release_id", "source_revision", "source_revision"}
	case "merge_artists", "api_merge_artist":
		primary = artistRevision
		secondary = revisionField{"artist", "source_artist_id", "source_expected_revision", "source.revision"}
	case "ignore_artist_candidate", "api_ignore_artist_candidate":
		primary = artistRevision
		secondary = revisionField{"artist", "other_artist_id", "other_expected_revision", "other_revision"}
	case "split_artist", "api_split_artist":
		primary = artistRevision
		secondary = revisionField{"artist", "target.artist_id", "target.expected_revision", "target.revision"}
	case "rename_artist", "api_update_artist_bio", "api_update_artist_links", "api_reject_artist_media", "api_add_artist_alias", "api_remove_artist_alias", "api_rename_artist":
		primary = artistRevision
	case "set_library_root_enabled", "api_disable_library_root", "api_restore_library_root", "api_relocate_library_root":
		primary = revisionField{"library_root", "root_id", "expected_revision", "revision"}
	case "api_correct_track":
		primary.kind = "track"
	case "api_set_group_default":
		primary.kind = "release_group"
	case "api_adopt_musicbrainz_name":
		if !strings.EqualFold(jsonString(input["id"]), jsonString(input["target_id"])) {
			return []revisionField{{"track", "target_id", "expected_revision", "revision"}}
		}
	default:
		return nil
	}
	if strings.HasPrefix(name, "api_") {
		primary.id = "id"
	}
	if secondary.id != "" {
		return []revisionField{primary, secondary}
	}
	return []revisionField{primary}
}

func jsonString(raw json.RawMessage) string {
	var value string
	_ = json.Unmarshal(raw, &value)
	return value
}

func revisionProperty(fields map[string]json.RawMessage, path string) json.RawMessage {
	parent, child, nested := strings.Cut(path, ".")
	if !nested {
		return fields[parent]
	}
	var object map[string]json.RawMessage
	_ = json.Unmarshal(fields[parent], &object)
	return object[child]
}

func revisionNumber(fields map[string]json.RawMessage, path string) int64 {
	n, _ := strconv.ParseInt(string(revisionProperty(fields, path)), 10, 64)
	return n
}

func (f revisionField) target(input map[string]json.RawMessage) revisionTarget {
	return revisionTarget{f.kind, strings.ToLower(jsonString(revisionProperty(input, f.id)))}
}

// 每条边都来自一次成功的单版本递增。链中缺了一次递增，就在缺口处交回执行器核对。
type revisionPoint struct {
	target  revisionTarget
	version int64
}
type revisionChains map[revisionPoint]int64

func (c revisionChains) resolve(target revisionTarget, version int64) int64 {
	for {
		next, ok := c[revisionPoint{target, version}]
		if !ok {
			return version
		}
		version = next
	}
}

func (c revisionChains) executionInput(item PlanItem) json.RawMessage {
	if len(c) == 0 {
		return item.Input
	}
	var input map[string]json.RawMessage
	_ = json.Unmarshal(item.Input, &input)
	changed := false
	for _, field := range revisionFields(item.Tool, input) {
		old := revisionNumber(input, field.expected)
		next := c.resolve(field.target(input), old)
		if next == old {
			continue
		}
		value := json.RawMessage(strconv.FormatInt(next, 10))
		if parent, child, nested := strings.Cut(field.expected, "."); nested {
			var obj map[string]json.RawMessage
			_ = json.Unmarshal(input[parent], &obj)
			obj[child] = value
			input[parent], _ = json.Marshal(obj)
		} else {
			input[field.expected] = value
		}
		changed = true
	}
	if !changed {
		return item.Input
	}
	raw, _ := json.Marshal(input)
	return raw
}

// 只回放本方案较小 position 的成功收据。人工确认、重审和中断续跑共用这个前缀。
type planRevisionStep struct {
	position      int
	before, after int64
	target        revisionTarget
	journalTarget revisionTarget
}

type planRevisions map[string][]planRevisionStep

func (p planRevisions) before(item PlanItem) revisionChains {
	chains := revisionChains{}
	for _, step := range p[item.PlanID] {
		if step.position < item.Position {
			chains[revisionPoint{step.target, step.before}] = step.after
		}
	}
	return chains
}

func (s *runState) recordPlanRevisions(ctx context.Context, item PlanItem, inputRaw, resultRaw json.RawMessage) error {
	var input, result map[string]json.RawMessage
	_ = json.Unmarshal(inputRaw, &input)
	fields := revisionFields(item.Tool, input)
	if len(fields) == 0 {
		return nil
	}
	// 超长收据的展示结果是 JSON 字符串，管理接口的对账结果也可能只含 operation_id。
	_ = json.Unmarshal(resultRaw, &result)
	if result == nil || (item.OperationID != nil && len(result) == 1 && result["operation_id"] != nil) {
		if reader, ok := s.store.(OperationResultReader); ok {
			record, err := reader.LookupOperationResult(ctx, s.params.Caller.User.ID, item.IdempotencyKey)
			if err != nil {
				return err
			}
			if record.Output != nil {
				_ = json.Unmarshal(record.Output, &result)
			}
		}
	}
	for _, field := range fields {
		target := field.target(input)
		before := revisionNumber(input, field.expected)
		after := revisionNumber(result, field.result)
		if before < 1 || target.id == "" || after != before+1 {
			continue
		}
		journal := target
		if target.kind == "track" {
			releaseID := jsonString(result["release_id"])
			if item.Tool == "api_adopt_musicbrainz_name" {
				releaseID = jsonString(input["id"])
			}
			journal = revisionTarget{"release", strings.ToLower(releaseID)}
		}
		s.planRevisions[item.PlanID] = append(s.planRevisions[item.PlanID], planRevisionStep{item.Position, before, after, target, journal})
	}
	return nil
}

func (s *runState) restorePlanRevisions(ctx context.Context, plan Plan) error {
	for _, item := range plan.Items {
		if item.Decision == "accepted" && item.Result != nil {
			if err := s.recordPlanRevisions(ctx, item, s.planRevisions.before(item).executionInput(item), item.Result); err != nil {
				return err
			}
		}
	}
	return nil
}

// 只投影本轮收据能够解释的版本与操作数，目标的其余证据仍逐字段参与摘要比较。
func advanceReviewEvidence(bound *ReviewEvidenceFacts, actual ReviewEvidenceFacts, steps []planRevisionStep) {
	var rows []map[string]json.RawMessage
	if json.Unmarshal(bound.Targets, &rows) != nil {
		return
	}
	targets := make(map[revisionTarget]map[string]json.RawMessage, len(rows))
	for _, row := range rows {
		targets[revisionTarget{jsonString(row["type"]), jsonString(row["id"])}] = row
	}
	positions := map[int]bool{}
	changed := false
	for _, step := range steps {
		row := targets[step.target]
		if row == nil || revisionNumber(row, "revision") != step.before {
			continue
		}
		row["revision"] = json.RawMessage(strconv.FormatInt(step.after, 10))
		changed = true
		if targets[step.journalTarget] != nil {
			positions[step.position] = true
		}
	}
	if changed {
		bound.Targets, _ = json.Marshal(rows)
	}
	if actual.RecentOperationCount == min(20, bound.RecentOperationCount+len(positions)) {
		bound.RecentOperationCount = actual.RecentOperationCount
	}
}
