package stewardtools

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/steward/tool"
)

type reviewLayerValue struct {
	Field          string          `json:"field"`
	Layer          string          `json:"layer"`
	Value          json.RawMessage `json:"value"`
	Source         string          `json:"source"`
	Shown          bool            `json:"shown"`
	Valid          bool            `json:"valid"`
	ExternalSource *string         `json:"external_source,omitempty"`
}

type reviewIssue struct {
	Key         string   `json:"key"`
	Kind        string   `json:"kind"`
	Field       string   `json:"field,omitempty"`
	Status      string   `json:"status"`
	ReasonCodes []string `json:"reason_codes,omitempty"`
	Count       int64    `json:"count,omitempty"`
}

type reviewFieldData struct {
	NameChange *tool.Change         `json:"musicbrainz_name_change,omitempty"`
	ReleaseID  string               `json:"release_id,omitempty"`
	Issue      *reviewIssue         `json:"issue,omitempty"`
	Current    []reviewCurrentField `json:"current,omitempty"`
	Layers     []reviewLayerValue   `json:"layers,omitempty"`
	Fields     []reviewField        `json:"fields,omitempty"`
}

// 问题键只用于查找治理读模型中的条目，字段与曲目归属由匹配到的条目决定。
func selectedReviewIssue(issues governance.ReleaseIssues, key string) (*reviewIssue, string) {
	for _, field := range issues.Fields {
		if field.Issue == key {
			item := &reviewIssue{Key: key, Kind: field.Kind, Field: field.Field, Status: field.Status}
			if field.ReasonCode != nil {
				item.ReasonCodes = []string{*field.ReasonCode}
			}
			if field.TrackID != nil {
				return item, *field.TrackID
			}
			return item, ""
		}
	}
	switch key {
	case governance.IssueGrouping:
		if issue := issues.Grouping; issue != nil {
			return &reviewIssue{Key: key, Kind: "grouping", Status: issue.Status, ReasonCodes: issue.ReasonCodes}, ""
		}
	case governance.IssueMissingTracks:
		if issue := issues.MissingTracks; issue != nil {
			return &reviewIssue{Key: key, Kind: "missing", Status: issue.Status, Count: issue.Count}, ""
		}
	}
	return nil, ""
}

type nameAdoptionInput struct {
	ID               string `json:"id"`
	TargetID         string `json:"target_id"`
	Field            string `json:"field"`
	BasisOperationID string `json:"basis_operation_id"`
}

// 采用名称的接口只接收对应编号，实际要写入的值由当前生效的名称对应决定。
func readNameAdoptionTargets(ctx context.Context, q catalog.Queryer, in nameAdoptionInput) ([]ReviewTarget, error) {
	releaseID := strings.ToLower(in.ID)
	names, err := catalog.NewStore(q).MatchNames(ctx, releaseID)
	if err != nil {
		return nil, err
	}
	for _, name := range names {
		if !strings.EqualFold(name.TargetID, in.TargetID) || name.Field != in.Field || !strings.EqualFold(name.BasisOperationID, in.BasisOperationID) {
			continue
		}
		trackID := ""
		if name.TargetType == "track" {
			trackID = name.TargetID
		}
		data := reviewFieldData{NameChange: &tool.Change{Field: name.Field, Before: name.EffectiveValue, After: name.MusicBrainzValue}}
		return readFieldReviewTargets(ctx, q, releaseID, trackID, "", map[string]bool{name.Field: true}, data)
	}
	return nil, &tool.Error{Code: "item_stale", Message: "名称对应已变化"}
}

func readFieldReviewTargets(ctx context.Context, q catalog.Queryer, releaseID, trackID, issueKey string, selected map[string]bool, data reviewFieldData) ([]ReviewTarget, error) {
	reads := governance.NewStore(q)
	var revision int64
	var current []governance.CorrectionField
	if issueKey != "" {
		issues, err := reads.LoadReleaseIssues(ctx, releaseID)
		if err != nil {
			return nil, err
		}
		revision = issues.Revision
		data.Issue, trackID = selectedReviewIssue(issues, issueKey)
		if data.Issue != nil && data.Issue.Field != "" {
			selected[data.Issue.Field] = true
		}
	} else {
		state, err := reads.LoadCorrectionState(ctx, releaseID)
		if err != nil {
			return nil, err
		}
		revision, current = state.Revision, state.Fields
	}
	targets := []ReviewTarget{{Type: "release", ID: releaseID, Revision: revision, Source: "catalog_read_summary", Data: reviewFieldData{}}}
	if trackID != "" {
		state, err := reads.LoadTrackCorrectionState(ctx, trackID)
		if err != nil {
			return nil, err
		}
		if releaseID != state.ReleaseID {
			return nil, catalog.ErrTrackNotFound
		}
		current = state.Fields
		data.ReleaseID = releaseID
		targets = append(targets, ReviewTarget{Type: "track", ID: state.TrackID, Revision: state.Revision, Source: "catalog_read_summary"})
	}
	delete(selected, "lyrics")
	for _, field := range current {
		if selected[field.Field] {
			data.Current = append(data.Current, reviewCurrentField{Field: field.Field, Value: field.EffectiveValue, Source: "catalog_effective_untrusted"})
		}
	}
	if len(selected) > 0 {
		evidence, err := catalog.NewStore(q).LoadReleaseEvidence(ctx, releaseID)
		if err != nil {
			return nil, err
		}
		for _, row := range evidence.Fields {
			if row.TrackID != trackID || !selected[row.Field] {
				continue
			}
			data.Layers = append(data.Layers, reviewLayerValue{Field: row.Field, Layer: row.Layer, Value: row.Value,
				Source: "catalog_" + row.Layer + "_untrusted", Shown: row.Shown, Valid: row.Valid, ExternalSource: row.Source})
			if row.Layer == "scan" {
				if err := appendReviewScan(&data.Fields, row); err != nil {
					return nil, err
				}
			}
		}
	}
	targets[len(targets)-1].Data = data
	return targets, nil
}
