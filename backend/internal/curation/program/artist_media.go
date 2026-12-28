package program

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/sources"
)

// 记录仍有机会补齐或升级当前资料的来源。其它来源照常回退。
type mediaFailure struct {
	rank int
	err  error
}

type mediaFailures []mediaFailure

// record 记下一个来源没给出结果，调用方继续问下一个。来源不可用时当场核对是谁的问题，
// 坏响应和不能用的图片只影响本项；返回的错误不能归到某个来源，由调用方中止本项。
func (f *mediaFailures) record(ctx context.Context, source string, rank int, err error) error {
	var pause *sources.QueuePause
	switch {
	case err == nil, mediaMiss(err), failureCode(err) == "source_disabled", errors.Is(err, sources.ErrInvalidKey):
		return nil
	case queueHandles(ctx, err):
		return err
	case errors.As(sourceFailure(ctx, source, err), &pause):
		a := currentAttempt(ctx)
		fault, err := a.worker.itemAtFault(ctx, pause, a.ownFault)
		if err != nil {
			return err
		}
		if fault {
			*f = append(*f, mediaFailure{rank, &providerFailure{source, errRequestFailed}})
		} else {
			*f = append(*f, mediaFailure{rank, pause})
		}
		return nil
	case itemFailureReason(err) != "internal_error":
		*f = append(*f, mediaFailure{rank, &providerFailure{source, err}})
		return nil
	default:
		return &providerFailure{source, err}
	}
}

// 有几个独立来源可以重试时，由最早恢复的那个唤醒队列；只有本项自己的失败时才按本项退避。
func earlierRetry(first, next error) error {
	if first == nil {
		return next
	}
	var a, b *sources.QueuePause
	if errors.As(next, &b) && (!errors.As(first, &a) || b.RetryAt.Before(a.RetryAt)) {
		return next
	}
	return first
}

func (f mediaFailures) retryAbove(rank int) error {
	var retry error
	for _, failure := range f {
		if failure.rank > rank {
			retry = earlierRetry(retry, failure.err)
		}
	}
	return retry
}

func (w *Worker) artistLinks(ctx context.Context, e artistEvidence, p artistProviders, failures *mediaFailures) ([]sources.ArtistLinks, error) {
	if e.NoLink {
		return []sources.ArtistLinks{{Name: e.Name}}, nil
	}
	var links []sources.ArtistLinks
	needLinks := e.ImageRank < catalog.ArtistMediaLicensedRank && p.active["commons"] || e.BioRank.lowest() < catalog.ArtistMediaLicensedRank && p.active["wikipedia"]
	for _, mbid := range e.MBIDs {
		links = append(links, sources.ArtistLinks{MBID: mbid})
	}
	for _, id := range e.WikidataIDs {
		links = append(links, sources.ArtistLinks{WikidataID: id})
	}
	for i, entry := range links {
		// 已指定 Q 号时，Commons 与维基百科以该条目为依据；其他来源仍可使用 MBID。
		if needLinks && (entry.MBID == "" || len(e.WikidataIDs) == 0) {
			for _, id := range []string{"musicbrainz", "wikidata"} {
				finder, ok := w.sources.ArtistLinkFinder(id)
				if !ok || !p.active[id] || (id == "musicbrainz" && entry.MBID == "") {
					continue
				}
				found, err := finder.ArtistLinks(ctx, entry)
				if err == nil {
					entry = found
				} else if err := failures.record(ctx, id, 1, err); err != nil {
					return nil, err
				}
			}
		}
		entry.Name = e.Name
		links[i] = entry
	}
	return links, nil
}

func mediaBasis(link sources.ArtistLinks) (curation.ArtistMediaLink, string) {
	if link.MBID != "" {
		return curation.ArtistMediaLink{Source: "musicbrainz", ExternalID: link.MBID}, ""
	}
	if link.WikidataID != "" {
		return curation.ArtistMediaLink{Source: "wikidata", ExternalID: link.WikidataID}, ""
	}
	return curation.ArtistMediaLink{}, link.Name
}

func (e artistEvidence) suppressed(kind, provider, externalID string) bool {
	hash := sha256.Sum256([]byte(provider + "\x00" + externalID))
	return slices.Contains(e.Markers, fmt.Sprintf("%s:%x", kind, hash))
}

func (u *unit) writeArtist(ctx context.Context, provider, step string, apply func(string, string) (curation.ExternalApplied, error)) (bool, error) {
	if err := u.w.sources.Check(ctx, provider); err != nil {
		return false, err
	}
	var result curation.ExternalApplied
	err := u.writeInBatch(ctx, step, func(batch, key string) error {
		var err error
		result, err = apply(batch, key)
		return err
	})
	if failureCode(err) == "evidence_changed" {
		return false, errReleaseChanged
	}
	if err != nil {
		return false, err
	}
	return mediaHit(result), nil
}

func mediaHit(result curation.ExternalApplied) bool {
	return result.OperationID != "" || result.Skipped == "occupied"
}

