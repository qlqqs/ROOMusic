package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/library"
	"github.com/qlqq/roomusic/backend/internal/platform/diagnostics"
)

const maxReportFiles = 300

type groupReport struct {
	GeneratedAt time.Time         `json:"generated_at"`
	Build       map[string]string `json:"build"`
	Curation    *curationSummary  `json:"curation"`
	GroupID     string            `json:"group_id"`
	Releases    []releaseReport   `json:"releases"`
	Truncated   bool              `json:"truncated"`
	Errors      []string          `json:"errors"`
}

type releaseReport struct {
	ReleaseID         string                       `json:"release_id"`
	Title             string                       `json:"title"`
	ExternalLinks     []catalog.CurationReportLink `json:"external_links"`
	Attention         []string                     `json:"attention"`
	ManualCorrections bool                         `json:"manual_corrections"`
	Evidence          catalog.ReleaseEvidence      `json:"evidence"`
	CommonTags        []reportTag                  `json:"common_tags"`
	Files             []reportFile                 `json:"files"`
}

type reportFile struct {
	catalog.CurationReportFile
	Format        string      `json:"format,omitempty"`
	Tags          []reportTag `json:"tags,omitzero"`
	TagsOmitted   bool        `json:"tags_omitted,omitempty"`
	TagsTruncated bool        `json:"tags_truncated,omitempty"`
	ErrorCode     string      `json:"error_code,omitempty"`
}

type reportTag struct {
	Key       string `json:"key"`
	Value     string `json:"value"`
	Truncated bool   `json:"truncated"`
}

func releaseGroupReport(ctx context.Context, id string, store *catalog.Store, scans *library.Service, settings diagnosticSettings) (any, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	members, err := store.LoadCurationReportMembers(ctx, id)
	switch {
	case errors.Is(err, catalog.ErrInvalidGroupID):
		return nil, diagnostics.ErrInvalid
	case errors.Is(err, catalog.ErrReleaseGroupNotFound):
		return nil, diagnostics.ErrNotFound
	case err != nil:
		return nil, err
	}
	cur, codes := settings.curationSummary(ctx)
	out := groupReport{
		GroupID: id, GeneratedAt: time.Now().UTC(), Build: diagnostics.BuildSummary(),
		Curation: cur, Releases: make([]releaseReport, 0, len(members)),
		Errors: append([]string{}, codes...),
	}
	redactor := diagnostics.NewRedactor()
	type fileLocation struct{ rootID, path string }
	files := map[fileLocation]reportFile{}
	for _, m := range members {
		release := releaseReport{
			ReleaseID: m.ID, Title: redactor.Text(m.Title), ExternalLinks: m.Links,
			Attention: m.Attention, Evidence: m.Evidence, Files: make([]reportFile, 0, len(m.Files)),
		}
		for i := range release.ExternalLinks {
			link := &release.ExternalLinks[i]
			link.ExternalID = redactor.Text(link.ExternalID)
		}
		if err := release.redactEvidence(redactor); err != nil {
			return nil, err
		}
		for _, ref := range m.Files {
			location := fileLocation{ref.RootID, ref.Path}
			file, ok := files[location]
			if ok {
				file.SourceStatus = ref.SourceStatus
			} else {
				file.CurationReportFile = ref
				file.Path = redactor.Text(ref.Path)
				switch {
				case ctx.Err() != nil:
					file.ErrorCode = "timeout"
				case len(files) >= maxReportFiles:
					file.TagsOmitted = true
					out.Truncated = true
				default:
					file = readReportFile(ctx, scans, ref, file)
					files[location] = file
				}
			}
			release.Files = append(release.Files, file)
		}
		release.collectCommonTags(redactor)
		out.Releases = append(out.Releases, release)
	}
	return out, nil
}

func (r *releaseReport) redactEvidence(redactor *diagnostics.Redactor) error {
	var err error
	for i := range r.Evidence.Fields {
		f := &r.Evidence.Fields[i]
		if f.Layer == "manual" {
			r.ManualCorrections = true
		}
		if f.Value, err = redactEvidenceJSON(f.Value, redactor); err != nil {
			return err
		}
		if f.Evidence, err = redactEvidenceJSON(f.Evidence, redactor); err != nil {
			return err
		}
	}
	if g := r.Evidence.Grouping; g != nil {
		for i, ref := range g.SourceRefs {
			g.SourceRefs[i] = redactor.Text(ref)
		}
	}
	return nil
}

