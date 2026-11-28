package program

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/sources"
)

func TestProgramReleaseTypeFieldPlanning(t *testing.T) {
	scanned := catalog.CurationEvidence{
		FieldInputs: map[string]json.RawMessage{"album_type": json.RawMessage(`["Single"]`)},
	}
	corrected := scanned
	corrected.Corrected = map[string]bool{"album_type": true}

	check := func(t *testing.T, fields map[string]catalog.CorrectionIntent, want []string) {
		t.Helper()
		intent, exists := fields["album_type"]
		if want == nil {
			if exists {
				t.Errorf("不应写入类型，实际意图 %+v", intent)
			}
			return
		}
		values, ok := intent.Value.([]string)
		if !exists || intent.Mode != catalog.CorrectionSet || !ok || !slices.Equal(values, want) {
			t.Errorf("类型意图为 %+v，期望 set %q", intent, want)
		}
	}

	for _, tc := range []struct {
		name     string
		evidence catalog.CurationEvidence
		group    sources.Group
		want     []string
	}{
		{name: "已有扫描值", evidence: scanned, group: sources.Group{PrimaryType: "Album"}, want: []string{"Album"}},
		{name: "已有人工修正", evidence: corrected, group: sources.Group{PrimaryType: "Album"}, want: []string{"Album"}},
		{name: "上游无值", evidence: scanned},
	} {
		t.Run(tc.name, func(t *testing.T) {
			check(t, groupFields(tc.evidence, MatchResult{GroupPrimaryType: tc.group.PrimaryType, GroupSecondaryTypes: tc.group.SecondaryTypes}), tc.want)
		})
	}
	for _, rule := range []string{"partial_subset", "partial_superset"} {
		t.Run(rule, func(t *testing.T) {
			fields := groupFields(scanned, MatchResult{Rule: rule, GroupPrimaryType: "EP"})
			check(t, fields, []string{"EP"})
		})
	}
}
