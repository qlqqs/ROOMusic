package app

import (
	"net/http"
	"slices"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/catalog/testsupport"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

// 核实状态以值行为准：范围整轮替换后，同值仍是已核实，问题仍算已核对；值变了回到待核实，问题重新打开。
func TestPostgreSQLModelUnverifiedReviewSurvivesScopeReplacement(t *testing.T) {
	const suggested, otherSuggestion = "模型建议专辑", "模型另一建议"
	for _, scenario := range []string{"模型重跑换引文", "模型重跑改值", "本地复核", "复核重建缺席格", "改标签后本地复核"} {
		t.Run(scenario, func(t *testing.T) {
			f := newCurationFixture(t)
			f.enable(t)
			app := f.application
			release, track := seedCorrectionRelease(t, app, f.rootID, "合成核实目录", "扫描专辑")
			projectCorrections(t, app, release)
			run, item := claimCorrection(t, f.writer)
			bad := correctionPathAlbum(item.Releases[0])
			bad.Value, bad.Source.Quote = suggested, "不存在的引文"
			answers := []curation.FillField{bad}
			if scenario == "改标签后本地复核" {
				// 原来就没通过的建议，改标签后同样没通过，也不该引起重问。
				answers = append(answers, curation.FillField{Target: release, Field: "year", Value: "不详", Source: correctionPathAlbum(item.Releases[0]).Source})
			}
			completeCorrection(t, f, run, f.batch(t, "model"), item, answers...)
			first := correctionScopeOperation(t, f, item)
			if scenario == "本地复核" {
				// 模拟旧版核对器给出的拒绝原因：升级后复核得到的依据与值行不同，范围按整轮替换写入。
				mustExec(t, app, `UPDATE curation_correction_values
					SET review_basis=jsonb_set(review_basis,'{0,reason}','"unsupported_transformation"') WHERE operation_id=$1`, first)
			}
			settle := func() {
				t.Helper()
				testsupport.PendingArtworkFixture(t, app.database, release)
				testsupport.CompleteAttentionFixture(t, app.database, release)
			}
			settle()
			requireUnverifiedIssueCounts(t, f, 1, 0)

			var issues governance.ReleaseIssues
			getJSON(t, app, &f.admin, "/api/v1/releases/"+release+"/issues", &issues)
			index := slices.IndexFunc(issues.Fields, func(field governance.FieldIssue) bool {
				return field.Issue == "model_unverified:title" && field.Basis != nil
			})
			if index < 0 {
				t.Fatalf("待核实详情 %+v", issues)
			}
			field := issues.Fields[index]
			kept := app.request(t, http.MethodPost, issueReviewPath(release), reviewBody(issues.Revision, field.Issue, *field.Basis), &f.admin, idempotencyHeader(uuid.New()))
			if kept.Code != http.StatusOK {
				t.Fatalf("核实待核实值返回 HTTP %d：%s", kept.Code, kept.Body)
			}
			settle()
			b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_correction_values WHERE operation_id=$1 AND field='album' AND NOT unverified`, first)
			requireUnverifiedIssueCounts(t, f, 0, 1)

			value := suggested
			switch scenario {
			case "模型重跑换引文", "模型重跑改值":
				if scenario == "模型重跑改值" {
					value = otherSuggestion
				}
				run, item = claimCorrectionAgain(t, f, release, item)
				again := correctionPathAlbum(item.Releases[0])
				again.Value, again.Source.Quote = value, "另一段不存在的引文"
				completeCorrection(t, f, run, f.batch(t, "model"), item, again)
			case "本地复核":
				mustExec(t, app, `UPDATE curation_correction_scopes SET verify_version=6 WHERE directory_key=$1`, item.ID)
				requireCurationOK(t, f.writer.ReverifyCorrections(t.Context()))
			case "复核重建缺席格":
				// 旧版整轮替换时本轮没有专辑格，复核从历史值行重建缺席格。
				run, item = claimCorrectionAgain(t, f, release, item)
				completeCorrection(t, f, run, f.batch(t, "model"), item)
				mustExec(t, app, `UPDATE curation_correction_scopes SET verify_version=6 WHERE directory_key=$1`, item.ID)
				requireCurationOK(t, f.writer.ReverifyCorrections(t.Context()))
			case "改标签后本地复核":
				mustExec(t, app, `UPDATE tracks SET scan_tags='{"comments":[{"key":"COMMENT","value":"新备注"}]}' WHERE id=$1`, track)
				projectCorrections(t, app, release)
				b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_correction_scopes WHERE directory_key=$1 AND verify_version=0`, item.ID)
				requireCurationOK(t, f.writer.ReverifyCorrections(t.Context()))
				b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_correction_scopes WHERE directory_key=$1 AND status='done' AND redo_requested_at IS NULL
					AND result @> '[{"field":"year","accepted":false,"reason":"invalid_year"}]'`, item.ID)
				settle()
				b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_correction_values
					WHERE operation_id=$1 AND field='album' AND value=$2 AND NOT unverified`, correctionScopeOperation(t, f, item), suggested)
				requireUnverifiedIssueCounts(t, f, 0, 1)
				return
			}
			current := correctionScopeOperation(t, f, item)
			if current == "" || current == first {
				t.Fatalf("范围应整轮替换到新操作，首轮 %q，当前 %q", first, current)
			}
			settle()
			changed := scenario == "模型重跑改值"
			b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_correction_values
				WHERE operation_id=$1 AND field='album' AND value=$2 AND unverified=$3 AND review_basis IS NOT NULL`, current, value, changed)
			if changed {
				requireUnverifiedIssueCounts(t, f, 1, 0)
			} else {
				requireUnverifiedIssueCounts(t, f, 0, 1)
			}
		})
	}
}

func requireUnverifiedIssueCounts(t *testing.T, f *curationFixture, open, reviewed int64) {
	t.Helper()
	var list struct{ Summary governance.IssueSummary }
	getJSON(t, f.application, &f.admin, "/api/v1/release-issues?category=model_unverified&status=open", &list)
	if list.Summary.Open.ModelUnverified != open || list.Summary.Reviewed.ModelUnverified != reviewed {
		t.Fatalf("待核实问题 待处理 %d、已核对 %d，期望 %d、%d", list.Summary.Open.ModelUnverified, list.Summary.Reviewed.ModelUnverified, open, reviewed)
	}
}
