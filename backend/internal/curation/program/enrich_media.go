package program

import (
	"context"
	"crypto/sha256"
	"errors"
	"math"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/metadata"
	"github.com/qlqq/roomusic/backend/internal/catalog/textnorm"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/sources"
	"golang.org/x/text/cases"
)

func artworkGap(e catalog.CurationEvidence) bool {
	linked := len(e.PluginAlbums) > 0 || e.CandidateKind != "loose_unknown" && (e.ExternalID != "" || e.ReleaseGroupMatchID != "")
	return linked && !e.LocalArtwork && (!e.ExternalArtwork || !e.ArtworkFile)
}

func mediaMiss(err error) bool {
	return errors.Is(err, sources.ErrNotFound) || errors.Is(err, sources.ErrInvalidQuery)
}

func (w *Worker) applyArtwork(ctx context.Context, u *unit, e catalog.CurationEvidence) (string, error) {
	if !artworkGap(e) {
		return "no_match", nil
	}
	var snapshots []string
	for _, a := range e.PluginAlbums {
		if a.CoverURL != "" {
			snapshots = append(snapshots, a.Source)
		}
	}
	return w.mediaFallback(ctx, u, sources.CoverArt, snapshots, func(provider string, preferred bool) (string, error) {
		if preferred {
			return w.snapshotArtwork(ctx, u, e, provider)
		}
		return w.artworkFrom(ctx, u, e, provider)
	})
}

func (w *Worker) artworkFrom(ctx context.Context, u *unit, e catalog.CurationEvidence, provider string) (string, error) {
	finder, ok := w.sources.CoverFinder(provider)
	if !ok {
		return "", operations.Conflict("source_disabled", i18n.T("封面源不可用", "The artwork source is unavailable"))
	}
	var targets []sources.CoverTarget
	for _, a := range e.PluginAlbums {
		if a.Source == provider {
			targets = append(targets, sources.CoverTarget{Kind: "release", AlbumID: a.AlbumID})
			break
		}
	}
	if e.ExternalID != "" {
		targets = append(targets, sources.CoverTarget{Kind: "release", ID: e.ExternalID})
	}
	if e.ExternalGroupID != "" {
		targets = append(targets, sources.CoverTarget{Kind: "release_group", ID: e.ExternalGroupID})
	}
	if len(targets) == 0 && len(e.PluginAlbums) > 0 && provider != "coverartarchive" {
		targets = append(targets, sources.CoverTarget{Kind: "release"})
	}
	for _, target := range targets {
		if provider != "coverartarchive" {
			target.Title = e.Authenticity["title"].SearchValue(e.Title)
			target.Artist = e.SelectedArtistAuth().SearchValue(albumArtist(e))
		}
		images, err := finder.Covers(ctx, target)
		if mediaMiss(err) {
			continue
		}
		if err != nil {
			return "", err
		}
		image := sources.FrontImage(images)
		if image.ID == "" || !coverEchoMatches(target, image.Echo) {
			continue
		}
		suppressed, err := curation.ExternalIdentitySuppressed(ctx, w.db, "release", e.ID, "artwork", provider, image.ID)
		if err != nil {
			return "", err
		}
		if suppressed {
			return "done", nil
		}
		file := sources.CoverFile{Image: image}
		if strings.HasPrefix(provider, "plugin:") {
			file.Data, err = w.sources.PluginImage(ctx, provider, image.URL)
		} else {
			file, err = finder.FrontCover(ctx, target)
		}
		if mediaMiss(err) {
			continue
		}
		if err != nil {
			return "", err
		}
		externalID := file.Image.ID
		if externalID == "" {
			externalID = image.ID
		}
		basis := i18n.Tf("Cover Art Archive 主封面 %s", "Cover Art Archive front cover %s", externalID)
		if provider != "coverartarchive" {
			basis = i18n.Tf("%s 主封面 %s", "%s front cover %s", provider, externalID)
		}
		request := curation.ArtworkRequest{ReleaseID: e.ID, Data: file.Data, ExternalID: externalID,
			Source: curation.Source{Kind: "source", Provider: provider, BasisText: basis}}
		if strings.HasPrefix(provider, "plugin:") && image.Echo == nil {
			request.UnverifiedPluginVersion = &image.PluginVersion
		}
		return w.writeArtwork(ctx, u, e, request)
	}
	return "no_match", nil
}

