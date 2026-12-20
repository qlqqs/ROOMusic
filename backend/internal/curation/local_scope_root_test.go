package curation

import (
	"path"
	"reflect"
	"slices"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog"
)

func TestLocalScopeGroupingDirectories(t *testing.T) {
	ids := []string{"first", "second"}
	for _, tc := range []struct {
		name   string
		dir    string
		keys   []string
		groups [][]string
	}{
		{name: "库根发行各自独立", dir: ".", groups: [][]string{{"first"}, {"second"}}},
		{name: "同一子目录连成一组", dir: "Album", keys: []string{"dir/root/Album"}, groups: [][]string{{"first", "second"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			keys := make(map[string][]string, len(ids))
			for _, id := range ids {
				release := catalog.LocalScopeRelease{
					ID: id, Root: "root", Artist: "Harbor Ensemble", AlbumArtist: "Harbor Ensemble",
					Tracks: []catalog.LocalScopeTrack{{
						Path: path.Join(tc.dir, id+".flac"), Position: 1,
						Album: catalog.LocalObservation{Value: "Shared Album", Source: "tag"},
					}},
				}
				keys[release.ID] = localScopeKeys(release)
				if !slices.Equal(keys[release.ID], tc.keys) {
					t.Errorf("发行 %s 的连通键为 %v，期望 %v", release.ID, keys[release.ID], tc.keys)
				}
			}
			if got := connectedLocalGroups(keys, ids); !reflect.DeepEqual(got, tc.groups) {
				t.Errorf("发行连通范围为 %v，期望 %v", got, tc.groups)
			}
		})
	}
}

func TestLocalScopeDataMergeGroups(t *testing.T) {
	for _, tc := range []struct {
		name   string
		groups [][]string
		want   [][]string
	}{
		{"多组合并后排序", [][]string{{"b", "d"}, {"c"}, {"a"}}, [][]string{{"a", "b", "c", "d"}}},
		{"单组保持原有顺序", [][]string{{"b", "a"}}, [][]string{{"b", "a"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := localScopeData{groups: tc.groups}
			data.mergeGroups()
			if !reflect.DeepEqual(data.groups, tc.want) {
				t.Errorf("合并后的范围为 %v，期望 %v", data.groups, tc.want)
			}
		})
	}
}
