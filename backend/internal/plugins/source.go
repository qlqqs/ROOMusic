package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/qlqq/roomusic/backend/internal/sources"
)

func (p *Source) Declaration() sources.Declaration {
	d := sources.Declaration{ID: "plugin:" + p.Manifest.ID, Name: p.Manifest.Name, Capabilities: p.Capabilities}
	for i, u := range p.Manifest.Upstreams {
		v := time.Duration(u.MinIntervalMS) * time.Millisecond
		if i == 0 || v < d.MinInterval {
			d.MinInterval = v
		}
		d.Upstreams = append(d.Upstreams, u.BaseURL)
	}
	for _, k := range p.Manifest.Keys {
		d.Keys = append(d.Keys, k.Name)
		if k.Optional {
			d.OptionalKeys = append(d.OptionalKeys, k.Name)
		}
	}
	return d
}
func (p *Source) current() bool {
	i := p.store.index(p.Manifest.ID)
	return i >= 0 && p.store.installed[i] == p && p.Reason() == ""
}

func (p *Source) call(ctx context.Context, name string, input any, out any) error {
	return p.callDecoded(ctx, name, input, func(b []byte) bool { return strict(b, out) })
}

// callDecoded 调用插件函数。来源恢复与否看整次调用：有结果或明确没有匹配，并且真的向上游请求成功过才算。
// 上游返回 200、插件却要求稍后再试时不算，等待时间照常加长。
func (p *Source) callDecoded(ctx context.Context, name string, input any, decode func([]byte) bool) error {
	b, err := json.Marshal(input)
	if err != nil {
		return err
	}
	answered, err := p.invoke(ctx, name, b, decode)
	if answered {
		sources.QueueRecovered(ctx, "plugin:"+p.Manifest.ID, func(ctx context.Context) bool {
			answered, _ := p.invoke(ctx, name, b, func([]byte) bool { return true })
			return answered
		})
	}
	return err
}

// invoke 执行一次调用。answered 表示调用得出了结果，并且这次真的向上游请求成功过。
// 插件要求稍后再试或结果无效时，不留这次用到的上游响应，否则重试只会读到同一份内容；超时保留，重试接着用已经拿到的部分。
func (p *Source) invoke(ctx context.Context, name string, input []byte, decode func([]byte) bool) (answered bool, err error) {
	s := p.store
	s.mu.RLock()
	defer s.mu.RUnlock()
	if !p.current() {
		return false, sources.ErrNotFound
	}
	var loadErr error
	load := func(ctx context.Context) ([]byte, error) {
		if loadErr = sources.CheckPermit(ctx); loadErr != nil {
			return nil, loadErr
		}
		var wasm []byte
		wasm, loadErr = p.verified(ctx)
		return wasm, loadErr
	}
	tracked, outbound := sources.TrackOutbound(ctx)
	r, err := s.engine.Call(tracked, p.Manifest.ID, load, name, input, p.fetch)
	if errors.Is(loadErr, ErrInvalid) {
		return false, sources.ErrNotFound
	}
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return false, err
	}
	if loadErr != nil {
		return false, loadErr
	}
	if err == nil {
		// 只用缓存得出的结果说明不了上游现在怎样；没有声明上游的插件只看调用本身。
		answered = outbound.Answered() || len(p.Manifest.Upstreams) == 0
		switch r.Code {
		case 0:
			if decode(r.Output) {
				return answered, nil
			}
		case 1:
			if name == string(sources.FileIDLookup) {
				return answered, errNoFileIDMatch
			}
			return answered, sources.ErrNotFound
		case 2:
			outbound.Discard()
			return false, sources.ErrTryLater
		}
	}
	outbound.Discard()
	return false, p.invalid(ctx, name)
}

func (p *Source) invalid(ctx context.Context, name string) error {
	p.store.logger.WarnContext(ctx, "插件调用失败或返回值无效", "plugin", p.Manifest.ID, "function", name)
	return sources.ErrInvalidResponse
}

