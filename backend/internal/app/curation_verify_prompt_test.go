package app

import (
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/curation/model"
)

func TestBackgroundPromptVerifyEvidence(t *testing.T) {
	prompt := backgroundPrompt(model.VerifyEvidence)
	for _, want := range []string{
		"verify_name：typo、keep、undetermined",
		"verify_artist_credit、verify_artist_merge：same、different、undetermined",
		"release_merge：merge、keep、undetermined",
		"与结论一致",
		"选 different 会永久记下",
		"没有反证不要选",
		`{"items":[{"item_id":"…","verdict":"…","reason":"简短理由"}]}`,
	} {
		if !strings.Contains(prompt, want) {
			t.Errorf("后台核对提示词缺少 %q", want)
		}
	}
}

func TestBackgroundPromptRejudge(t *testing.T) {
	prompt := backgroundPrompt(model.Rejudge)
	suffix, ok := strings.CutPrefix(prompt, backgroundPrompt(model.VerifyEvidence))
	if !ok {
		t.Fatal("重判提示词应以前缀形式复用完整的后台核对提示词")
	}
	const want = "按 evidence 中原问题的类型和证据判断，答复使用最外层重判项的 item_id。"
	if suffix != want {
		t.Errorf("重判提示词追加语为 %q，期望 %q", suffix, want)
	}
}
