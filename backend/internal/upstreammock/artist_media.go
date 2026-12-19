package upstreammock

import (
	"net/http"
	"net/url"
	"strings"
)

type article struct {
	Title string `json:"title"`
	Intro string `json:"intro"`
}

type artistMedia struct {
	QID          string             `json:"qid"`
	NoP434       bool               `json:"no_p434"`
	LinkWikidata bool               `json:"link_wikidata"`
	Commons      string             `json:"commons"`
	Image        string             `json:"image"`
	Articles     map[string]article `json:"articles"`
	FanartID     string             `json:"fanart_id"`
	AudioDBID    string             `json:"audiodb_id"`
	BiographyCN  string             `json:"biography_cn"`
	BiographyEN  string             `json:"biography_en"`
}

func articleURL(lang, title string) string {
	return "https://" + lang + ".wikipedia.org/wiki/" + url.PathEscape(strings.ReplaceAll(title, " ", "_"))
}

func (m artistMedia) relations() []object {
	links := []object{}
	if m.LinkWikidata {
		links = append(links, object{"type": "wikidata", "url": object{"resource": "https://www.wikidata.org/wiki/" + m.QID}})
	}
	for _, lang := range []string{"zh", "en"} {
		if page, ok := m.Articles[lang]; ok {
			links = append(links, object{"type": "wikipedia", "url": object{"resource": articleURL(lang, page.Title)}})
		}
	}
	return links
}

func wikidataTerms(a artist) (object, map[string][]object, object) {
	labels := object{"zh": object{"language": "zh", "value": a.Name}}
	aliases := map[string][]object{}
	for _, alias := range a.Aliases {
		lang, _ := alias["locale"].(string)
		if lang != "zh" && lang != "en" {
			continue
		}
		aliases[lang] = append(aliases[lang], object{"language": lang, "value": alias["name"]})
		if alias["primary"] == true {
			labels[lang] = object{"language": lang, "value": alias["name"]}
		}
	}
	return labels, aliases, object{"zh": object{"language": "zh", "value": a.Note}}
}

func wikidataClaim(typ string, value any) []object {
	return []object{{"mainsnak": object{"datavalue": object{"type": typ, "value": value}}, "rank": "normal"}}
}

func (s *Server) wikidata(r *http.Request, empty bool) response {
	q := r.URL.Query()
	switch q.Get("action") {
	case "query":
		found := []object{}
		if id, match := strings.CutPrefix(q.Get("srsearch"), "haswbstatement:P436="); match && !empty && q.Get("list") == "search" {
			for _, g := range s.data.Groups {
				if g.ID == id && g.Media != nil {
					found = append(found, object{"ns": 0, "title": g.Media.QID})
				}
			}
		}
		prefix := "haswbstatement:P434="
		if id, ok := strings.CutPrefix(q.Get("srsearch"), prefix); ok && !empty && q.Get("list") == "search" {
			if m := s.data.artist(id).Media; m.QID != "" && !m.NoP434 {
				found = append(found, object{"ns": 0, "title": m.QID})
			}
		}
		return ok(object{"query": object{"search": found}})
	case "wbgetentities":
		qid := q.Get("ids")
		for _, g := range s.data.Groups {
			if empty || g.Media == nil || qid != g.Media.QID {
				continue
			}
			sites := object{}
			for lang, p := range g.Media.Articles {
				sites[lang+"wiki"] = object{"title": p.Title}
			}
			return ok(object{"entities": object{qid: object{"id": qid, "claims": object{"P436": wikidataClaim("string", g.ID)}, "sitelinks": sites}}})
		}
		for _, a := range s.data.Artists {
			m := a.Media
			if empty || m.QID == "" || m.QID != qid {
				continue
			}
			claims, sites := object{}, object{}
			if m.Commons != "" {
				claims["P18"] = wikidataClaim("string", m.Commons)
			}
			for lang, p := range m.Articles {
				sites[lang+"wiki"] = object{"site": lang + "wiki", "title": p.Title, "url": articleURL(lang, p.Title)}
			}
			if !m.NoP434 {
				claims["P434"] = wikidataClaim("string", a.ID)
			}
			instance := "Q215380"
			if a.Type == "Person" {
				instance = "Q5"
			}
			claims["P31"] = wikidataClaim("wikibase-entityid", object{"entity-type": "item", "id": instance})
			labels, aliases, descriptions := wikidataTerms(a)
			return ok(object{"entities": object{qid: object{"id": qid, "claims": claims, "sitelinks": sites, "labels": labels, "aliases": aliases, "descriptions": descriptions}}})
		}
		return ok(object{"entities": object{qid: object{"id": qid, "missing": ""}}})
	default:
		return missing()
	}
}

func mediaURL(r *http.Request, path string) string {
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	return scheme + "://" + r.Host + path
}

