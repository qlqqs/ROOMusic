package program

import (
	"fmt"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/metadata"
	"github.com/qlqq/roomusic/backend/internal/sources"
)

func nelsonsAlbum(n int) (catalog.CurationEvidence, sources.Release) {
	e, r := recordingNamesAlbum(n)
	e.Title, e.Artist, e.CatalogNumber = "Beethoven: Complete Symphonies", "Wiener Philharmoniker / Andris Nelsons", "483 7071"
	e.AlbumArtist = e.Artist
	r.Title, r.Group.Title = "Complete Symphonies", "Complete Symphonies"
	r.Labels[0].CatalogNumber = "UCCG-40091"
	r.Artists = []sources.Credit{
		{Name: "Beethoven", JoinPhrase: "; "},
		{Name: "Andris Nelsons", JoinPhrase: ", "},
		{Name: "Wiener Philharmoniker"},
	}
	e.Classical = true
	return e, r
}

func recordingNamesAlbum(n int) (catalog.CurationEvidence, sources.Release) {
	e, r := b3Album(n)
	e.Authenticity = map[string]metadata.Authenticity{"title": metadata.Real, "album_artist": metadata.Real, "catalog_number": metadata.Real}
	r.Complete = true
	r.Group.PrimaryType, r.Group.FirstReleaseDate = "Album", "2020"
	albumOnDiscs(&e, &r, n)
	r.TotalTracks = n
	return e, r
}

func albumRecordingSnapshot(method string, sampled []catalog.CurationTrack, r sources.Release) MatchSnapshot {
	snapshot := MatchSnapshot{Version: 1, Method: method, CandidateSetComplete: true, RecordingIDs: make(map[string]map[string]bool, len(sampled))}
	for _, local := range sampled {
		remote := r.Media[local.Disc-1].Tracks[local.Position-1]
		snapshot.RecordingIDs[local.ID] = map[string]bool{remote.RecordingID: true}
	}
	return snapshot
}

func albumAcoustIDSnapshot(e catalog.CurationEvidence, r sources.Release) MatchSnapshot {
	return albumRecordingSnapshot("acoustid", sampleFour(e.SortedTracks()), r)
}

func TestAlbumProvenRecordingNames(t *testing.T) {
	t.Run("Nelsons", func(t *testing.T) {
		e, r := nelsonsAlbum(44)
		got := decideAlbum(e, "acoustid", []sources.Release{r}, albumAcoustIDSnapshot(e, r))
		wantSoftAlbumMatch(t, got, "release_group", r.Group.ID, "title_artist_mismatch", "catalog_mismatch")
		if !got.reviewEdition() {
			t.Fatal("目录号不同应标记版本存疑")
		}
	})
	t.Run("Egorov", func(t *testing.T) {
		e, r := recordingNamesAlbum(6)
		e.Classical = true
		e.Title = "Beethoven Piano Concerto No. 5 'Emperor' & Mozart Piano Concerto No. 20"
		e.Artist = "Yuri Egorov, Philharmonia Orchestra, Wolfgang Sawallisch"
		e.CatalogNumber = "7243 4 83303 2 1"
		r.Title = `Beethoven: Piano Concerto no. 5 "Emperor" / Mozart: Piano Concerto no. 20`
		r.Group.Title = r.Title
		r.Labels[0].CatalogNumber = "CDE 7 67764 2"
		r.Artists = []sources.Credit{
			{Name: "Beethoven", JoinPhrase: ", "},
			{Name: "Mozart", JoinPhrase: "; "},
			{Name: "Philharmonia Orchestra", JoinPhrase: ", "},
			{Name: "Wolfgang Sawallisch", JoinPhrase: ", "},
			{Name: "Youri Egorov"},
		}
		got := decideAlbum(e, "acoustid", []sources.Release{r}, albumAcoustIDSnapshot(e, r))
		wantSoftAlbumMatch(t, got, "release_group", r.Group.ID, "title_artist_mismatch", "catalog_mismatch")
	})
	t.Run("Liszt", func(t *testing.T) {
		e, r := recordingNamesAlbum(6)
		e.Classical = true
		e.Title = "Liszt - The Complete Music for Solo Piano, Vol 24 - Beethoven and Hummel Septets"
		e.Artist = "Leslie Howard"
		r.Title = "The Complete Music for Solo Piano, Volume 24: Beethoven and Hummel Septets"
		r.Group.Title = r.Title
		r.Artists = []sources.Credit{{Name: "Franz Liszt", JoinPhrase: "; "}, {Name: "Leslie Howard"}}
		snapshot := albumAcoustIDSnapshot(e, r)
		t.Run("无版本差异", func(t *testing.T) {
			got := decideAlbum(e, "acoustid", []sources.Release{r}, snapshot)
			wantSoftAlbumMatch(t, got, "release", r.ID, "title_artist_mismatch")
			if got.reviewEdition() || len(got.Pairs) != len(e.Tracks) {
				t.Fatalf("应完整配对且无版本存疑，实际配对 %v，版本存疑=%t", got.Pairs, got.reviewEdition())
			}
		})
		t.Run("目录号不同", func(t *testing.T) {
			local := e
			local.CatalogNumber = "SYN-24"
			got := decideAlbum(local, "acoustid", []sources.Release{r}, snapshot)
			wantSoftAlbumMatch(t, got, "release_group", r.Group.ID, "title_artist_mismatch", "catalog_mismatch")
		})
	})
	t.Run("MAD HEAD LOVE", func(t *testing.T) {
		e, r := recordingNamesAlbum(3)
		e.Title, e.Artist = "MAD HEAD LOVE / POPPIN' APATHY", "米津玄师"
		e.Barcodes, e.BarcodeAuthenticity = []string{"4006381333931"}, []metadata.Authenticity{metadata.Real}
		r.Title = "MAD HEAD LOVE / ポッピンアパシー"
		r.Group.Title, r.Group.PrimaryType = r.Title, "Single"
		r.Artists = []sources.Credit{{Name: "米津玄師"}}
		for i := range e.Tracks {
			code := fmt.Sprintf("JPABC130%04d", i+1)
			e.Tracks[i].CueISRC = code
			r.Media[0].Tracks[i].ISRCs = []string{code}
		}
		snapshot := albumRecordingSnapshot("isrc", e.Tracks, r)
		got := decideAlbum(e, "isrc", []sources.Release{r}, snapshot)
		wantSoftAlbumMatch(t, got, "release_group", r.Group.ID, "barcode_mismatch", "title_mismatch")
		delete(snapshot.RecordingIDs, e.Tracks[2].ID)
		requireAlbumBlockedBy(t, decideAlbum(e, "isrc", []sources.Release{r}, snapshot), "title_mismatch")
	})
}

