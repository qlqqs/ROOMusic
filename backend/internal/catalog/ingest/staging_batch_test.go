package ingest

import (
	"context"
	"database/sql"
	"errors"
	"testing"
)

// stagingRecorder 记下每条写入语句保留封面的路径；fail 非空时让语句失败。
type stagingRecorder struct {
	statements [][]string
	kept       map[string]bool
	fail       error
}

func (r *stagingRecorder) ExecContext(_ context.Context, _ string, args ...any) (sql.Result, error) {
	if r.fail != nil {
		return nil, r.fail
	}
	paths, artworks := args[3].([]string), args[5].([]*string)
	r.statements = append(r.statements, paths)
	for i, path := range paths {
		r.kept[path] = artworks[i] != nil
	}
	return nil, nil
}

func stagedArtworkFixture(t *testing.T, path, album string) StagedObservation {
	t.Helper()
	staged, err := EncodeObservation("root", artworkPriorityObservation(t, path, album, 1, false))
	if err != nil {
		t.Fatal(err)
	}
	return staged
}

// 一条语句不能两次改写同一行：路径重复时从重复处另起一条，其余仍合在一起。
func TestObservationStagerSplitsRepeatedPaths(t *testing.T) {
	recorder := &stagingRecorder{kept: map[string]bool{}}
	stager := NewObservationStager("scan", "root")
	if err := stager.Write(t.Context(), recorder); err != nil || len(recorder.statements) != 0 {
		t.Fatalf("空批仍执行了语句：%v %v", recorder.statements, err)
	}
	a, b := stagedArtworkFixture(t, "Album/a.flac", "甲"), stagedArtworkFixture(t, "Album/b.flac", "乙")
	if err := stager.Write(t.Context(), recorder, a, b, a, b, b); err != nil {
		t.Fatal(err)
	}
	if len(recorder.statements) != 3 || len(recorder.statements[0]) != 2 || len(recorder.statements[1]) != 2 || len(recorder.statements[2]) != 1 {
		t.Fatalf("语句划分 = %v", recorder.statements)
	}
}

// 事务没有提交时，登记要回到写入前：既空出本批占用的范围，也恢复同一路径原先占用的范围。
func TestObservationStagerRollbackRestoresClaims(t *testing.T) {
	recorder := &stagingRecorder{kept: map[string]bool{}}
	stager := NewObservationStager("scan", "root")
	write := func(observations ...StagedObservation) error {
		return stager.Write(t.Context(), recorder, observations...)
	}
	if err := write(stagedArtworkFixture(t, "Album/01.flac", "甲")); err != nil {
		t.Fatal(err)
	}
	// 01 改到乙、02 占用丙，整批失败后都要撤回。
	recorder.fail = errors.New("合成写入失败")
	if err := write(stagedArtworkFixture(t, "Album/01.flac", "乙"), stagedArtworkFixture(t, "Album/02.flac", "丙"),
		stagedArtworkFixture(t, "Album/01.flac", "丁")); !errors.Is(err, recorder.fail) {
		t.Fatalf("写入错误 = %v", err)
	}
	stager.Rollback()
	recorder.fail = nil
	if err := write(stagedArtworkFixture(t, "Album/03.flac", "甲"), stagedArtworkFixture(t, "Album/04.flac", "乙"),
		stagedArtworkFixture(t, "Album/05.flac", "丙"), stagedArtworkFixture(t, "Album/06.flac", "丁")); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]bool{"Album/01.flac": true, "Album/03.flac": false, "Album/04.flac": true, "Album/05.flac": true, "Album/06.flac": true} {
		if recorder.kept[path] != want {
			t.Errorf("%s 保留封面 = %v，期望 %v", path, recorder.kept[path], want)
		}
	}
	// 成功写入后没有可撤回的内容以外的登记：删掉占用者，范围才空出。
	stager.Forget([]string{"Album/01.flac", "Album/未暂存.flac"})
	if err := write(stagedArtworkFixture(t, "Album/07.flac", "甲")); err != nil {
		t.Fatal(err)
	}
	if !recorder.kept["Album/07.flac"] {
		t.Error("占用者删除后，后来的封面没有保留")
	}
}