func (s *Server) commons(r *http.Request, empty bool) response {
	q := r.URL.Query()
	if q.Get("iiurlwidth") != "960" {
		return problem(400, "缩略图仅支持宽度 960")
	}
	title := q.Get("titles")
	pages := []object{}
	for _, a := range s.data.Artists {
		m := a.Media
		if empty || m.Commons == "" || title != "File:"+m.Commons {
			continue
		}
		thumb := mediaURL(r, "/commons/thumb/960/"+url.PathEscape(m.Commons))
		metadata := object{"Artist": object{"value": "<span>合成影像小组</span>"}, "LicenseShortName": object{"value": "CC BY 4.0"}, "LicenseUrl": object{"value": "https://creativecommons.org/licenses/by/4.0/"}}
		pages = append(pages, object{"pageid": 9001, "title": title, "imageinfo": []object{{"url": thumb, "thumburl": thumb, "descriptionurl": "https://commons.wikimedia.org/wiki/File:" + url.PathEscape(m.Commons), "mime": http.DetectContentType(s.data.covers[m.Image]), "extmetadata": metadata}}})
	}
	if len(pages) == 0 {
		pages = append(pages, object{"ns": 6, "title": title, "missing": true})
	}
	return ok(object{"query": object{"pages": pages}})
}

func (s *Server) commonsThumb(r *http.Request, empty bool) response {
	for _, a := range s.data.Artists {
		if !empty && a.Media.Commons == r.PathValue("image") {
			return response{status: 200, image: s.data.covers[a.Media.Image]}
		}
	}
	return missing()
}

func (s *Server) wikipedia(r *http.Request, empty bool) response {
	lang := r.PathValue("lang")
	title := strings.ReplaceAll(r.PathValue("title"), "_", " ")
	for _, g := range s.data.Groups {
		if empty || g.Media == nil {
			continue
		}
		if p, found := g.Media.Articles[lang]; found && p.Title == title {
			return ok(object{"type": "standard", "title": title, "extract": p.Intro, "lang": lang, "wikibase_item": g.Media.QID})
		}
	}
	for _, a := range s.data.Artists {
		p, okPage := a.Media.Articles[lang]
		if !empty && okPage && p.Title == title {
			return ok(object{"type": "standard", "title": title, "extract": p.Intro, "lang": lang, "wikibase_item": a.Media.QID, "content_urls": object{"desktop": object{"page": articleURL(lang, title)}}})
		}
	}
	return missing()
}

func (s *Server) fanart(r *http.Request, empty bool) response {
	if r.Header.Get("api-key") == "" {
		return problem(401, "缺少项目密钥")
	}
	a := s.data.artist(r.PathValue("id"))
	if empty || a.Media.FanartID == "" {
		return missing()
	}
	path := mediaURL(r, "/fanarttv/images/"+a.Media.FanartID+".png")
	return ok(object{"name": a.Name, "mbid_id": a.ID, "artistthumb": []object{
		{"id": a.Media.FanartID + "1", "url": path + "?version=1", "likes": "2"},
		{"id": a.Media.FanartID + "2", "url": path + "?version=2", "likes": "12"},
	}})
}

func (s *Server) fanartImage(r *http.Request, empty bool) response {
	for _, a := range s.data.Artists {
		if !empty && a.Media.FanartID != "" && a.Media.FanartID+".png" == r.PathValue("image") {
			return response{status: 200, image: s.data.covers[a.Media.Image]}
		}
	}
	return missing()
}

func (s *Server) audioDBAlbum(r *http.Request, empty bool) response {
	for _, g := range s.data.Groups {
		if !empty && g.Media != nil && g.ID == r.URL.Query().Get("i") {
			m := g.Media
			return ok(object{"album": []object{{"idAlbum": m.AudioDBID, "strMusicBrainzID": g.ID, "strDescriptionCN": m.BiographyCN, "strDescription": m.BiographyEN}}})
		}
	}
	return ok(object{"album": nil})
}

func (s *Server) audioDB(r *http.Request, empty bool) response {
	a := s.data.artist(r.URL.Query().Get("i"))
	m := a.Media
	if empty || m.AudioDBID == "" {
		return ok(object{"artists": nil})
	}
	return ok(object{"artists": []object{{"idArtist": m.AudioDBID, "strArtist": a.Name, "strMusicBrainzID": a.ID, "strArtistThumb": mediaURL(r, "/theaudiodb/images/"+m.AudioDBID+".png"), "strBiographyCN": m.BiographyCN, "strBiography": m.BiographyEN}}})
}

func (s *Server) audioDBImage(r *http.Request, empty bool) response {
	for _, a := range s.data.Artists {
		if !empty && a.Media.AudioDBID != "" && a.Media.AudioDBID+".png" == r.PathValue("image") {
			return response{status: 200, image: s.data.covers[a.Media.Image]}
		}
	}
	return missing()
}