func (w *Worker) writeArtwork(ctx context.Context, u *unit, e catalog.CurationEvidence, request curation.ArtworkRequest) (string, error) {
	write := func(batch, key string) error {
		request.BatchID, request.Key = batch, key
		_, err := w.writer.ApplyArtwork(ctx, request)
		return err
	}
	for attempt := range 2 {
		if attempt == 1 {
			u.generation++
		}
		if err := u.write(ctx, "artwork", write); err != nil {
			return "", err
		}
		// 同键回放只返回原操作，仍需确认当前封面行指向的文件存在。
		entries, err := w.writer.LoadCurationEvidence(ctx, []string{e.ID})
		if err != nil {
			return "", err
		}
		fresh, visible := entries[e.ID]
		if !visible {
			return "", errReleaseChanged
		}
		if !fresh.ExternalArtwork || !artworkGap(fresh) {
			return "done", nil
		}
		fresh = subjectEvidence(u.subject, fresh, u.releaseState)
		if ArtworkDigest(afterMedia(e, fresh, u.subject, e.ID)) != ArtworkDigest(fresh) {
			return "", errReleaseChanged
		}
	}
	return "try_later", nil
}

// LyricsRuleVersion 是歌词查询与结果判定的规则版本。
const LyricsRuleVersion int16 = 102

func mediaRuleVersion(subject string) int16 {
	if subject == "lyrics" {
		return LyricsRuleVersion
	}
	return resourceRuleVersion
}

var lyricsVersionPart = regexp.MustCompile(`\([^()]*\)|（[^（）]*）|\[[^\[\]]*\]|［[^［］]*］|【[^【】]*】|\s+-\s+.+$|～[^～]+～$|-.+-$`)
var instrumentalMarker = regexp.MustCompile(`(?i)(?:^|[^\pL\pN])(?:instrumental|inst\.?|off[\s-]?vocal|karaoke|backing\s+track)(?:$|[^\pL\pN])|伴奏|纯音乐|純音樂|カラオケ|オフ[・]?ボーカル|インスト|卡拉ok`)

func instrumentalTitle(title string) bool {
	for _, part := range lyricsVersionPart.FindAllString(strings.TrimSpace(title), -1) {
		if instrumentalMarker.MatchString(part) {
			return true
		}
	}
	return false
}

func lyricsWithdrawal(t catalog.CurationTrack) bool {
	return t.ExternalLyrics && instrumentalTitle(t.ForLyrics().EffectiveTitle)
}

func lyricsGap(t catalog.CurationTrack) bool {
	t = t.ForLyrics()
	return !t.LocalLyrics && !t.ExternalLyrics && !instrumentalTitle(t.EffectiveTitle) && (len(t.PluginLyrics) > 0 || looseKey(t.EffectiveTitleAuth.SearchValue(t.EffectiveTitle)) != "" && !lyricsArtistPlaceholder(t) && looseKey(t.EffectiveArtist) != "" && t.DurationSeconds > 0)
}

func lyricsArtistPlaceholder(t catalog.CurationTrack) bool {
	return t.EffectiveArtistAuth == metadata.Placeholder
}

var artistSeparator = regexp.MustCompile(`\b(?:feat|ft)\.|[&/、,;×]`)
var lyricsArtistAlias = regexp.MustCompile(`^([^()（）]+)(?:\(([^()（）]+)\)|（([^()（）]+)）)$`)
var lyricsDatedRemaster = regexp.MustCompile(`(?i)(?:\s*[（(\[]\s*remaster(?:ed)?\s+[0-9]{4}\s*[)）\]]|\s+(?:[-–—]\s*)?remaster(?:ed)?\s+[0-9]{4})\s*$`)

func lyricsArtistNames(name string) []string {
	parts := lyricsArtistAlias.FindStringSubmatch(strings.TrimSpace(name))
	if parts == nil {
		return nil
	}
	outer, inner := strings.TrimSpace(parts[1]), strings.TrimSpace(parts[2]+parts[3])
	if outer == "" || inner == "" {
		return nil
	}
	return []string{outer, inner}
}

func primaryArtistKey(name string) string {
	key := textnorm.Text(name)
	if sep := artistSeparator.FindStringIndex(key); sep != nil {
		key = key[:sep[0]]
	}
	return textnorm.Loose(key)
}

func lyricsArtistMatches(local, external string) bool {
	if sameText(local, external) {
		return true
	}
	first := primaryArtistKey(local)
	if first != "" && first == primaryArtistKey(external) {
		return true
	}
	return slices.ContainsFunc(lyricsArtistNames(local), func(name string) bool { return sameText(name, external) })
}

type lyricsChoice struct {
	id, text          string
	hash              [sha256.Size]byte
	synced            bool
	unverifiedVersion *string
}

func usableLyrics(body string) (string, catalog.Lyrics, bool) {
	body, ok := metadata.NormalizeLyrics(body)
	if !ok {
		return "", catalog.Lyrics{}, false
	}
	parsed, ok := catalog.ParseLyrics(body)
	return body, parsed, ok
}

