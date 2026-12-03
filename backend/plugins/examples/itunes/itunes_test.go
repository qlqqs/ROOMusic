package main

import (
	"reflect"
	"slices"
	"testing"
)

func TestStoresForQuery(t *testing.T) {
	for _, tc := range []struct {
		term string
		want []string
	}{
		{"てがみ", []string{"jp"}},
		{"潮線ノート", []string{"jp"}},
		{"云尺手记", []string{"tw", "jp"}},
		{"折霧年表", []string{"tw", "jp"}},
		{"Fog Timeline", []string{"us"}},
	} {
		t.Run(tc.term, func(t *testing.T) {
			if got := storesForQuery(tc.term); !slices.Equal(got, tc.want) {
				t.Errorf("商店顺序为 %v，期望 %v", got, tc.want)
			}
		})
	}
}

func TestAlbumID(t *testing.T) {
	const id int64 = 910002
	for _, store := range []string{"tw", "jp", "us"} {
		t.Run(store, func(t *testing.T) {
			value := albumID(store, id)
			if value != store+":910002" {
				t.Fatalf("拼接出的专辑编号为 %q", value)
			}
			gotStore, gotID, ok := splitAlbumID(value)
			if !ok || gotStore != store || gotID != id {
				t.Errorf("拆分 %q 得到 %q、%d、%v", value, gotStore, gotID, ok)
			}
		})
	}
	for _, value := range []string{"cn:910002", "gb:910002", "910002", "tw:", "tw:album", "tw:0", "tw:-1", "tw:0910002", "tw:9223372036854775808"} {
		t.Run(value, func(t *testing.T) {
			if store, id, ok := splitAlbumID(value); ok {
				t.Errorf("无效专辑编号 %q 被解析为 %q、%d", value, store, id)
			}
		})
	}
}

func TestCoverURL(t *testing.T) {
	const prefix = "https://is1-ssl.mzstatic.com/image/thumb/Music/910002/"
	for _, tc := range []struct {
		name, raw, want string
	}{
		{"声明的首个前缀", prefix + "100x100bb.png", prefix + "1200x1200bb.png"},
		{"声明的末个前缀", "https://is5-ssl.mzstatic.com/image/thumb/100x100bb.jpg", "https://is5-ssl.mzstatic.com/image/thumb/1200x1200bb.jpg"},
		{"未声明的域名", "https://is6-ssl.mzstatic.com/image/thumb/100x100bb.jpg", ""},
		{"未声明的路径", "https://is1-ssl.mzstatic.com/image/covers/100x100bb.jpg", ""},
		{"未声明的协议", "http://is1-ssl.mzstatic.com/image/thumb/100x100bb.jpg", ""},
		{"尺寸不符", prefix + "200x200bb.jpg", ""},
		{"尺寸只出现在目录中", prefix + "100x100bb.jpg/other.jpg", ""},
		{"文件名后有斜杠", prefix + "100x100bb.jpg/", ""},
		{"无文件扩展名", prefix + "100x100bb.", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := coverURL(tc.raw); got != tc.want {
				t.Errorf("coverURL(%q) = %q，期望 %q", tc.raw, got, tc.want)
			}
		})
	}
}

func TestAlbumMedia(t *testing.T) {
	const id = 910002
	songs := []entry{
		{WrapperType: "track", Kind: "song", CollectionID: id, TrackID: 920006, TrackName: "收起霧燈", ArtistName: "霧線郵差", DiscCount: 2, DiscNumber: 2, TrackNumber: 2, TrackTimeMillis: 154062},
		{WrapperType: "track", Kind: "song", CollectionID: id, TrackID: 920004, TrackName: "風向背面", ArtistName: "霧線郵差", DiscCount: 2, DiscNumber: 1, TrackNumber: 2, TrackTimeMillis: 205714},
		{WrapperType: "track", Kind: "song", CollectionID: id, TrackID: 920005, TrackName: "倒置航標", ArtistName: "霧線郵差", DiscCount: 2, DiscNumber: 2, TrackNumber: 1, TrackTimeMillis: 238691},
		{WrapperType: "track", Kind: "song", CollectionID: 910001, TrackID: 920001, TrackName: "折叠雨声", ArtistName: "雾线邮差", DiscCount: 1, DiscNumber: 1, TrackNumber: 1, TrackTimeMillis: 183427},
		{WrapperType: "track", Kind: "song", CollectionID: id, TrackID: 920003, TrackName: "潮針", ArtistName: "霧線郵差", DiscCount: 2, DiscNumber: 1, TrackNumber: 1, TrackTimeMillis: 192308},
	}
	want := []medium{
		{Position: 1, TrackCount: 2, Tracks: []track{
			{ExternalID: "920003", TrackNumber: 1, Title: "潮針", Artists: []string{"霧線郵差"}, DurationMS: 192308},
			{ExternalID: "920004", TrackNumber: 2, Title: "風向背面", Artists: []string{"霧線郵差"}, DurationMS: 205714},
		}},
		{Position: 2, TrackCount: 2, Tracks: []track{
			{ExternalID: "920005", TrackNumber: 1, Title: "倒置航標", Artists: []string{"霧線郵差"}, DurationMS: 238691},
			{ExternalID: "920006", TrackNumber: 2, Title: "收起霧燈", Artists: []string{"霧線郵差"}, DurationMS: 154062},
		}},
	}
	got, discs := albumMedia(id, songs)
	if discs != len(want) || !reflect.DeepEqual(got, want) {
		t.Errorf("曲表为 %d 碟 %+v，期望 %d 碟 %+v", discs, got, len(want), want)
	}
}