func (w *Worker) artistImage(ctx context.Context, u *unit, e artistEvidence, p artistProviders, links []sources.ArtistLinks, failures *mediaFailures) (int, error) {
	for _, id := range p.imageOrder {
		f, ok := w.sources.ArtistImageFinder(id)
		if !ok || !p.active[id] || catalog.MediaRank(id) <= e.ImageRank {
			continue
		}
		for _, link := range links {
			if (id == "commons" && link.CommonsFile == "") || ((id == "fanarttv" || id == "theaudiodb") && link.MBID == "") {
				continue
			}
			img, err := f.ArtistImage(ctx, link)
			if err == nil && img.ID != "" && !e.suppressed("artist_image", id, img.ID) {
				basis, name := mediaBasis(link)
				var filled bool
				filled, err = u.writeArtist(ctx, id, mediaStep("image", id, "", img.ID), func(batch, key string) (curation.ExternalApplied, error) {
					return w.writer.ApplyArtistImage(ctx, curation.ArtistImageRequest{ArtistID: e.ID, Link: basis, Name: name, Image: img, BatchID: batch, Key: key})
				})
				if filled {
					return catalog.MediaRank(id), nil
				}
			}
			if err := failures.record(ctx, id, catalog.MediaRank(id), err); err != nil {
				return 0, err
			}
		}
	}
	return e.ImageRank, nil
}

type descriptionRanks map[string]int

func (r descriptionRanks) lowest() int  { return min(r["zh"], r["en"]) }
func (r descriptionRanks) highest() int { return max(r["zh"], r["en"]) }

type descriptionFailures map[string]*mediaFailures

func newDescriptionFailures() descriptionFailures {
	return descriptionFailures{"zh": {}, "en": {}}
}

func (f descriptionFailures) retry(r descriptionRanks) error {
	return earlierRetry(f["zh"].retryAbove(r["zh"]), f["en"].retryAbove(r["en"]))
}

func mediaStep(kind, provider, lang, id string) string {
	if lang != "" {
		return kind + "/" + provider + "/" + lang + "/" + id
	}
	return kind + "/" + provider + "/" + id
}

type descriptionQuery struct{ source, lang string }

func descriptionQueries(order []string, defaultOrder bool) []descriptionQuery {
	queries := make([]descriptionQuery, 0, 2*len(order))
	if defaultOrder {
		// 默认先后沿用内置组、插件组各自先中文后英文的查找方式。
		split := slices.IndexFunc(order, func(id string) bool { return strings.HasPrefix(id, "plugin:") })
		if split < 0 {
			split = len(order)
		}
		for _, group := range [][]string{order[:split], order[split:]} {
			for _, lang := range []string{"zh", "en"} {
				for _, id := range group {
					queries = append(queries, descriptionQuery{id, lang})
				}
			}
		}
		return queries
	}
	for _, id := range order {
		queries = append(queries, descriptionQuery{id, "zh"}, descriptionQuery{id, "en"})
	}
	return queries
}

func (w *Worker) artistBio(ctx context.Context, u *unit, e artistEvidence, p artistProviders, links []sources.ArtistLinks, failures descriptionFailures) (descriptionRanks, error) {
	ranks := maps.Clone(e.BioRank)
	matched := make(map[string]bool, 2)
	for _, query := range descriptionQueries(p.bioOrder, p.defaultBio) {
		id, lang := query.source, query.lang
		if matched[lang] || !p.active[id] || catalog.MediaRank(id) <= ranks[lang] {
			continue
		}
		f, ok := w.sources.ArtistBioFinder(id)
		if !ok {
			continue
		}
		for _, link := range links {
			if (id == "wikipedia" && (lang == "zh" && link.WikipediaZH == "" || lang == "en" && link.WikipediaEN == "")) || (id == "theaudiodb" && link.MBID == "") {
				continue
			}
			bio, err := f.ArtistBio(ctx, link, lang)
			if err == nil && bio.ID != "" && !e.suppressed("artist_bio", id, bio.ID) {
				basis, name := mediaBasis(link)
				var filled bool
				filled, err = u.writeArtist(ctx, id, mediaStep("bio", id, lang, bio.ID), func(batch, key string) (curation.ExternalApplied, error) {
					return w.writer.ApplyArtistBio(ctx, curation.ArtistBioRequest{ArtistID: e.ID, Link: basis, Name: name, Bio: bio, BatchID: batch, Key: key})
				})
				if filled {
					matched[lang] = true
					ranks[lang] = catalog.MediaRank(id)
					break
				}
			}
			if err := failures[lang].record(ctx, id, catalog.MediaRank(id), err); err != nil {
				return nil, err
			}
		}
	}
	return ranks, nil
}

func (w *Worker) enrichArtist(ctx context.Context, u *unit, e *artistEvidence, p artistProviders) error {
	var nameFailures, linkFailures, imageFailures mediaFailures
	if e.needsPrimaryName(p) {
		source := e.MissingPrimaryName.Source
		if err := nameFailures.record(ctx, source, 1, w.fillArtistPrimaryName(ctx, e.ID, *e.MissingPrimaryName)); err != nil {
			return err
		}
	}
	bioFailures := newDescriptionFailures()
	links, err := w.artistLinks(ctx, *e, p, &linkFailures)
	if err != nil {
		return err
	}
	if e.ImageRank < catalog.ArtistMediaLicensedRank {
		e.ImageRank, err = w.artistImage(ctx, u, *e, p, links, &imageFailures)
		if err != nil {
			return err
		}
	}
	if e.BioRank.lowest() < catalog.ArtistMediaLicensedRank {
		e.BioRank, err = w.artistBio(ctx, u, *e, p, links, bioFailures)
		if err != nil {
			return err
		}
	}
	retry := earlierRetry(nameFailures.retryAbove(0), earlierRetry(imageFailures.retryAbove(e.ImageRank), bioFailures.retry(e.BioRank)))
	if e.ImageRank < catalog.ArtistMediaLicensedRank && p.active["commons"] || e.BioRank.lowest() < catalog.ArtistMediaLicensedRank && p.active["wikipedia"] {
		retry = earlierRetry(retry, linkFailures.retryAbove(0))
	}
	return retry
}
