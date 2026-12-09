package recommend

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestPlaylistDraftOrderDurationAndUnavailableIDs(t *testing.T) {
	ids := []string{"b", "a", "b", "c", "d", "c"}
	want := []string{"b", "a", "c", "d"}
	times := map[string]float64{"b": 30.5, "a": 0, "c": 2.75, "d": 1}
	read := func(_ context.Context, unique []string) (map[string]float64, error) {
		t.Helper()
		if !slices.Equal(unique, want) {
			t.Fatalf("批量读取顺序为 %v，期望 %v", unique, want)
		}
		return times, nil
	}
	got, err := DraftPlaylist(t.Context(), "draft", "听雨", "器乐", ids, read)
	if err != nil || !reflect.DeepEqual(got, PlaylistDraft{"draft", "听雨", "器乐", want, 4, 34.25}) {
		t.Fatalf("草稿 %+v，错误 %v", got, err)
	}
	delete(times, "b")
	delete(times, "c")
	got, err = DraftPlaylist(t.Context(), "draft", "听雨", "器乐", ids, read)
	var missing UnavailableTracks
	if !errors.As(err, &missing) || !slices.Equal(missing, []string{"b", "c"}) || !strings.Contains(err.Error(), "b、c") || !reflect.DeepEqual(got, PlaylistDraft{}) {
		t.Fatalf("无效草稿 %+v，错误 %v", got, err)
	}
}

func TestFullLengthPlaylistDraftSize(t *testing.T) {
	ids := make([]string, 200)
	for i := range ids {
		ids[i] = fmt.Sprintf("00000000-0000-4000-8000-%012x", i+1)
	}
	draft, err := DraftPlaylist(t.Context(), "00000000-0000-4000-8000-000000000100", strings.Repeat("曲", 100), strings.Repeat("🎵", 300), ids, func(_ context.Context, ids []string) (map[string]float64, error) {
		durations := make(map[string]float64, len(ids))
		for _, id := range ids {
			durations[id] = 1
		}
		return durations, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	output, err := json.Marshal(draft)
	if err != nil || draft.Count != 200 || draft.Duration != 200 || !slices.Equal(draft.IDs, ids) || len(output) >= 64<<10 {
		t.Fatalf("满额草稿：%d 首，%g 秒，%d 字节，错误 %v", draft.Count, draft.Duration, len(output), err)
	}
}
