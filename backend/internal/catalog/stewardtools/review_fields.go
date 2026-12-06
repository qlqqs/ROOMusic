package stewardtools

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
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
	case governance.IssueCategoryArtworkUnselected:
		if issue := issues.ArtworkUnselected; issue != nil {
			return &reviewIssue{Key: key, Kind: key, Field: "artwork", Status: issue.Status}, ""
		}
	case governance.IssueCategoryArtworkMissing:
		if issue := issues.ArtworkMissing; issue != nil {
			return &reviewIssue{Key: key, Kind: key, Field: "artwork", Status: issue.Status}, ""
		}
	case governance.IssueCategoryUnidentified:
		if issue := issues.Unidentified; issue != nil {
			return &reviewIssue{Key: key, Kind: key, Status: issue.Status}, ""
		}
	case governance.IssueCategoryCorrectionShelved:
		if issue := issues.CorrectionShelved; issue != nil {
			return &reviewIssue{Key: key, Kind: key, Status: issue.Status}, ""
		}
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

// 匹配生效名称对应的条件由方案预览与独立审查共用。
func (in nameAdoptionInput) match(ctx context.Context, store *catalog.Store) (catalog.MatchName, error) {
	names, err := store.MatchNames(ctx, strings.ToLower(in.ID))
	if err != nil {
		return catalog.MatchName{}, err
	}
	for _, n := range names {
		if strings.EqualFold(n.TargetID, in.TargetID) && n.Field == in.Field && strings.EqualFold(n.BasisOperationID, in.BasisOperationID) {
			return n, nil
		}
	}
	return catalog.MatchName{}, &tool.Error{Code: "item_stale", Message: "名称对应已变化"}
}

func nameChange(n catalog.MatchName) tool.Change {
	return tool.Change{Field: n.Field, Before: n.EffectiveValue, After: n.MusicBrainzValue}
}

func NameAdoptionPreview(store *catalog.Store) tool.Previewer {
	return func(ctx context.Context, _ tool.Caller, raw json.RawMessage) (tool.Preview, error) {
		var in nameAdoptionInput
		if err := json.Unmarshal(raw, &in); err != nil {
			return tool.Preview{}, err
		}
		n, err := in.match(ctx, store)
		if err != nil {
			return tool.Preview{}, err
		}
		fieldLabel := catalog.FieldLabel
		if i18n.FromContext(ctx) == i18n.En {
			fieldLabel = catalog.EnglishFieldLabel
		}
		return tool.Preview{
			Target: n.EffectiveValue, Summary: i18n.T("采用 MusicBrainz 名称", "Use MusicBrainz name").In(i18n.FromContext(ctx)), Changes: []tool.Change{nameChange(n)},
			Outcome: &tool.Outcome{Kind: "adopt", OutcomeValues: tool.OutcomeValues{
				Field: fieldLabel(n.TargetType == "track", n.Field), Current: &n.EffectiveValue, Next: &n.MusicBrainzValue, Source: "MusicBrainz",
			}},
		}, nil
	}
}

func readNameAdoptionTargets(ctx context.Context, q catalog.Queryer, in nameAdoptionInput) ([]ReviewTarget, error) {
	name, err := in.match(ctx, catalog.NewStore(q))
	if err != nil {
		return nil, err
	}
	trackID := ""
	if name.TargetType == "track" {
		trackID = name.TargetID
	}
	change := nameChange(name)
	data := reviewFieldData{NameChange: &change}
	return readFieldReviewTargets(ctx, q, strings.ToLower(in.ID), trackID, "", map[string]bool{name.Field: true}, data)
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
