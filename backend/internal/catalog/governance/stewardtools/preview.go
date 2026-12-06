package stewardtools

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/steward/tool"
)

func (a adapter) preview(ctx context.Context, name string, raw json.RawMessage) (tool.Preview, error) {
	switch name {
	case "review_release_issue", "correct_release", "correct_track":
		return catalog.ReadSnapshot(ctx, a.catalog, func(q catalog.Queryer) (tool.Preview, error) {
			a.reads = governance.NewStore(q)
			a.catalog = catalog.NewStore(q)
			return a.previewChanges(ctx, name, raw)
		})
	}
	return a.previewChanges(ctx, name, raw)
}

func (a adapter) previewChanges(ctx context.Context, name string, raw json.RawMessage) (tool.Preview, error) {
	var p input
	_ = json.Unmarshal(raw, &p)
	p.ReleaseID = strings.ToLower(p.ReleaseID)
	p.GroupID = strings.ToLower(p.GroupID)
	p.ArtistID = strings.ToLower(p.ArtistID)
	locale := i18n.FromContext(ctx)
	result := tool.Preview{Summary: i18n.T("修改曲库资料", "Edit library metadata").In(locale), Changes: []tool.Change{}}
	add := func(field string, before, after any) {
		result.Changes = append(result.Changes, tool.Change{Field: field, Before: before, After: after})
	}
	switch name {
	case "correct_track":
		state, err := a.reads.LoadTrackCorrectionState(ctx, p.TrackID)
		if errors.Is(err, catalog.ErrTrackNotFound) || err == nil && state.ReleaseID != p.ReleaseID {
			return result, operations.NotFound("not_found", i18n.T("曲目不存在", "Track not found"))
		}
		if err != nil {
			return result, err
		}
		changes, err := governance.ParseTrackCorrectionChanges(p.Changes)
		if err != nil {
			return result, err
		}
		if err := governance.ValidateArtworkRef(changes, func(key string) (bool, error) {
			return a.artwork != nil && a.artwork.Exists(key), nil
		}); err != nil {
			return result, err
		}
		for _, field := range state.Fields {
			if field.Field == "title" {
				result.Target = field.EffectiveValue.(string)
			}
			change, ok := changes[field.Field]
			if !ok {
				continue
			}
			var after any
			if change.Mode == catalog.CorrectionSet {
				after = change.SetValue(field.Field)
			}
			if change.Mode == catalog.CorrectionClear {
				after = field.ValueAfterClear()
			}
			add(field.Field, field.EffectiveValue, after)
		}
	case "correct_release":
		state, err := a.reads.LoadCorrectionState(ctx, p.ReleaseID)
		if err != nil {
			return result, err
		}
		changes, err := governance.ParseCorrectionChanges(p.Changes)
		if err != nil {
			return result, err
		}
		if err := governance.ValidateArtworkRef(changes, func(key string) (bool, error) {
			return a.artwork != nil && a.artwork.Exists(key), nil
		}); err != nil {
			return result, err
		}
		for _, field := range state.Fields {
			if field.Field == "title" {
				result.Target, _ = field.EffectiveValue.(string)
			}
			c, ok := changes[field.Field]
			if !ok {
				continue
			}
			var after any
			switch c.Mode {
			case catalog.CorrectionClear:
				after = field.ValueAfterClear()
			case catalog.CorrectionSet:
				after = c.SetValue(field.Field)
			}
			add(field.Field, field.EffectiveValue, after)
		}
	case "set_default_release":
		group, err := a.catalog.LoadReleaseGroup(ctx, p.GroupID)
		if err != nil {
			return result, err
		}
		result.Target = group.Representative.Title
		var next any
		if p.ReleaseID != "" {
			next = p.ReleaseID
		}
		add("default_release_id", group.DefaultReleaseID, next)
	case "claim_release":
		claim, err := a.reads.PreviewClaim(ctx, strings.ToLower(p.SourceReleaseID), strings.ToLower(p.ReleaseID))
		if err != nil {
			return result, err
		}
		result.Target = claim.Release.Title
		for _, item := range claim.Items {
			field := item.Kind
			if item.Field != "" {
				field += "." + item.Field
			}
			if item.Issue != "" {
				field += "." + item.Issue
			}
			after := item.To
			if item.Action == governance.ClaimActionMove {
				after = item.From
			}
			if item.Action == governance.ClaimActionReset {
				after = nil
			}
			add(field, item.To, after)
		}
	case "merge_releases":
		merge, err := a.reads.PreviewReleaseMerge(ctx, strings.ToLower(p.TargetReleaseID), strings.ToLower(p.SourceReleaseID))
		if err != nil {
			return result, err
		}
		if merge.Token != p.Token {
			return result, operations.Conflict("merge_changed", i18n.T("合并预览已变化，请重新预览", "The merge preview has changed. Open the preview again"))
		}
		result.Target = merge.Target.Title
		add("source", merge.Source, merge.Target)
		add("media", nil, merge.Media)
		add("hidden", nil, merge.Hidden)
		add("favorites_moved", 0, merge.FavoritesMoved)
	case "change_release_group", "review_release_issue":
		issues, err := a.reads.LoadReleaseIssues(ctx, p.ReleaseID)
		if err != nil {
			return result, err
		}
		result.Target = issues.Release.Title
		if name == "change_release_group" {
			var target any = i18n.T("独立专辑", "Separate album").In(locale)
			if p.Action == "join" {
				group, err := a.catalog.LoadReleaseGroup(ctx, p.GroupID)
				if err != nil {
					return result, err
				}
				target = map[string]any{"id": p.GroupID, "title": group.Representative.Title}
			}
			add("group", issues.GroupID, target)
		} else {
			unreviewed := i18n.T("未核对", "Not reviewed").In(locale)
			reviewed := i18n.T("已核对", "Reviewed").In(locale)
			before := unreviewed
			for _, field := range issues.Fields {
				if field.Issue != p.Issue {
					continue
				}
				if field.Review != nil {
					before = reviewed
				}
				if field.TrackID != nil && field.TrackTitle != nil && field.Position != nil {
					position := strconv.Itoa(*field.Position)
					if issues.Release.MediumCount > 1 && field.Disc != nil {
						position = strconv.Itoa(*field.Disc) + "-" + position
					}
					result.Target += " · " + position + " " + *field.TrackTitle
				}
				break
			}
			if p.Issue == governance.IssueCategoryArtworkUnselected && issues.ArtworkUnselected != nil && issues.ArtworkUnselected.Status == governance.IssueStatusReviewed || p.Issue == governance.IssueCategoryArtworkMissing && issues.ArtworkMissing != nil && issues.ArtworkMissing.Status == governance.IssueStatusReviewed || p.Issue == governance.IssueCategoryUnidentified && issues.Unidentified != nil && issues.Unidentified.Review != nil ||
				p.Issue == governance.IssueCategoryCorrectionShelved && issues.CorrectionShelved != nil && issues.CorrectionShelved.Review != nil {
				before = reviewed
			}
			if p.Issue == governance.IssueGrouping && issues.Grouping != nil && issues.Grouping.Review != nil {
				before = reviewed
			}
			if p.Issue == governance.IssueMissingTracks && issues.MissingTracks != nil && issues.MissingTracks.Review != nil {
				before = reviewed
			}
			after := unreviewed
			if p.Action == "review" {
				after = reviewed
			}
			add(p.Issue, before, after)
			result.Outcome, err = a.keepIssue(ctx, p, issues)
			if err != nil {
				return result, err
			}
		}
	default:
		artist, err := a.catalog.LoadArtist(ctx, p.ArtistID)
		if err != nil {
			return result, err
		}
		result.Target = artist.Artist.Name
		switch name {
		case "rename_artist":
			var c governance.ArtistRenameRequest
			_ = json.Unmarshal(raw, &c)
			before, after, err := a.reads.ArtistNamingPreview(ctx, p.ArtistID)
			if err != nil {
				return result, err
			}
			if c.Name != nil {
				after, err = governance.NormalizeArtistName(*c.Name)
				if err != nil {
					return result, err
				}
			}
			add("name", before, after)
		case "merge_artists":
			var c governance.ArtistMergeRequest
			_ = json.Unmarshal(raw, &c)
			source, err := a.catalog.LoadArtist(ctx, strings.ToLower(c.SourceArtistID))
			if err != nil {
				return result, err
			}
			add("artist", source.Artist.Name, artist.Artist.Name)
		case "split_artist":
			var c governance.ArtistSplitRequest
			_ = json.Unmarshal(raw, &c)
			c.ArtistID = p.ArtistID
			c.Basis = p.BasisToken
			if err := c.Normalize(); err != nil {
				return result, err
			}
			split, err := governance.PreviewArtistSplit(ctx, a.db, p.ArtistID, c.ArtistSplitScope)
			if err != nil {
				return result, err
			}
			target := i18n.T("新艺人", "New artist").In(locale)
			if c.Target.DisplayName != nil {
				target = *c.Target.DisplayName
			}
			if c.Target.Kind == "restore" {
				restored, err := a.catalog.LoadArtist(ctx, strings.ToLower(c.Target.ArtistID))
				if err != nil {
					return result, err
				}
				target = restored.Artist.Name
			}
			add("artist", map[string]any{"name": artist.Artist.Name, "scope": split.Scope}, target)
		case "ignore_artist_candidate":
			var c governance.ArtistCandidateIgnoreRequest
			_ = json.Unmarshal(raw, &c)
			c.ArtistID = p.ArtistID
			if err := c.Normalize(); err != nil {
				return result, err
			}
			before, err := a.reads.CandidateIgnorePreview(ctx, c.KeyPairs)
			if err != nil {
				return result, err
			}
			for i, pair := range c.KeyPairs {
				add("ignored:"+pair.LeftKeyID+":"+pair.RightKeyID, before[i], *c.Ignored)
			}
		}
	}
	if name != "review_release_issue" {
		var err error
		result.Outcome, err = a.editOutcome(ctx, name, p, result.Changes)
		if err != nil {
			return result, err
		}
	}
	if kind := p.Outcome.Kind; kind != "" && kind != "step" && (result.Outcome == nil || result.Outcome.Kind != kind) {
		return result, &tool.Error{Code: tool.CodeInvalidInput, Message: "本次预览无法生成所选的单字段改法"}
	}
	action := map[string]i18n.Text{
		"correct_track":           i18n.T("修正曲目信息", "Correct track info"),
		"correct_release":         i18n.T("修正元数据", "Correct album info"),
		"change_release_group":    i18n.T("调整版本归组", "Change grouping"),
		"set_default_release":     i18n.T("设置默认版本", "Set default release"),
		"review_release_issue":    i18n.T("更新问题核对", "Review issue"),
		"claim_release":           i18n.T("认领旧版本修改", "Claim changes from an older release"),
		"merge_releases":          i18n.T("合并发行", "Merge releases"),
		"merge_artists":           i18n.T("合并艺人", "Merge artists"),
		"split_artist":            i18n.T("拆分艺人", "Split artist"),
		"rename_artist":           i18n.T("修改艺人主名", "Change artist main name"),
		"ignore_artist_candidate": i18n.T("更新候选提示", "Update duplicate artist suggestion"),
	}[name].In(locale)
	result.Summary = i18n.Tf("%s：%s", "%s: %s", action, result.Target).In(locale)
	return result, nil
}