// 磁盘句柄的解析不能被 context 中断。限制在途读取，超时后由读取方释放槽位。
var reportReadSlots = make(chan struct{}, 4)

func readReportFile(ctx context.Context, scans *library.Service, ref catalog.CurationReportFile, file reportFile) reportFile {
	select {
	case reportReadSlots <- struct{}{}:
	case <-ctx.Done():
		file.ErrorCode = "timeout"
		return file
	}
	done := make(chan reportFile, 1)
	go func(result reportFile) {
		defer func() { <-reportReadSlots }()
		read, err := scans.ReadLibraryFile(ctx, ref.RootID, ref.Path)
		switch {
		case ctx.Err() != nil:
			result.ErrorCode = "timeout"
		case errors.Is(err, library.ErrLibraryPathNotFound):
			result.ErrorCode = "file_not_found"
		case errors.Is(err, library.ErrInvalidLibraryFile):
			result.ErrorCode = "invalid_file"
		case err != nil:
			result.ErrorCode = "file_unavailable"
		default:
			result.Format = read.Format
			result.TagsTruncated = read.RawTagsTruncated
			result.Tags = make([]reportTag, 0, len(read.RawTags))
			for _, t := range read.RawTags {
				result.Tags = append(result.Tags, reportTag{t.Key, t.Value, t.Truncated})
			}
		}
		done <- result
	}(file)
	select {
	case result := <-done:
		return result
	case <-ctx.Done():
		file.ErrorCode = "timeout"
		return file
	}
}

// 对原始标签按出现次数求交集，再脱敏；不同原文不能因替换成同一占位符而被合并。
func (r *releaseReport) collectCommonTags(redactor *diagnostics.Redactor) {
	var counts map[reportTag]int
	var ordered []reportTag
	for _, f := range r.Files {
		if f.Tags == nil {
			continue
		}
		current := map[reportTag]int{}
		for _, tag := range f.Tags {
			current[tag]++
		}
		if counts == nil {
			counts = current
			ordered = f.Tags
			continue
		}
		for tag, n := range counts {
			counts[tag] = min(n, current[tag])
		}
	}
	r.CommonTags = []reportTag{}
	for _, tag := range ordered {
		if counts[tag] > 0 {
			r.CommonTags = append(r.CommonTags, tag)
			counts[tag]--
		}
	}
	for i := range r.Files {
		f := &r.Files[i]
		if f.Tags == nil {
			continue
		}
		for _, tag := range r.CommonTags {
			counts[tag]++
		}
		tags := make([]reportTag, 0, len(f.Tags)-len(r.CommonTags))
		for _, tag := range f.Tags {
			if counts[tag] > 0 {
				counts[tag]--
				continue
			}
			tags = append(tags, tag.redacted(redactor))
		}
		f.Tags = tags
	}
	for i, tag := range r.CommonTags {
		r.CommonTags[i] = tag.redacted(redactor)
	}
}

func (t reportTag) redacted(redactor *diagnostics.Redactor) reportTag {
	if redactor.Text(t.Key+"=") == "[redacted]" {
		t.Value = "[redacted]"
	} else {
		t.Value = redactor.Text(t.Value)
	}
	t.Key = redactor.Text(t.Key)
	return t
}

// 整理依据也包含标签引文、模型输出和相对路径。保留 JSON 的层级与数字精度，只替换文本。
func redactEvidenceJSON(raw json.RawMessage, r *diagnostics.Redactor) (json.RawMessage, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var v any
	if err := decoder.Decode(&v); err != nil {
		return nil, err
	}
	return json.Marshal(redactEvidenceValue(v, r))
}

func redactEvidenceValue(v any, r *diagnostics.Redactor) any {
	switch val := v.(type) {
	case string:
		return r.Text(val)
	case []any:
		for i := range val {
			val[i] = redactEvidenceValue(val[i], r)
		}
	case map[string]any:
		for k, item := range val {
			val[k] = redactEvidenceValue(item, r)
		}
	}
	return v
}
