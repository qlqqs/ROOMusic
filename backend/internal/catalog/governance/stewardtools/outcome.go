package stewardtools

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/steward/tool"
)

// 方案字段是字符串。字符串保留原文，集合和结构按完整 JSON 展示。
func displayValue(value any) (*string, error) {
	raw, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	var text string
	switch {
	case raw[0] == '"':
		err = json.Unmarshal(raw, &text)
	case string(raw) != "null":
		text = string(raw)
	}
	return &text, err
}

func (a adapter) fieldValues(ctx context.Context, releaseID, trackID, field, source string, kind string) (tool.OutcomeValues, error) {
	rows, err := a.catalog.FieldValueEvidence(ctx, releaseID, trackID, field)
	if err != nil {
		return tool.OutcomeValues{}, err
	}
	values := tool.OutcomeValues{Field: catalog.FieldLabel(trackID != "", field)}
	for _, row := range rows {
		if row.Shown {
			values.Current, err = displayValue(row.Value)
			if err != nil {
				return values, err
			}
		}
		if kind == "keep" && row.Shown {
			continue
		}
		if row.Layer != "external" || row.Source == nil || values.Other != nil || (source != "" && !strings.EqualFold(source, *row.Source)) {
			continue
		}
		values.Other, err = displayValue(row.Value)
		if err != nil {
			return values, err
		}
		values.Source = *row.Source
		if strings.EqualFold(values.Source, "musicbrainz") {
			values.Source = "MusicBrainz"
		}
	}
	if source != "" && values.Other == nil {
		return values, &tool.Error{Code: tool.CodeInvalidInput, Message: "该字段没有所选来源的有效外部值"}
	}
	return values, nil
}

func (a adapter) keepIssue(ctx context.Context, p input, issues governance.ReleaseIssues) (*tool.Outcome, error) {
	if p.Action != "review" || p.Outcome.Kind == "step" {
		return nil, nil
	}
	values := tool.OutcomeValues{}
	switch {
	case p.Issue == governance.IssueCategoryUnidentified && issues.Unidentified != nil:
		values.Field = "外部匹配"
		state := "识别不了"
		values.Current = &state
	case p.Issue == governance.IssueCategoryCorrectionShelved && issues.CorrectionShelved != nil:
		values.Field = "模型修正"
		state := "修正搁置"
		values.Current = &state
	case p.Issue == governance.IssueGrouping && issues.Grouping != nil:
		values.Field = "版本归组"
		values.Current = &issues.GroupID
	case p.Issue == governance.IssueMissingTracks && issues.MissingTracks != nil:
		values.Field = "缺失曲目"
		count := strconv.FormatInt(issues.MissingTracks.Count, 10) + " 首"
		values.Current = &count
	default:
		for _, f := range issues.Fields {
			if f.Issue != p.Issue {
				continue
			}
			if f.Kind == governance.IssueCategoryPluginUnverified {
				var evidence struct {
					Source     string
					ExternalID string `json:"external_id"`
				}
				if err := json.Unmarshal(f.Evidence, &evidence); err != nil {
					return nil, err
				}
				current := evidence.Source + " " + evidence.ExternalID
				values.Field = catalog.FieldLabel(f.TrackID != nil, f.Field)
				values.Current = &current
				break
			}
			if f.Field == "lyrics" {
				continue
			}
			trackID := ""
			if f.TrackID != nil {
				trackID = *f.TrackID
			}
			var err error
			values, err = a.fieldValues(ctx, p.ReleaseID, trackID, f.Field, p.Outcome.Source, "keep")
			if err != nil {
				return nil, err
			}
			if values.Current == nil && len(f.ShownValue) > 0 {
				values.Current, err = displayValue(f.ShownValue)
				if err != nil {
					return nil, err
				}
			}
			break
		}
	}
	if values.Current == nil || values.Field == "" || (p.Outcome.Source != "" && values.Other == nil) {
		return nil, nil
	}
	return &tool.Outcome{Kind: "keep", OutcomeValues: values}, nil
}

func (a adapter) editOutcome(ctx context.Context, name string, p input, changes []tool.Change) (*tool.Outcome, error) {
	if len(changes) != 1 || p.Outcome.Kind == "step" {
		return nil, nil
	}
	c := changes[0]
	var label string
	switch name {
	case "correct_release", "correct_track":
		if c.Field == "lyrics" || p.Changes[c.Field].Mode == catalog.CorrectionClear {
			return nil, nil
		}
		label = catalog.FieldLabel(name == "correct_track", c.Field)
	case "rename_artist":
		if p.Mode != "set" {
			return nil, nil
		}
		label = "艺人主名"
	case "set_default_release":
		label = "默认版本"
	default:
		return nil, nil
	}
	before, err := displayValue(c.Before)
	if err != nil {
		return nil, err
	}
	if p.Outcome.Kind == "adopt" {
		values, err := a.fieldValues(ctx, p.ReleaseID, strings.ToLower(p.TrackID), c.Field, p.Outcome.Source, "adopt")
		if err != nil {
			return nil, err
		}
		if values.Other == nil {
			return nil, nil
		}
		values.Current, values.Next, values.Other = before, values.Other, nil
		return &tool.Outcome{Kind: "adopt", OutcomeValues: values}, nil
	}
	after, err := displayValue(c.After)
	if err != nil {
		return nil, err
	}
	return &tool.Outcome{Kind: "set", OutcomeValues: tool.OutcomeValues{Field: label, Current: before, Next: after}}, nil
}
