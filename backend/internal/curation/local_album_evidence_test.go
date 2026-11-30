package curation

import (
	"maps"
	"reflect"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/metadata"
	"github.com/qlqq/roomusic/backend/internal/catalog/textnorm"
)

func TestLocalAlbumRecordingEvidence(t *testing.T) {
	if err := textnorm.LoadEmbedded(); err != nil {
		t.Fatal(err)
	}
	id := "28747ba2-7a65-494a-bf5b-3d6e16331ac1"
	track := catalog.CurationTrack{Disc: 1, Position: 1, Title: "月光", Artist: "小舟", DurationSeconds: 163, CueISRC: "CN-Z9X-24-00001",
		Authenticity: map[string]metadata.Authenticity{"title": metadata.Real, "artist": metadata.Real},
		Identifiers:  map[string][]string{metadata.IdentifierMBRecording: {id}}}
	if layout := indexAlbumTracks([]catalog.CurationTrack{track, track}); layout != nil {
		t.Fatalf("碟曲位置重复仍得到 %v", layout)
	}
	pos := albumTrackPosition{1, 1}
	r := indexAlbumTracks([]catalog.CurationTrack{track})[pos]
	if !reflect.DeepEqual(r.isrcs, []string{"CNZ9X2400001"}) || !reflect.DeepEqual(r.recordingIDs, []string{id}) {
		t.Fatalf("CUE 和标签里的编号没有归一化：%+v", r)
	}
	other := r
	other.linkedRecording = "c5087454-448b-4687-8dd7-dde28f7986f9"
	if identified, described := recordingAgreement(r, other); identified || described {
		t.Fatalf("同位外部录音与本地 MBID 冲突，仍核对通过：%v %v", identified, described)
	}
	other = r
	other.artist = "另一位艺人"
	if identified, described := recordingAgreement(r, other); identified || described {
		t.Fatalf("录音编号相同覆盖了曲目艺人冲突：%v %v", identified, described)
	}
	repeated := albumTracklist{pos: r, {1, 2}: r, {1, 3}: r}
	if _, ok := compareAlbumTracks(repeated, repeated); ok {
		t.Fatal("三个位置重复同一首歌不应算三个独立依据")
	}
	onlyISRC := r
	onlyISRC.recordingIDs = nil
	aliases := albumTracklist{pos: r, {1, 2}: onlyISRC}
	if proof, ok := compareAlbumTracks(aliases, aliases); ok || proof.IdentifiedTracks != 1 {
		t.Fatalf("两种编号属于同一录音，计数应为一：%+v, %v", proof, ok)
	}
	withCodes, withoutCodes := albumTracklist{}, albumTracklist{}
	for i, name := range []string{"开场", "间奏", "返场"} {
		tagged := onlyISRC
		tagged.title = name
		pos := albumTrackPosition{1, i + 1}
		withCodes[pos] = tagged
		tagged.isrcs = nil
		withoutCodes[pos] = tagged
	}
	if _, ok := compareAlbumTracks(withCodes, withoutCodes); ok {
		t.Fatal("同一录音换三个曲名不能作为三首的文字证据")
	}
	second := r
	second.recordingIDs = nil
	second.isrcs = []string{"CNZ9X2400002"}
	second.title = "山河"
	r.recordingIDs = nil
	pair := albumTracklist{pos: r, {1, 2}: second}
	if proof, ok := compareAlbumTracks(pair, pair); !ok || proof.IdentifiedTracks != 2 || proof.MatchedTracks != 2 {
		t.Fatalf("两个不同位置和录音编号应可互证：%+v, %v", proof, ok)
	}
}

func TestLocalAlbumPeersRejectAmbiguousShortTracklist(t *testing.T) {
	a := albumTracklist{
		{1, 1}: {title: "渡口", artist: "小舟", seconds: 153, isrcs: []string{"CNZ9X2400001"}},
		{1, 2}: {title: "灯火", artist: "小舟", seconds: 197, isrcs: []string{"CNZ9X2400002"}},
	}
	b, c := maps.Clone(a), maps.Clone(a)
	b[albumTrackPosition{1, 3}] = localRecording{title: "月光", artist: "小舟", seconds: 160}
	c[albumTrackPosition{1, 3}] = localRecording{title: "海风", artist: "小舟", seconds: 270}
	members := []catalog.LocalAlbumMember{{Group: "a"}, {Group: "b"}, {Group: "c"}}
	if peers := localAlbumPeers(members, []albumTracklist{a, b, c}); len(peers) != 0 {
		t.Fatalf("短版同时匹配两个内容不同的长版，仍选择了归组成员 %v", peers)
	}
	if peers := localAlbumPeers(members, []albumTracklist{a, b, nil}); !reflect.DeepEqual(peers, [][]int{{0, 1}}) {
		t.Fatalf("同名但无共同录音的另一版妨碍有证据的两版归组：%v", peers)
	}
	members[1].Fixed = true
	if anchor, ok := localAlbumAnchor(members, []int{0, 1}); !ok || anchor != 1 {
		t.Fatalf("应选已有入口为目标，实际 %d, %v", anchor, ok)
	}
	members[0].Fixed = true
	if _, ok := localAlbumAnchor(members, []int{0, 1}); ok {
		t.Fatal("应保留双方已建立的入口")
	}
}
