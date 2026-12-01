package main

import "github.com/extism/go-pdk"

//go:wasmexport describe
func describe() uint32 {
	pdk.OutputString(`{"capabilities":["cover_art","artist_image"]}`)
	return 0
}

//go:wasmexport cover_art
func coverArt() uint32 {
	var q struct{ Kind, MBID, Title, Artist string }
	if pdk.InputJSON(&q) != nil || q.Kind != "release" || q.MBID != "release-42" || q.Title != "潮线以北" || q.Artist != "纸屿" {
		return 1
	}
	pdk.OutputString(`{"url":"https://images.example.org/art/cover.png","mime":"image/png"}`)
	return 0
}

//go:wasmexport artist_image
func artistImage() uint32 {
	var q struct{ MBID, Name, Wikidata string }
	if pdk.InputJSON(&q) != nil || q.MBID != "artist-7" || q.Name != "纸屿" || q.Wikidata != "Q7" {
		return 1
	}
	pdk.OutputString(`{"external_id":"portrait-7","url":"https://images.example.org/art/artist-portrait.png","author":"纸屿","source_url":"https://images.example.org/artist/7"}`)
	return 0
}

func main() {}