func (p *Source) Covers(ctx context.Context, t sources.CoverTarget) ([]sources.CoverImage, error) {
	var r struct {
		URL     string          `json:"url"`
		MIME    string          `json:"mime"`
		Title   json.RawMessage `json:"title"`
		Artist  json.RawMessage `json:"artist"`
		AlbumID json.RawMessage `json:"album_id"`
	}
	query := map[string]string{"kind": t.Kind, "mbid": t.ID, "title": t.Title, "artist": t.Artist}
	if t.AlbumID != "" {
		query["album_id"] = t.AlbumID
	}
	err := p.call(ctx, "cover_art", query, &r)
	if err != nil {
		return nil, err
	}
	if _, _, _, err := p.imageEndpoint(r.URL); err != nil || len(r.MIME) > 128 {
		return nil, p.invalid(ctx, "cover_art")
	}
	image := sources.CoverImage{PluginVersion: p.Manifest.Version, ID: sources.ImageURLID(r.URL), URL: r.URL, Front: true}
	if r.Title != nil || r.Artist != nil || r.AlbumID != nil {
		d := trackDecoder{source: p}
		image.Echo = &sources.CoverEcho{Title: d.optionalName(r.Title), Artist: d.optionalName(r.Artist), AlbumID: d.echoID(r.AlbumID)}
		if d.invalid {
			return nil, p.invalid(ctx, "cover_art")
		}
	}
	return []sources.CoverImage{image}, nil
}

func (p *Source) FrontCover(ctx context.Context, t sources.CoverTarget) (sources.CoverFile, error) {
	images, err := p.Covers(ctx, t)
	if err != nil {
		return sources.CoverFile{}, err
	}
	b, err := p.DownloadImage(ctx, images[0].URL)
	return sources.CoverFile{Image: images[0], Data: b}, err
}

func validExternalID(v string) bool {
	return utf8.RuneCountInString(v) <= maxExternalIDRunes && validLabel(v)
}

func (p *Source) LyricsFor(ctx context.Context, q sources.LyricsQuery) (sources.Lyrics, error) {
	var r struct {
		Kind            string          `json:"kind"`
		Text            string          `json:"text"`
		SourceURL       string          `json:"source_url"`
		ID              string          `json:"external_id"`
		Title           json.RawMessage `json:"title"`
		Artist          json.RawMessage `json:"artist"`
		DurationSeconds json.RawMessage `json:"duration_seconds"`
		TrackID         json.RawMessage `json:"track_id"`
	}
	query := map[string]any{"artist": q.Artist, "album": q.Album, "title": q.Title, "duration_seconds": q.DurationSeconds}
	if q.TrackID != "" {
		query["track_id"] = q.TrackID
	}
	if q.LyricsID != "" {
		query["lyrics_id"] = q.LyricsID
	}
	err := p.call(ctx, "lyrics", query, &r)
	if err != nil {
		return sources.Lyrics{}, err
	}
	if _, ok := webURL(r.SourceURL); !ok || !validExternalID(r.ID) || len(r.Text) > 65536 || strings.TrimSpace(r.Text) == "" || strings.ContainsRune(r.Text, 0) || strings.Count(r.Text, "\n") >= 2000 {
		return sources.Lyrics{}, p.invalid(ctx, "lyrics")
	}
	l := sources.Lyrics{ID: r.ID, PluginVersion: p.Manifest.Version, Unverified: true}
	if r.Title != nil || r.Artist != nil || r.DurationSeconds != nil || r.TrackID != nil {
		d := trackDecoder{source: p}
		l.Echo = &sources.LyricsEcho{
			Title: d.optionalName(r.Title), Artist: d.optionalName(r.Artist), TrackID: d.echoID(r.TrackID),
			DurationSeconds: trackValue[*float64](&d, r.DurationSeconds),
		}
		l.Title, l.Artist, l.Unverified = l.Echo.Title, l.Echo.Artist, false
		if l.Echo.DurationSeconds != nil {
			l.DurationSeconds = *l.Echo.DurationSeconds
		}
		if d.invalid || l.Echo.DurationSeconds != nil && *l.Echo.DurationSeconds < 0 {
			return sources.Lyrics{}, p.invalid(ctx, "lyrics")
		}
	}
	switch r.Kind {
	case "synced":
		l.Synced = r.Text
	case "plain":
		l.Plain = r.Text
	default:
		return sources.Lyrics{}, p.invalid(ctx, "lyrics")
	}
	return l, nil
}

func (d *trackDecoder) optionalName(raw json.RawMessage) string {
	if raw == nil {
		return ""
	}
	return d.name(raw)
}

func (d *trackDecoder) echoID(raw json.RawMessage) string {
	id := d.text(raw)
	if raw != nil && !validExternalID(id) {
		d.fail(d.path)
	}
	return id
}

