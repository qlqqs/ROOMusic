package curation

import (
	"context"
	"encoding/json"
	"strings"
	"unicode"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/metadata"
	"github.com/qlqq/roomusic/backend/internal/catalog/textnorm"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
)

const descriptionKinds = `('release_description','artist_description')`

func (p PendingItem) IsDescription() bool {
	return p.Kind == "release_description" || p.Kind == "artist_description"
}

const descriptionTargetSQL = `SELECT CASE WHEN u.locale='en' THEN 'en' ELSE 'zh' END AS lang
 FROM curation_settings settings LEFT JOIN users u ON u.id=settings.enabled_by WHERE settings.id=1`

func (w *Writer) DescriptionLanguage(ctx context.Context) (string, error) {
	var lang string
	err := w.db.QueryRowContext(ctx, descriptionTargetSQL).Scan(&lang)
	return lang, err
}

const existingDescriptionSQL = `CASE WHEN m.source='manual'
 THEN jsonb_build_object('lang',m.lang,'source',m.source,'text',m.text)
 ELSE jsonb_build_object('lang',m.lang,'source',m.source,'source_url',m.source_url) END`

const releaseDescriptionInputs = `SELECT r.id,jsonb_build_object(
 'lang',target.lang,'existing',(SELECT ` + existingDescriptionSQL + ` FROM (` + catalog.ReleaseDescriptionRowsSQL + `) m
 WHERE m.release_id=r.id AND m.lang<>target.lang ORDER BY ` + catalog.MediaRankSQL + ` DESC LIMIT 1),
 'title',r.title,'artist',coalesce(nullif(btrim(r.album_artist),''),r.artist),'year',r.year,
 'artists',ARRAY(SELECT spelling.spelling FROM artist_effective_credits c ` + catalog.CurationCreditJoins + `
 WHERE c.release_id=r.id AND c.role=CASE WHEN nullif(btrim(r.album_artist),'') IS NULL THEN 'release_artist' ELSE 'album_artist' END
 AND ` + catalog.UsableCurationCredit + ` ORDER BY c.position,spelling.spelling COLLATE "C",c.artist_id),
 'album_type',coalesce(r.album_types,'{}'),'labels',array_remove(ARRAY[nullif(r.label,'')],NULL),
 'track_count',local.track_count,
 'local_tracks',CASE WHEN local.track_count<=5 THEN ARRAY(SELECT t.title FROM media m JOIN track_effective t ON t.medium_id=m.id
 WHERE m.release_id=r.id AND t.source_status='present' ORDER BY m.position,m.id,coalesce(t.sort_position,t.position),t.id) ELSE '{}'::text[] END,
 'release_group_mbid',(` + catalog.CurrentReleaseGroupMBIDSQL + `r.id),
 'known_links',ARRAY(SELECT jsonb_build_object('source',source,'external_id',external_id)
 FROM external_links WHERE object_type='release' AND object_id=r.id ORDER BY source,external_id))
 FROM release_effective r JOIN (` + catalog.VisibleReleaseIDsSQL + `) v ON v.id=r.id
 CROSS JOIN (` + descriptionTargetSQL + `) target
 CROSS JOIN LATERAL (SELECT count(*) track_count FROM media m JOIN tracks t ON t.medium_id=m.id
 WHERE m.release_id=r.id AND t.source_status='present') local
 JOIN curation_work_states w ON w.target_id=r.id AND w.subject='album_description'
 WHERE r.id=ANY($1::uuid[]) AND w.status='done' AND NOT w.needs_work
 AND NOT EXISTS(SELECT FROM (` + catalog.ReleaseDescriptionRowsSQL + `) d WHERE d.release_id=r.id AND d.lang=target.lang)
 AND NOT EXISTS(SELECT FROM curation_suppressions s WHERE s.target_type='release' AND s.target_id=r.id
 AND s.subject='album_description' AND s.value_hash=$2) ORDER BY r.id`

