package upstreammock

import "net/http"

func (s *Server) pluginDemo(r *http.Request, empty bool) response {
	if empty {
		return missing()
	}
	q := r.URL.Query()
	const base = "https://lyrics.example.org/api"
	switch r.PathValue("kind") {
	case "lyrics":
		trackID, lyricsID := q.Get("track_id"), q.Get("lyrics_id")
		if trackID != "" && trackID != "demo-track-tide" || lyricsID != "" && lyricsID != "demo-tide" ||
			trackID == "" && lyricsID == "" && (q.Get("title") != "潮汐信箱" || q.Get("artist") != "纸屿") {
			return missing()
		}
		return ok(object{
			"kind": "plain", "text": "海岸的灯亮了\n潮汐寄来一封信", "source_url": base + "/songs/tide", "external_id": "demo-tide",
			"title": "潮汐信箱", "artist": "纸屿", "duration_seconds": 180, "track_id": "demo-track-tide",
		})
	case "artist_bio":
		if q.Get("mbid") == "" && q.Get("name") == "折纸灯乐团" && q.Get("lang") == "zh" {
			return ok(object{"lang": "zh", "text": "折纸灯乐团是虚构的民谣组合，名字来自乐手在码头折出的第一盏纸灯。", "source_url": base + "/artists/paper-lantern", "external_id": "demo-paper-lantern"})
		}
		if q.Get("mbid") != "10000000-0000-4000-8000-000000000003" || q.Get("lang") != "zh" {
			return missing()
		}
		return ok(object{"lang": "zh", "text": "<p>纸屿是合成目录中的独奏者，作品记录海岸的声音。</p>", "source_url": base + "/artists/solo", "external_id": "demo-solo"})
	}
	return missing()
}
