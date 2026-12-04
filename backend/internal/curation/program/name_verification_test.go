package program

import (
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/metadata"
)

func TestStructuralNameValuesPatchesGroupTitle(t *testing.T) {
	const original, external, patched = "Coast—Xetters!", "COAST — LETTERS", "Coast—Letters!"
	evidence := catalog.CurationEvidence{
		ReleaseGroupMatchID: "synthetic-group",
		Title:               original,
		Authenticity:        map[string]metadata.Authenticity{"title": metadata.Real},
	}
	match := MatchResult{Status: "matched", Level: "release_group", GroupID: evidence.ReleaseGroupMatchID, GroupTitle: external}
	got, err := structuralNameValues(t.Context(), nil, evidence, match)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Before != original || got[0].After != patched || got[0].ExternalValue != external {
		t.Fatalf("核对候选 = %+v，期望本地 %q、改后 %q、外部原文 %q", got, original, patched, external)
	}
}