func TestAlbumProvenRecordingNamesISRCSample(t *testing.T) {
	for _, tc := range []struct {
		name       string
		positions  []int
		wantProven bool
	}{
		{"只有四首带码且全部吻合", []int{2, 3, 5, 6}, true},
		{"只有三首带码且全部吻合", []int{2, 3, 5}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, r := nelsonsAlbum(6)
			var tagged []catalog.CurationTrack
			for _, pos := range tc.positions {
				code := fmt.Sprintf("JPABC130%04d", pos)
				track := &e.Tracks[pos-1]
				track.Identifiers["isrc"] = []string{code}
				r.Media[0].Tracks[pos-1].ISRCs = []string{code}
				tagged = append(tagged, *track)
			}
			snapshot := albumRecordingSnapshot("isrc", tagged, r)
			got := decideAlbum(e, "isrc", []sources.Release{r}, snapshot)
			if tc.wantProven {
				wantSoftAlbumMatch(t, got, "release_group", r.Group.ID, "title_artist_mismatch", "catalog_mismatch")
				return
			}
			requireAlbumBlockedBy(t, got, "title_artist_mismatch")
		})
	}
}

func TestAlbumProvenRecordingNamesKeepConflicts(t *testing.T) {
	for _, name := range []string{
		"少一首声纹", "一首声纹结果为空", "声纹与曲表冲突", "非抽样曲目不能补足", "仅作曲家同名", "标题无关联", "外部合辑", "名字查询",
	} {
		t.Run(name, func(t *testing.T) {
			e, r := nelsonsAlbum(44)
			snapshot := albumAcoustIDSnapshot(e, r)
			method := "acoustid"
			want := []string{"title_artist_mismatch"}
			last := e.Tracks[len(e.Tracks)-1].ID
			switch name {
			case "少一首声纹":
				delete(snapshot.RecordingIDs, last)
			case "一首声纹结果为空":
				snapshot.RecordingIDs[last] = map[string]bool{}
			case "声纹与曲表冲突":
				snapshot.RecordingIDs[last] = map[string]bool{"different-recording": true}
				want = append(want, "acoustid_mismatch")
			case "非抽样曲目不能补足":
				delete(snapshot.RecordingIDs, last)
				snapshot.RecordingIDs[e.Tracks[1].ID] = map[string]bool{r.Media[0].Tracks[1].RecordingID: true}
			case "仅作曲家同名":
				e.AlbumArtist = "Beethoven"
			case "标题无关联":
				e.Title = "Beethoven: The String Quartets"
			case "外部合辑":
				r.Group.SecondaryTypes = []string{"Compilation"}
			case "名字查询":
				method, snapshot = "search", MatchSnapshot{}
			}
			got := decideAlbum(e, method, []sources.Release{r}, snapshot)
			if name == "名字查询" {
				want = []string{"title_mismatch", "artist_mismatch"}
			}
			requireAlbumBlockedBy(t, got, want...)
		})
	}
}
