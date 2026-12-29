package app

import (
	"testing"
)

// 扫描报告与目录接口共用一份待认领集合：报告先读，建好集合；重建间隔之内再出现的旧版本，两边都还看不到。
// 若目录接口另有一份，它的首次构建会立即包含后来的旧版本。
func TestPostgreSQLScanReportAndClaimHintsShareClaimSet(t *testing.T) {
	environment := newClaimRescanEnvironment(t, "a", "b")
	application := environment.application
	oldA, _ := environment.releaseIDs(t, "a")
	late, _ := environment.releaseIDs(t, "b")
	environment.correct(t, oldA, "旧版本的人工标题")
	environment.correct(t, late, "后来才不见的旧版本")
	for number := 1; number <= 2; number++ {
		environment.write(t, "a", number, byte(100+number), "Replaced")
	}
	scan := startScanFeedback(t, application, &environment.admin)
	reported := func() []string {
		t.Helper()
		albums := scanFeedbackReport(t, application, &environment.admin, scan)["added_albums"].(map[string]any)["items"].([]any)
		if len(albums) != 1 {
			t.Fatalf("报告的新增专辑 = %v，期望一张", albums)
		}
		return hintIDs(albums[0].(map[string]any)["claim_hints"].([]any))
	}
	if got := reported(); len(got) != 1 || got[0] != oldA {
		t.Fatalf("报告的认领提示 = %v，期望只有 %s", got, oldA)
	}

	newA, _ := environment.releaseIDs(t, "a")
	mustExec(t, application, `UPDATE tracks SET source_status='missing' WHERE medium_id IN (SELECT id FROM media WHERE release_id=$1::uuid)`, late)
	mustExec(t, application, `UPDATE releases SET relative_directory='a' WHERE id=$1::uuid`, late)
	hints := decodeJSONMap(t, application.request(t, "GET", claimHintsPath(newA), nil, &environment.admin, nil))["items"].([]any)
	if got := hintIDs(hints); len(got) != 1 || got[0] != oldA {
		t.Errorf("目录接口的认领提示 = %v，期望与报告用同一份集合，只有 %s", got, oldA)
	}
	if got := reported(); len(got) != 1 || got[0] != oldA {
		t.Errorf("再读报告的认领提示 = %v，期望只有 %s", got, oldA)
	}
}

func hintIDs(hints []any) []string {
	ids := make([]string, len(hints))
	for index, hint := range hints {
		ids[index] = hint.(map[string]any)["id"].(string)
	}
	return ids
}
