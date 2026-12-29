package catalog

import (
	"errors"
	"reflect"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

func TestPostgreSQLPresentTrackAudio(t *testing.T) {
	f := newPlacementFixture(t)
	ctx := t.Context()
	release := f.release("音频事实")
	for _, tc := range []struct {
		name, kind                       string
		codec                            any
		depth, rate, channels, bitrate   any
		wantCodec                        string
		wantDepth, wantRate, wantBitrate bool
	}{
		{"完整", "flac_vorbis_comment", " flac ", 24, 96000, 2, 900, "flac", true, true, true},
		{"空白编码", "cue_virtual", "\t \n", 16, 44100, 2, nil, "", true, true, false},
		{"没有事实", "m4a", nil, nil, nil, nil, nil, "", false, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id := f.track(release, tc.name, "present", 10)
			f.exec(`UPDATE tracks SET source_kind=$2,codec=$3,bit_depth=$4,sample_rate=$5,channels=$6,bitrate=$7 WHERE id=$1::uuid`,
				id, tc.kind, tc.codec, tc.depth, tc.rate, tc.channels, tc.bitrate)
			got, err := f.store.PresentTrackAudio(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			summaries, err := f.store.LoadTrackSummaries(ctx, []string{id})
			if err != nil || !reflect.DeepEqual(got, summaries[id].Source) {
				t.Fatalf("音频事实 %+v 与摘要 %+v 不同：%v", got, summaries[id].Source, err)
			}
			codec := ""
			if got.Codec != nil {
				codec = *got.Codec
			}
			if got.SourceKind != tc.kind || codec != tc.wantCodec || (got.Codec == nil) != (tc.wantCodec == "") ||
				(got.BitDepth != nil) != tc.wantDepth || (got.SampleRate != nil) != tc.wantRate || (got.Bitrate != nil) != tc.wantBitrate {
				t.Fatalf("音频事实不符：%+v", got)
			}
		})
	}

	missing := f.track(release, "不在场", "missing", 10)
	for name, id := range map[string]string{"不在场": missing, "不存在": uuid.New()} {
		if got, err := f.store.PresentTrackAudio(ctx, id); !errors.Is(err, ErrTrackNotFound) || got != (TrackAudioFacts{}) {
			t.Errorf("%s的曲目返回 %+v，%v", name, got, err)
		}
	}
	// 来源类型为空是数据错误，先于在场判定，与读取摘要一致。
	f.exec(`UPDATE tracks SET source_kind=' ' WHERE id=$1::uuid`, missing)
	if _, err := f.store.PresentTrackAudio(ctx, missing); err == nil || errors.Is(err, ErrTrackNotFound) {
		t.Errorf("来源类型为空时应报数据错误：%v", err)
	}
	if _, err := f.store.LoadTrackSummaries(ctx, []string{missing}); err == nil {
		t.Error("摘要读取接受了空的来源类型")
	}
}
