package similar

import (
	"slices"

	"github.com/qlqq/roomusic/backend/internal/playback/sonic"
)

// testNames 由 testID 登记，把结果里的 ID 换回名称。
var testNames = map[string]string{}

// testID 把用例里的可读名称的前 16 字节作为曲目 ID，保持名称的先后次序。
func testID(name string) string {
	var id trackID
	copy(id[:], name)
	testNames[id.String()] = name
	return id.String()
}

func NewIndex() *Index { return newIndex(0) }

// Add 按 ID 次序插入一首留在进程内的曲目。
func (idx *Index) Add(name, album, artist, title string, raw *sonic.Embedding, tags *sonic.Tags) {
	id, _ := parseID(testID(name))
	at, _ := idx.find(id)
	stored, invNorm := newRecord(raw, tags)
	idx.ids = slices.Insert(idx.ids, int(at), id)
	idx.versions = slices.Insert(idx.versions, int(at), version{})
	idx.albums = slices.Insert(idx.albums, int(at), idx.albumKeys.code(album))
	idx.artists = slices.Insert(idx.artists, int(at), idx.artistKeys.code(artist))
	idx.titles = slices.Insert(idx.titles, int(at), TitleKey(title))
	idx.invNorms = slices.Insert(idx.invNorms, int(at), invNorm)
	idx.tagged = slices.Insert(idx.tagged, int(at), tags != nil)
	idx.loc = slices.Insert(idx.loc, int(at), inMemory|uint32(len(idx.delta)))
	idx.delta = append(idx.delta, stored)
}

// withTestIDs 把起点里的曲目名称换成 ID，专辑与艺人键原样使用。
func withTestIDs(start Start) Start {
	if start.Kind == "track" {
		start.ID = testID(start.ID)
	}
	start.Tracks = slices.Clone(start.Tracks)
	for i := range start.Tracks {
		start.Tracks[i].ID = testID(start.Tracks[i].ID)
	}
	start.Exclude = slices.Clone(start.Exclude)
	for i, name := range start.Exclude {
		start.Exclude[i] = testID(name)
	}
	if start.Allow != nil {
		allow := make(map[string]bool, len(start.Allow))
		for name, allowed := range start.Allow {
			allow[testID(name)] = allowed
		}
		start.Allow = allow
	}
	return start
}