func (p *Source) SearchLyrics(context.Context, sources.LyricsQuery) ([]sources.Lyrics, error) {
	return nil, sources.ErrNotFound
}

type credit struct {
	SourceURL  string `json:"source_url"`
	ID         string `json:"external_id"`
	License    string `json:"license,omitempty"`
	LicenseURL string `json:"license_url,omitempty"`
}

func (p *Source) credit(c credit) (sources.Attribution, bool) {
	_, ok := webURL(c.SourceURL)
	if !validExternalID(c.ID) || !ok || len(c.License) > 512 {
		return sources.Attribution{}, false
	}
	if c.LicenseURL != "" {
		if _, ok = webURL(c.LicenseURL); !ok {
			return sources.Attribution{}, false
		}
	}
	return sources.Attribution{Source: "plugin:" + p.Manifest.ID, SourceURL: c.SourceURL, License: sources.PlainText(c.License), LicenseURL: c.LicenseURL}, true
}

func (p *Source) ArtistImage(ctx context.Context, l sources.ArtistLinks) (sources.ArtistImage, error) {
	var r struct {
		credit
		URL    string `json:"url"`
		Author string `json:"author,omitempty"`
	}
	err := p.call(ctx, "artist_image", map[string]string{"mbid": l.MBID, "name": l.Name, "wikidata": l.WikidataID}, &r)
	if err != nil {
		return sources.ArtistImage{}, err
	}
	c, ok := p.credit(r.credit)
	if !ok || len(r.Author) > 512 {
		return sources.ArtistImage{}, p.invalid(ctx, "artist_image")
	}
	c.Author = sources.PlainText(r.Author)
	b, err := p.DownloadImage(ctx, r.URL)
	if err != nil {
		return sources.ArtistImage{}, err
	}
	return sources.ArtistImage{ID: r.ID, Attribution: c, Data: b}, nil
}

func (p *Source) ArtistBio(ctx context.Context, l sources.ArtistLinks, lang string) (sources.ArtistBio, error) {
	var r struct {
		credit
		Text string `json:"text"`
		Lang string `json:"lang"`
	}
	err := p.call(ctx, "artist_bio", map[string]string{"mbid": l.MBID, "name": l.Name, "lang": lang}, &r)
	if err != nil {
		return sources.ArtistBio{}, err
	}
	c, ok := p.credit(r.credit)
	txt := sources.BioText(r.Text)
	if !ok || txt == "" || r.Lang != lang || strings.ContainsRune(txt, 0) {
		return sources.ArtistBio{}, p.invalid(ctx, "artist_bio")
	}
	return sources.ArtistBio{Attribution: c, ID: r.ID, Text: txt, Lang: lang}, nil
}

func (p *Source) ReleaseDescription(ctx context.Context, l sources.ReleaseLinks, lang string) (sources.ReleaseDescription, error) {
	var r struct {
		credit
		Text   string `json:"text"`
		Lang   string `json:"lang"`
		Title  string `json:"title"`
		Artist string `json:"artist"`
	}
	var album sources.PluginAlbum
	if l.Plugin != nil {
		album = *l.Plugin
	}
	const name = string(sources.ReleaseDescriptionLookup)
	err := p.call(ctx, name, map[string]string{
		"release_group_mbid": l.ReleaseGroupMBID, "release_mbid": l.ReleaseMBID, "album_id": album.AlbumID,
		"title": album.Title, "artist": album.Artist, "lang": lang,
	}, &r)
	if err != nil {
		return sources.ReleaseDescription{}, err
	}
	// 清理 HTML 或截取首段会丢掉原文中的 NUL。
	if r.Lang != lang || strings.ContainsRune(r.Text, 0) || strings.ContainsRune(r.License, 0) ||
		strings.ContainsRune(r.Title, 0) || strings.ContainsRune(r.Artist, 0) {
		return sources.ReleaseDescription{}, p.invalid(ctx, name)
	}
	if l.ReleaseGroupMBID == "" && (album.SameText == nil || !album.SameText(album.Title, r.Title) || !album.SameText(album.Artist, r.Artist)) {
		return sources.ReleaseDescription{}, p.invalid(ctx, name)
	}
	c, ok := p.credit(r.credit)
	txt := sources.BioText(r.Text)
	if !ok || txt == "" {
		return sources.ReleaseDescription{}, p.invalid(ctx, name)
	}
	return sources.ReleaseDescription{Attribution: c, ID: r.ID, Text: txt, Lang: lang}, nil
}
