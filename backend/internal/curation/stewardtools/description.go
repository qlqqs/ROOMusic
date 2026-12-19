package stewardtools

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/sources"
	"github.com/qlqq/roomusic/backend/internal/steward/tool"
)

func (a adapter) descriptionTool(available availability) tool.Definition {
	return tool.Definition{Name: "submit_description", Description: "为当前专辑或艺人提交带网页引用的纯文本介绍。", Label: "补全介绍", LabelEn: "Generate description", Scope: tool.ScopeShared, Revertible: true, Preview: a.previewDescription, MinRole: tool.RoleAdmin, Available: available,
		Input:  json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{"item_id":` + idSchema + `,"text":{"type":"string","minLength":20,"maxLength":4000},"lang":{"type":"string","enum":["zh","en"]},"citations":{"type":"array","minItems":1,"maxItems":5,"items":{"type":"object","additionalProperties":false,"properties":{"url":` + urlSchema + `,"title":{"type":"string","maxLength":500}},"required":["url","title"]}}},"required":["item_id","text","lang","citations"]}`),
		Output: json.RawMessage(`{"type":"object"}`), Handler: a.submitDescription}
}

func (a adapter) previewDescription(ctx context.Context, c tool.Caller, raw json.RawMessage) (tool.Preview, error) {
	var in struct {
		ItemID string `json:"item_id"`
		Text   string
	}
	if json.Unmarshal(raw, &in) != nil {
		return tool.Preview{}, invalid()
	}
	run, items, err := a.claimed(ctx, c)
	if err != nil {
		return tool.Preview{}, err
	}
	item, err := selectItem(items, in.ItemID, false)
	if err != nil {
		return tool.Preview{}, err
	}
	if run.TaskKind != "description_model" || run.PendingItemID != item.ID || !item.IsDescription() {
		return tool.Preview{}, outOfBatch()
	}
	target, field := item.TargetID, "description"
	if item.Kind == "artist_description" {
		target, field = item.ArtistID, "bio"
	}
	return tool.Preview{Target: target, Summary: i18n.T("补全介绍", "Generate description").In(i18n.FromContext(ctx)), BackgroundDirect: true, Changes: []tool.Change{{Field: field, After: in.Text}}}, nil
}

func (a adapter) submitDescription(ctx context.Context, c tool.Caller, raw json.RawMessage) (json.RawMessage, error) {
	var in struct {
		ItemID     string `json:"item_id"`
		Text, Lang string
		Citations  []catalog.Citation
	}
	if json.Unmarshal(raw, &in) != nil {
		return nil, invalid()
	}
	in.Text = strings.TrimSpace(in.Text)
	if n := utf8.RuneCountInString(in.Text); n < 20 || n > 4000 || strings.ContainsRune(in.Text, 0) || sources.PlainText(in.Text) != strings.Join(strings.Fields(in.Text), " ") {
		return nil, &tool.Error{Code: tool.CodeInvalidInput, Message: "介绍须为 20–4000 字的纯文本"}
	}
	if err := curation.ValidateCitations(in.Citations); err != nil {
		return nil, toolError(err)
	}
	run, items, err := a.claimed(ctx, c)
	if err != nil {
		return nil, err
	}
	item, err := selectItem(items, in.ItemID, false)
	if err != nil {
		return nil, err
	}
	if run.TaskKind != "description_model" || run.PendingItemID != item.ID || !item.IsDescription() {
		return nil, outOfBatch()
	}
	var evidence descriptionEvidence
	if err = json.Unmarshal(item.Evidence, &evidence); err != nil {
		return nil, err
	}
	if in.Lang != evidence.Lang {
		return nil, &tool.Error{Code: tool.CodeInvalidInput, Message: "介绍语言必须与本项指定的 lang 一致"}
	}
	if err = a.writer.CheckDescriptionClaim(ctx, item); err != nil {
		return nil, toolError(err)
	}
	if err = checkDescriptionPages(ctx, run, item, evidence, in.Citations); err != nil {
		return nil, toolError(err)
	}
	ctx = bindItem(ctx, run, c, item)
	batch, err := run.Batch(ctx)
	if err != nil {
		return nil, toolError(err)
	}
	d := sources.ArtistBio{Attribution: sources.Attribution{Source: "web_search", SourceURL: in.Citations[0].URL}, ID: item.TargetType, Text: in.Text, Lang: in.Lang}
	var result curation.ExternalApplied
	if item.Kind == "artist_description" {
		result, err = a.writer.ApplyArtistBio(ctx, curation.ArtistBioRequest{ArtistID: item.ArtistID, BatchID: batch, Key: c.IdempotencyKey, RequestID: c.RequestID, Bio: d, Citations: in.Citations})
	} else {
		result, err = a.writer.ApplyReleaseDescription(ctx, curation.ReleaseDescriptionRequest{ReleaseID: item.TargetID, BatchID: batch, Key: c.IdempotencyKey, RequestID: c.RequestID, Description: d, Citations: in.Citations})
	}
	if err != nil {
		return nil, toolError(err)
	}
	return json.Marshal(result)
}

type descriptionEvidence struct {
	Name, Title, Artist, Lang string
	Artists                   []string
	Existing                  struct {
		SourceURL string `json:"source_url"`
	}
}

func checkDescriptionPages(ctx context.Context, run *curation.ModelRun, item curation.PendingItem, local descriptionEvidence, citations []catalog.Citation) error {
	if run.EvidencePage == nil {
		return &tool.Error{Code: "invalid_citation", Message: "缺少本项的搜索或读取记录"}
	}
	names := []string{local.Name}
	if item.Kind == "release_description" {
		names = []string{local.Title, local.Artist}
	}
	matched := false
	for _, ref := range citations {
		page, fetched, err := run.EvidencePage(ctx, item.ID, ref.URL)
		// 已读过的原文即使在截断后重取失败，也能核对身份。
		if fetched && ref.URL == local.Existing.SourceURL {
			matched = true
		}
		if err != nil {
			var failure *operations.Failure
			if errors.As(err, &failure) {
				return err
			}
			var te *tool.Error
			if errors.As(err, &te) && strings.HasPrefix(string(te.Code), "fetch_") {
				continue
			}
			return err
		}
		matched = matched || curation.DescriptionPageMatches(page, names, local.Artists...)
	}
	if !matched {
		message := "至少一条引用的网页正文须含有本项的艺人名"
		if item.Kind == "release_description" {
			message = "至少一条引用的网页正文须同时含有本项的专辑标题和艺人名"
		}
		return &tool.Error{Code: "no_evidence", Message: message}
	}
	return nil
}