var artistDescriptionInputs = `WITH ` + catalog.ArtistMediaFamilyForIDsCTE("SELECT unnest($1::uuid[])") + `,
 visible AS (` + catalog.VisibleReleaseIDsSQL + `), credited AS (` + artistWebCreditRows + `),
 candidates AS (
 SELECT a.id,target.lang,coalesce(p.effective_display_name,a.initial_name) AS name
 FROM artists a LEFT JOIN artist_profiles p ON p.artist_id=a.id
 CROSS JOIN (` + descriptionTargetSQL + `) target
 JOIN curation_work_states w ON w.target_id=a.id AND w.subject='artist_media'
 WHERE a.id=ANY($1::uuid[]) AND w.status=ANY($3::text[]) AND NOT w.needs_work
 AND EXISTS(SELECT FROM credited c WHERE c.artist=a.id)
 AND NOT EXISTS(SELECT FROM artist_media_family f JOIN (` + catalog.ArtistBioRowsSQL + `) b USING(artist_id) WHERE f.canonical_id=a.id AND b.lang=target.lang)
 AND NOT EXISTS(SELECT FROM artist_media_family f JOIN curation_suppressions s ON s.target_id=f.artist_id
 WHERE f.canonical_id=a.id AND s.target_type='artist' AND s.subject='artist_bio' AND s.value_hash=$2)
 )
 SELECT a.id,jsonb_build_object('name',a.name,'lang',a.lang,
 'existing',(SELECT ` + existingDescriptionSQL + ` FROM artist_media_family f JOIN (` + catalog.ArtistBioRowsSQL + `) m USING(artist_id)
 WHERE f.canonical_id=a.id AND m.lang<>a.lang ORDER BY ` + catalog.ArtistMediaDisplayOrder + ` LIMIT 1),
 'aliases',ARRAY(SELECT DISTINCT n.original_value FROM artist_media_family f JOIN artist_search_names n USING(artist_id)
 WHERE f.canonical_id=a.id AND n.original_value<>a.name ORDER BY n.original_value),
 'albums',ARRAY(SELECT r.title FROM credited c JOIN release_effective r ON r.id=c.release WHERE c.artist=a.id
 GROUP BY r.title ORDER BY min(c.priority),max(r.year) DESC NULLS LAST,r.title LIMIT 5),
 'known_links',ARRAY(SELECT DISTINCT jsonb_build_object('source',l.source,'external_id',l.external_id)
 FROM artist_media_family f JOIN external_links l ON l.object_type='artist' AND l.object_id=f.artist_id
 WHERE f.canonical_id=a.id ORDER BY 1)) FROM candidates a ORDER BY a.id`

func descriptionPage(ctx context.Context, q catalog.Queryer, target string, ids []string) ([]PendingItem, error) {
	query := releaseDescriptionInputs
	args := []any{ids, (externalIdentity{"web_search", target}).identityHash()}
	if target == "artist" {
		query = artistDescriptionInputs
		_, completedStatuses := descriptionCompletion("artist_media")
		args = append(args, completedStatuses)
	}
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var items []PendingItem
	for rows.Next() {
		var id string
		p := PendingItem{TargetType: target, Kind: target + "_description", RuleVersion: 1}
		if err = rows.Scan(&id, &p.Evidence); err != nil {
			return nil, err
		}
		if target == "artist" {
			p.ArtistID = id
		} else {
			var names struct{ Title, Artist string }
			if err = json.Unmarshal(p.Evidence, &names); err != nil {
				return nil, err
			}
			if metadata.FieldAuthenticity("title", names.Title, "", false, false) == metadata.Placeholder ||
				metadata.FieldAuthenticity("artist", names.Artist, "", false, false) == metadata.Placeholder || metadata.IsCompilationPlaceholder(names.Artist) {
				continue
			}
			p.TargetID = id
		}
		p.InputDigest = operations.Fingerprint([]any{id, p.RuleVersion, p.Evidence})
		items = append(items, p)
	}
	return items, rows.Err()
}

func CheckDescriptionInput(ctx context.Context, q catalog.Queryer, p PendingItem) error {
	id := p.TargetID
	if p.TargetType == "artist" {
		id = p.ArtistID
	}
	items, err := descriptionPage(ctx, q, p.TargetType, []string{id})
	if err != nil {
		return err
	}
	if len(items) == 0 || items[0].InputDigest != p.InputDigest {
		return operations.Conflict("item_stale", i18n.T("介绍的依据已变化，或此项已不需要补全。", "The evidence has changed or the description is no longer needed."))
	}
	return nil
}

func (w *Writer) CheckDescriptionClaim(ctx context.Context, p PendingItem) error {
	var claimed bool
	err := w.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM curation_pending_items p
 WHERE p.id=$1 AND p.conversation_id=$2 AND p.kind IN `+descriptionKinds+` AND p.status='in_progress')`, p.ID, p.ConversationID).Scan(&claimed)
	if err != nil {
		return err
	}
	if !claimed {
		return operations.Conflict("out_of_batch", i18n.T("待定项不属于本次运行。", "This pending item is outside the current run."))
	}
	return CheckDescriptionInput(ctx, w.db, p)
}

func DescriptionPageMatches(page string, names []string, artists ...string) bool {
	content := textnorm.DescriptionText(page)
	var pageWords map[string]struct{}
	contains := func(name string) bool {
		key := textnorm.DescriptionText(name)
		if key != "" && strings.Contains(content, key) {
			return true
		}
		if strings.ContainsFunc(name, func(r rune) bool {
			return unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul)
		}) {
			return false
		}
		words := textnorm.DescriptionWords(name)
		if len(words) == 0 {
			return false
		}
		if pageWords == nil {
			pageWords = make(map[string]struct{})
			for _, word := range textnorm.DescriptionWords(page) {
				pageWords[word] = struct{}{}
			}
		}
		for _, word := range words {
			if _, ok := pageWords[word]; !ok {
				return false
			}
		}
		return true
	}
	if len(names) == 0 || !contains(names[0]) {
		return false
	}
	if len(names) == 1 || contains(names[1]) {
		return true
	}
	for _, artist := range artists {
		if !contains(artist) {
			return false
		}
	}
	return len(artists) > 0
}