func lyricsBodyHash(lyrics catalog.Lyrics) [sha256.Size]byte {
	lines := make([]string, 0, len(lyrics.Lines))
	for _, line := range lyrics.Lines {
		lines = append(lines, line.Text)
	}
	body := strings.Map(func(r rune) rune {
		if unicode.IsPunct(r) {
			return -1
		}
		return r
	}, strings.Join(lines, " "))
	return sha256.Sum256([]byte(cases.Fold().String(strings.Join(strings.Fields(body), " "))))
}

func candidateLyrics(t catalog.CurationTrack, item sources.Lyrics) (lyricsChoice, bool) {
	return checkedLyrics(t, item, "")
}

func checkedLyrics(t catalog.CurationTrack, item sources.Lyrics, trackID string) (lyricsChoice, bool) {
	exact := trackID != "" && item.Echo != nil && item.Echo.TrackID == trackID
	if trackID != "" && item.Echo != nil && item.Echo.TrackID != "" && !exact {
		return lyricsChoice{}, false
	}
	if item.Instrumental || item.ID == "" || !exact && !item.Unverified && (!(item.DurationSeconds > 0 && math.Abs(float64(t.DurationSeconds)-item.DurationSeconds) <= 2) ||
		!sameText(t.EffectiveTitle, item.Title) || !lyricsArtistMatches(t.EffectiveArtist, item.Artist)) {
		return lyricsChoice{}, false
	}
	plain, plainBody, hasPlain := usableLyrics(item.Plain)
	synced, syncedBody, hasSyncedField := usableLyrics(item.Synced)
	if !hasPlain && !hasSyncedField {
		return lyricsChoice{}, false
	}
	// 同一份原词可能同时有纯文本记录和附带时间轴的记录。
	content, text := plainBody, plain
	if !hasPlain {
		content = syncedBody
	}
	hasTimestamps := syncedBody.Kind == catalog.LyricsKindSynced
	if hasTimestamps || !hasPlain {
		text = synced
	}
	choice := lyricsChoice{id: item.ID, text: text, hash: lyricsBodyHash(content), synced: hasTimestamps}
	if item.Unverified {
		choice.unverifiedVersion = &item.PluginVersion
	}
	return choice, true
}

func chooseLyrics(t catalog.CurationTrack, items []sources.Lyrics) (lyricsChoice, string) {
	var chosen lyricsChoice
	for _, item := range items {
		candidate, ok := candidateLyrics(t, item)
		if !ok {
			continue
		}
		if chosen.id != "" && chosen.hash != candidate.hash {
			return lyricsChoice{}, "uncertain"
		}
		if chosen.id == "" || (candidate.synced && !chosen.synced) {
			chosen = candidate
		}
	}
	if chosen.id == "" {
		return lyricsChoice{}, "no_match"
	}
	return chosen, "done"
}

func (w *Worker) applyLyrics(ctx context.Context, u *unit, e catalog.CurationEvidence, t catalog.CurationTrack) (string, error) {
	var exact []string
	for _, ref := range t.PluginLyrics {
		if !slices.Contains(exact, ref.Source) {
			exact = append(exact, ref.Source)
		}
	}
	return w.mediaFallback(ctx, u, sources.LyricsLookup, exact, func(provider string, preferred bool) (string, error) {
		return w.lyricsFrom(ctx, u, e, t, provider, preferred)
	})
}

func lyricsSimplifiedName(name string) string {
	var converted strings.Builder
	for _, r := range name {
		if unicode.Is(unicode.Han, r) {
			converted.WriteString(textnorm.Text(string(r)))
		} else {
			converted.WriteRune(r)
		}
	}
	return converted.String()
}

func lyricsQueries(query sources.LyricsQuery) []sources.LyricsQuery {
	queries := []sources.LyricsQuery{query}
	add := func(q sources.LyricsQuery) {
		if !slices.Contains(queries, q) {
			queries = append(queries, q)
		}
	}
	addNames := func(q sources.LyricsQuery) {
		add(q)
		add(sources.LyricsQuery{Title: q.Title, Artist: q.Artist})
	}
	album := editionSuffix.ReplaceAllString(query.Album, "")
	album = strings.TrimSpace(lyricsDatedRemaster.ReplaceAllString(album, ""))
	if album != "" && album != query.Album {
		query.Album = album
		add(query)
	}
	original := query
	converted := query
	converted.Title, converted.Artist = lyricsSimplifiedName(query.Title), lyricsSimplifiedName(query.Artist)
	if converted != original {
		addNames(converted)
	}
	for _, name := range lyricsArtistNames(original.Artist) {
		query = original
		query.Artist = name
		addNames(query)
		query.Title, query.Artist = converted.Title, lyricsSimplifiedName(name)
		addNames(query)
	}
	add(sources.LyricsQuery{Title: original.Title, Artist: original.Artist})
	return queries
}

