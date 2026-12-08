package dsdpcm_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/playback/dsdio"
	"github.com/qlqq/roomusic/backend/internal/playback/dsdio/dst"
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

func TestDSTPCMCorruptSecondFrame(t *testing.T) {
	f := dsttest.Format{Channels: 1, SampleRate: 44100 * 64}
	raw, err := dsttest.SineDSD(f, 2)
	if err != nil {
		t.Fatal(err)
	}
	file, err := dsttest.DSTDFF(f, raw, dsttest.DFFOptions{Index: true})
	if err != nil {
		t.Fatal(err)
	}
	source := bytes.NewReader(file)
	layout, err := dsdio.Probe(source, int64(len(file)))
	if err != nil {
		t.Fatal(err)
	}
	second := binary.BigEndian.Uint64(file[layout.DSTIndex.Start+12:])
	// 第二帧改成保留位非零的原样帧头，容器、索引和第一帧仍完整。
	file[second] = 0x01
	r, err := dsdpcm.New(t.Context(), source, layout)
	if err != nil {
		t.Fatal(err)
	}
	pcm, err := io.ReadAll(r)
	if !errors.Is(err, dst.ErrCorrupt) {
		t.Fatalf("损坏的第二帧返回 %v，期望 dst.ErrCorrupt", err)
	}
	// DSD64 每个 DSD 字节产生一个 PCM 帧；出错时只能交付第一帧扣除滤波延迟的前缀。
	wantBytes := (f.FrameBytes() - r.Latency()) * f.Channels * 4
	if len(pcm) != wantBytes {
		t.Fatalf("返回了 %d 字节 PCM，第一帧的有效前缀应为 %d", len(pcm), wantBytes)
	}
}
