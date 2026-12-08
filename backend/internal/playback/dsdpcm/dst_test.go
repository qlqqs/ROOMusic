package dsdpcm_test

import (
	"bytes"
	"io"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/playback/dsdio"
	"github.com/qlqq/roomusic/backend/internal/playback/dsdio/dst/dsttest"
	"github.com/qlqq/roomusic/backend/internal/playback/dsdpcm"
)

func TestDSTPCMSeekAndAdjacentCUE(t *testing.T) {
	f := dsttest.Format{Channels: 2, SampleRate: 44100 * 128}
	const frames = 4
	dsd, err := dsttest.SineDSD(f, frames)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := dsttest.RawDFF(f, dsd, dsttest.Tags{})
	if err != nil {
		t.Fatal(err)
	}
	compressed, err := dsttest.DSTDFF(f, dsd, dsttest.DFFOptions{Index: true})
	if err != nil {
		t.Fatal(err)
	}
	open := func(data []byte) *dsdpcm.Reader {
		source := bytes.NewReader(data)
		layout, err := dsdio.Probe(source, int64(len(data)))
		if err != nil {
			t.Fatal(err)
		}
		r, err := dsdpcm.New(t.Context(), source, layout)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	plain, encoded := open(raw), open(compressed)
	stride := f.Channels * 4
	perCue := encoded.Format().SampleRate / 75
	want := readAll(t, plain)
	if len(want) != frames*perCue*stride || !bytes.Equal(readAll(t, encoded), want) {
		t.Fatal("整轨 PCM 长度或样本不符")
	}
	pos := int64(2*perCue + 37)
	for _, r := range []*dsdpcm.Reader{plain, encoded} {
		if err := r.SeekFrame(pos); err != nil {
			t.Fatal(err)
		}
	}
	afterSeek := readAll(t, plain)
	if !bytes.Equal(afterSeek, want[int(pos)*stride:]) || !bytes.Equal(readAll(t, encoded), afterSeek) {
		t.Fatal("非零定位后的 PCM 不符")
	}
	// 两个相邻 CUE 区间 [1,3)、[3,4) 共用一个生产者；切段时继续读，保留滤波历史。
	if err := encoded.SeekFrame(int64(perCue)); err != nil {
		t.Fatal(err)
	}
	var joined []byte
	for _, count := range []int{2, 1} {
		limit := count * perCue * stride
		segment := readAll(t, io.LimitReader(encoded, int64(limit)))
		if len(segment) != limit {
			t.Fatalf("CUE 分段长度 %d，期望 %d", len(segment), limit)
		}
		joined = append(joined, segment...)
	}
	if !bytes.Equal(joined, want[perCue*stride:]) {
		t.Fatal("相邻 CUE 拼接与未压缩整轨对应样本不符")
	}
}
