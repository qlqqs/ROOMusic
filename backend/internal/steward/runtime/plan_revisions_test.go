package runtime

import (
	"encoding/json"
	"fmt"
	"testing"
)

func TestPlanRevisionsClaimSourceRevision(t *testing.T) {
	const planID = "plan"
	const source = "10000000-0000-4000-8000-000000000001"
	const target = "10000000-0000-4000-8000-000000000002"

	for _, tc := range []struct {
		name  string
		steps [][2]int
		want  int
	}{
		{"连续边", [][2]int{{7, 8}, {8, 9}}, 9},
		{"断边", [][2]int{{7, 8}, {9, 10}}, 8},
		{"拒绝跳涨的收据", [][2]int{{7, 9}, {9, 10}}, 7},
		{"拒绝未递增的收据", [][2]int{{7, 7}, {8, 9}}, 7},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state := runState{planRevisions: planRevisions{}}
			for position, step := range tc.steps {
				input := json.RawMessage(fmt.Sprintf(`{"release_id":%q,"expected_revision":%d}`, source, step[0]))
				output := json.RawMessage(fmt.Sprintf(`{"release_id":%q,"revision":%d}`, source, step[1]))
				item := PlanItem{PlanID: planID, Position: position, Tool: "correct_release"}
				if err := state.recordPlanRevisions(t.Context(), item, input, output); err != nil {
					t.Fatal(err)
				}
			}

			original := fmt.Sprintf(`{"release_id":%q,"expected_revision":7,"source_release_id":%q,"source_revision":7,"preview":"预览令牌"}`, target, source)
			claim := PlanItem{PlanID: planID, Position: len(tc.steps), Tool: "claim_release", Input: json.RawMessage(original)}
			var got struct {
				ReleaseID        string `json:"release_id"`
				ExpectedRevision int    `json:"expected_revision"`
				SourceReleaseID  string `json:"source_release_id"`
				SourceRevision   int    `json:"source_revision"`
				Preview          string `json:"preview"`
			}
			executionInput := state.planRevisions.before(claim).executionInput(claim)
			if err := json.Unmarshal(executionInput, &got); err != nil {
				t.Fatal(err)
			}
			if got.ReleaseID != target || got.ExpectedRevision != 7 || got.SourceReleaseID != source ||
				got.SourceRevision != tc.want || got.Preview != "预览令牌" {
				t.Errorf("执行参数 = %s，期望仅来源版本衔接至 %d", executionInput, tc.want)
			}
			if string(claim.Input) != original {
				t.Errorf("批准参数被修改为 %s，原本为 %s", claim.Input, original)
			}
		})
	}
}