func lookupLyrics(ctx context.Context, finder sources.LyricsFinder, e catalog.CurationEvidence, t catalog.CurationTrack) (lyricsChoice, string, error) {
	t = t.ForLyrics()
	if instrumentalTitle(t.EffectiveTitle) {
		return lyricsChoice{}, "no_match", nil
	}
	query := sources.LyricsQuery{Title: t.EffectiveTitle, Artist: t.EffectiveArtist, DurationSeconds: t.DurationSeconds}
	if !e.TitlePlaceholder {
		query.Album = e.Title
	}
	for _, q := range lyricsQueries(query) {
		if q.DurationSeconds > 0 {
			item, err := finder.LyricsFor(ctx, q)
			if mediaMiss(err) {
				continue
			}
			if err != nil {
				return lyricsChoice{}, "", err
			}
			if choice, accepted := candidateLyrics(t, item); accepted {
				return choice, "done", nil
			}
			continue
		}
		items, err := finder.SearchLyrics(ctx, q)
		if mediaMiss(err) {
			continue
		}
		if err != nil {
			return lyricsChoice{}, "", err
		}
		if choice, status := chooseLyrics(t, items); status != "no_match" {
			return choice, status, nil
		}
	}
	return lyricsChoice{}, "no_match", nil
}

func (w *Worker) lyricsFrom(ctx context.Context, u *unit, e catalog.CurationEvidence, t catalog.CurationTrack, provider string, preferred bool) (string, error) {
	finder, ok := w.sources.LyricsFinder(provider)
	if !ok {
		return "", operations.Conflict("source_disabled", i18n.T("歌词源不可用", "The lyrics source is unavailable"))
	}
	var choice lyricsChoice
	var status string
	var err error
	if preferred {
		choice, status, err = lookupPluginLyrics(ctx, finder, e, t, provider)
	} else {
		named := t
		named.PluginLyrics = nil
		if !lyricsGap(named) {
			return "no_match", nil
		}
		choice, status, err = lookupLyrics(ctx, finder, e, t)
	}
	if err != nil || status != "done" {
		return status, err
	}
	if hasMarker(e.Suppressions, "track", t.ID, "lyrics", choice.text) ||
		hasMarker(e.Suppressions, "track", t.ID, "lyrics_source", provider+"\x00"+choice.id) {
		return "done", nil
	}
	basis := i18n.Tf("LRCLIB 记录 %s，标题、艺人和时长核对相合", "LRCLIB entry %s, matched by title, artist, and duration", choice.id)
	if provider != "lrclib" {
		basis = summaryBasis(i18n.Tf("%s 歌词 %s", "%s lyrics %s", provider, choice.id))
	}
	request := curation.LyricsRequest{UnverifiedPluginVersion: choice.unverifiedVersion, TrackID: t.ID, Text: choice.text, ExternalID: choice.id,
		Source: curation.Source{Kind: "source", Provider: provider, BasisText: basis}}
	err = u.write(ctx, "lyrics", func(batch, key string) error {
		request.BatchID, request.Key = batch, key
		_, err := w.writer.ApplyLyrics(ctx, request)
		return err
	})
	return "done", err
}

func (w *Worker) mediaFallback(ctx context.Context, u *unit, cap sources.Capability, preferred []string, run func(string, bool) (string, error)) (string, error) {
	ids, err := w.sources.Order(ctx, cap)
	if err != nil {
		return "", err
	}
	var failures mediaFailures
	last := ""
	// 编号和快照先取，同一阶段按该能力的来源先后询问。
	var first []string
	for _, id := range ids {
		if slices.Contains(preferred, id) {
			first = append(first, id)
		}
	}
	for _, id := range preferred {
		if !slices.Contains(first, id) && cap == sources.CoverArt {
			first = append(first, id)
		}
	}
	steps := slices.Concat(first, ids)
	for i, id := range steps {
		u.provider = id
		status, err := run(id, i < len(first))
		if err == nil {
			last = id
			if status != "no_match" {
				return status, nil
			}
			continue
		}
		if failureCode(err) == "source_disabled" || errors.Is(err, sources.ErrInvalidKey) {
			if markErr := u.skipped(ctx, id, u.subject); markErr != nil {
				return "", markErr
			}
		}
		if len(steps) == 1 {
			return status, err
		}
		if abort := failures.record(ctx, id, 1, err); abort != nil {
			return "", abort
		}
	}
	if last != "" {
		u.provider = last
	}
	if retry := failures.retryAbove(0); retry != nil {
		return "", retry
	}
	if last == "" {
		return "", operations.Conflict("source_disabled", i18n.T("没有启用的资料源", "No information sources are enabled"))
	}
	return "no_match", nil
}
