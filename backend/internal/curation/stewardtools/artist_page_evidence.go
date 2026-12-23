package stewardtools

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/steward/tool"
)

func missingPageEvidence(err error) bool {
	var f *operations.Failure
	if errors.As(err, &f) {
		return f.Code == "no_evidence" || f.Code == "invalid_citation"
	}
	var t *tool.Error
	if errors.As(err, &t) {
		return t.Code == "fetch_blocked_address" || t.Code == "fetch_blocked_port" || t.Code == "fetch_not_text"
	}
	return false
}

// pageExcerpt 是出处页里提及本地艺人名的一段原文，随艺人身份建议存为证据。
type pageExcerpt struct {
	URL   string `json:"url"`
	Quote string `json:"quote"`
}

// artistPageEvidence 从本项读过的出处页摘出提及本地艺人名的片段。
func artistPageEvidence(ctx context.Context, run *curation.ModelRun, item curation.PendingItem, urls []string) ([]pageExcerpt, error) {
	if run.EvidencePage == nil {
		return nil, operations.Conflict("no_evidence", i18n.T("需要本项读取的出处页", "Provide a source page read for this item"))
	}
	var local struct {
		Names []string `json:"names"`
	}
	if err := json.Unmarshal(item.Evidence, &local); err != nil {
		return nil, err
	}
	proof := make([]pageExcerpt, 0, len(urls))
	for _, ref := range urls {
		content, _, err := run.EvidencePage(ctx, item.ID, ref)
		if err != nil {
			return nil, err
		}
		text := []rune(content)
		lower := strings.ToLower(content)
		start := -1
		for _, name := range local.Names {
			if offset := curation.BoundedIndex(lower, strings.ToLower(name)); offset >= 0 {
				// 小写化可能改变字节数，截取位置按小写结果的字符数映射。
				start = len([]rune(lower[:offset]))
				break
			}
		}
		if start < 0 {
			return nil, operations.Conflict("no_evidence", i18n.T("出处未提及该艺人", "The source does not mention this artist"))
		}
		proof = append(proof, pageExcerpt{URL: ref, Quote: string(text[max(0, start-500):min(len(text), start+1500)])})
	}
	return proof, nil
}
