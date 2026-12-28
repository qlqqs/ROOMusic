package curation

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

type LinkIntent struct {
	ArtistPrimaryName string `json:"-"`
	ObjectType        string `json:"object_type"`
	ObjectID          string `json:"object_id"`
	ExternalID        string `json:"external_id"`
	ExternalGroupID   string `json:"external_group_id,omitempty"`
}

func (l LinkIntent) key() string { return l.ObjectType + ":" + l.ObjectID }

type ExternalSummary struct {
	DiscCount       int    `json:"disc_count,omitempty"`
	TrackCount      int    `json:"track_count,omitempty"`
	LocalDiscCount  int    `json:"local_disc_count,omitempty"`
	LocalTrackCount int    `json:"local_track_count,omitempty"`
	Title           string `json:"title"`
	Artist          string `json:"artist"`
	Label           string `json:"label,omitempty"`
	Date            string `json:"date"`
	Country         string `json:"country"`
}
type LinkRequest struct {
	verification                *verificationWrite
	RequireAll                  bool
	CheckEvidence               func(context.Context, *sql.Tx) error
	ApprovedReviewID            string
	ExpectedRevision            int64
	ConfirmedBy, ConversationID string
	ExternalSource              string
	ReleaseID                   string
	Links                       []LinkIntent
	Source                      Source
	Method, Confidence          string
	External                    ExternalSummary
	BatchID, Key, RequestID     string
}
type LinkApplied struct {
	OperationID string            `json:"operation_id"`
	Written     []LinkIntent      `json:"written"`
	Skipped     map[string]string `json:"skipped"`
}

type linkState struct {
	Split      *CreditSplit    `json:"split,omitempty"`
	Provider   string          `json:"provider,omitempty"`
	Source     string          `json:"source"`
	Method     string          `json:"method"`
	Confidence string          `json:"confidence"`
	External   ExternalSummary `json:"external"`
	Links      []LinkIntent    `json:"links"`
}

var linkCode = regexp.MustCompile(`^[a-z0-9_]{1,32}$`)

func pluginLinkSource(source string) bool {
	return strings.HasPrefix(source, "plugin:") && externalProviderPattern.MatchString(source)
}

func (r LinkRequest) linkSource() (string, error) {
	if pluginLinkSource(r.Source.Provider) || pluginLinkSource(r.ExternalSource) {
		if r.Source.Kind == "source" && r.ExternalSource == r.Source.Provider {
			return r.ExternalSource, nil
		}
		return "", operations.Invalid("invalid_input", i18n.T("外部编号与对应来源须来自同一插件。", "The external ID and the match source must come from the same plugin."))
	}
	return musicBrainzSource(r.ExternalSource, r.Source)
}

func (r LinkRequest) normalizedLinks() ([]LinkIntent, error) {
	if len(r.Links) == 0 || !linkCode.MatchString(r.Method) || !linkCode.MatchString(r.Confidence) {
		return nil, operations.Invalid("invalid_input", i18n.T("对应、匹配方法或置信度无效。", "The match, matching method, or confidence level is invalid."))
	}
	for _, value := range []string{r.External.Title, r.External.Artist, r.External.Label, r.External.Date, r.External.Country} {
		if len(value) > 500 || !utf8.ValidString(value) || strings.ContainsRune(value, 0) {
			return nil, operations.Invalid("invalid_input", i18n.T("外部展示信息无效。", "The external display information is invalid."))
		}
	}
	validID := validExternalID
	if pluginLinkSource(r.ExternalSource) {
		validID = validPluginExternalID
	}
	links := slices.Clone(r.Links)
	seen := make(map[string]bool, len(links))
	for i := range links {
		l := &links[i]
		l.ObjectID = strings.ToLower(l.ObjectID)
		if pluginLinkSource(r.ExternalSource) && l.ObjectType != "release" && l.ObjectType != "track" {
			return nil, operations.Invalid("invalid_input", i18n.T("插件识别只支持发行和曲目对应。", "Plugin matching supports release and track matches only."))
		}
		if (l.ObjectType != "release" && l.ObjectType != "track" && l.ObjectType != "release_group_match" && l.ObjectType != "release_group" && l.ObjectType != "artist") || !uuid.Valid(l.ObjectID) || !validID(l.ExternalID) || (l.ExternalGroupID != "" && (l.ObjectType != "release" || !validExternalID(l.ExternalGroupID))) || seen[l.key()] {
			return nil, operations.Invalid("invalid_input", i18n.T("外部对应的对象或编号无效。", "The target or ID for the external match is invalid."))
		}
		if r.Source.Kind != "source" || r.Source.Provider != "musicbrainz" {
			switch l.ObjectType {
			case "artist":
				if r.verification == nil || r.verification.item.Kind != "verify_artist_credit" {
					return nil, operations.Invalid("invalid_input", i18n.T("艺人对应缺少 MusicBrainz 署名依据。", "The artist match lacks supporting MusicBrainz credits."))
				}
			case "release_group_match":
				reviewed := r.Method == "independent_review" && (uuid.Valid(r.ApprovedReviewID) || r.ConfirmedBy != "")
				steward := r.Source.Kind == "source" && r.Source.Provider == "steward" && uuid.Valid(r.ConfirmedBy) && r.RequireAll && r.Method == "search"
				model := r.Source.Kind == "model" && (r.Method == "album_structure" || r.Method == "model" || reviewed)
				if !(steward || model) || r.ExternalSource != "musicbrainz" || r.CheckEvidence == nil {
					return nil, operations.Invalid("invalid_input", i18n.T("此发行组对应缺少 MusicBrainz 曲目结构核对。", "This release group match requires verification against the MusicBrainz track list."))
				}
			}
		}
		seen[l.key()] = true
	}
	slices.SortFunc(links, func(a, b LinkIntent) int {
		return cmp.Or(cmp.Compare(a.ObjectType, b.ObjectType), cmp.Compare(a.ObjectID, b.ObjectID))
	})
	return links, nil
}

func validateLinkMembers(ctx context.Context, tx *sql.Tx, releaseID string, links []LinkIntent) error {
	if slices.ContainsFunc(links, func(l LinkIntent) bool { return l.ObjectType == "artist" }) {
		credits, err := catalog.LoadCurationArtistCredits(ctx, tx, releaseID)
		if errors.Is(err, catalog.ErrArtistCatalogPreparing) {
			return operations.Conflict("artist_catalog_not_ready", i18n.T("艺人资料正在整理。请稍后重试。", "Artist details are being updated. Try again later."))
		}
		if err != nil {
			return err
		}
		members := map[string]bool{}
		add := func(group []catalog.CurationArtistCredit) {
			for _, c := range group {
				members[c.ArtistID] = true
			}
		}
		add(credits.ReleaseArtists)
		add(credits.AlbumArtists)
		for _, group := range credits.Tracks {
			add(group)
		}
		for _, l := range links {
			if l.ObjectType == "artist" && !members[l.ObjectID] {
				return operations.Invalid("invalid_input", i18n.T("此艺人未在此发行中署名。", "This artist is absent from the credits for this release."))
			}
		}
	}
	raw, err := json.Marshal(links)
	if err != nil {
		return err
	}
	var valid bool
	err = tx.QueryRowContext(ctx, `SELECT bool_and(CASE l.object_type
 WHEN 'artist' THEN true WHEN 'release' THEN l.object_id=r.id WHEN 'release_group_match' THEN l.object_id=r.id WHEN 'release_group' THEN l.object_id=r.group_id
 WHEN 'track' THEN EXISTS(SELECT 1 FROM tracks t JOIN media m ON m.id=t.medium_id WHERE t.id=l.object_id AND m.release_id=r.id)
 ELSE false END)
 FROM releases r CROSS JOIN jsonb_to_recordset($2::jsonb) AS l(object_type text,object_id uuid) WHERE r.id=$1`, releaseID, raw).Scan(&valid)
	if err == nil && !valid {
		return operations.Invalid("invalid_input", i18n.T("对应的对象不属于此发行。", "The matched item does not belong to this release."))
	}
	return err
}

// 唯一约束裁定并发插入；遇到已有行时保留其原有写入者。
func addUnoccupiedLink(ctx context.Context, tx *sql.Tx, l Link) (string, string, error) {
	blocked, err := LinkSuppressed(ctx, tx, l.ObjectType, l.ObjectID, l.Source, l.ExternalID)
	if err != nil {
		return "", "", err
	}
	if blocked {
		return "suppressed", "", nil
	}
	result, err := tx.ExecContext(ctx, insertLinkSQL+" ON CONFLICT(source,object_type,object_id) DO NOTHING", l.insertArgs()...)
	if err != nil {
		return "", "", err
	}
	n, err := result.RowsAffected()
	if err != nil || n > 0 {
		return "", "", err
	}
	var existing string
	err = tx.QueryRowContext(ctx, `SELECT external_id FROM external_links WHERE source=$1 AND object_type=$2 AND object_id=$3`, l.Source, l.ObjectType, l.ObjectID).Scan(&existing)
	if err != nil {
		return "", "", err
	}
	if existing == l.ExternalID {
		// 独立的有效署名可以接管仅由拆分支撑的对应。
		if l.ObjectType == "artist" && l.Method != "split_credit" {
			r, err := tx.ExecContext(ctx, `UPDATE external_links SET method=$3,operation_id=$4 WHERE object_type='artist' AND object_id=$1 AND external_id=$2 AND source='musicbrainz' AND method='split_credit'`, l.ObjectID, l.ExternalID, l.Method, l.OperationID)
			if err != nil {
				return "", "", err
			}
			if n, err := r.RowsAffected(); err != nil || n > 0 {
				return "", "", err
			}
		}
		return "unchanged", existing, nil
	}
	return "occupied", existing, nil
}

type linkDecision struct{ skip, existing string }

// 插入与拆分署名接管共用一条语句；其余已占用的对应保留原写入者。
func addLinkBatch(ctx context.Context, tx *sql.Tx, links []LinkIntent, source, method, confidence, operation string) (map[string]linkDecision, error) {
	type entry struct {
		LinkIntent
		Name string `json:"name"`
		Hash string `json:"hash"`
	}
	entries := make([]entry, len(links))
	for i, l := range links {
		entries[i] = entry{l, l.ArtistPrimaryName, (externalIdentity{source, l.ExternalID}).identityHash()}
	}
	data, err := json.Marshal(entries)
	if err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `WITH inputs AS (
     SELECT i.*,s.target_id IS NOT NULL blocked FROM jsonb_to_recordset($1::jsonb) i(object_type text,object_id uuid,external_id text,name text,hash text)
     LEFT JOIN curation_suppressions s ON (s.target_type,s.target_id,s.subject,s.value_hash)=(i.object_type,i.object_id,'external_link',i.hash)
    ), written AS (
     INSERT INTO external_links AS l(id,source,object_type,object_id,external_id,method,confidence,operation_id,artist_primary_name)
     SELECT gen_random_uuid(),$2,object_type,object_id,external_id,$3,$4,$5::uuid,nullif(name,'') FROM inputs WHERE NOT blocked ORDER BY object_type,object_id
     ON CONFLICT(source,object_type,object_id) DO UPDATE SET method=excluded.method,operation_id=excluded.operation_id
     WHERE l.source='musicbrainz' AND l.object_type='artist' AND l.external_id=excluded.external_id AND l.method='split_credit' AND excluded.method<>'split_credit'
     RETURNING l.object_type,l.object_id
    ) SELECT i.object_type,i.object_id,CASE WHEN i.blocked THEN 'suppressed' WHEN w.object_id IS NOT NULL THEN ''
      WHEN l.external_id=i.external_id THEN 'unchanged' ELSE 'occupied' END,coalesce(l.external_id,'')
    FROM inputs i LEFT JOIN written w USING(object_type,object_id)
    LEFT JOIN external_links l ON l.source=$2 AND l.object_type=i.object_type AND l.object_id=i.object_id`, data, source, method, confidence, operation)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]linkDecision, len(links))
	for rows.Next() {
		var kind, id string
		var d linkDecision
		if err := rows.Scan(&kind, &id, &d.skip, &d.existing); err != nil {
			return nil, err
		}
		out[kind+":"+id] = d
	}
	return out, rows.Err()
}

func (w *Writer) ApplyLinks(ctx context.Context, request LinkRequest) (LinkApplied, error) {
	return w.applyLinks(ctx, nil, request)
}
func (w *Writer) ApplyArtistReleaseLinks(ctx context.Context, tx *sql.Tx, item PendingItem, request LinkRequest, fields func(*Writer) error) (LinkApplied, error) {
	// 艺人项和艺人写锁由外层对应事务持有，发行必须属于该项领取时的证据。
	var allowed bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM curation_pending_items p, jsonb_array_elements(p.evidence->'albums') a
 WHERE p.id=$1 AND p.artist_id=$2 AND p.artist_web_generation IS NOT NULL AND p.input_digest=$3 AND a->>'id'=$4
 AND (p.status='in_progress' AND p.conversation_id=$5 OR p.resolution='suggestion_recorded' AND $6))`, item.ID, item.ArtistID, item.InputDigest, request.ReleaseID, request.ConversationID, request.ConfirmedBy != "").Scan(&allowed)
	if err != nil {
		return LinkApplied{}, err
	}
	if !allowed {
		return LinkApplied{}, operations.Conflict("item_stale", i18n.T("发行不属于本次艺人核对。", "The release is outside the scope of this artist verification."))
	}
	applied, err := w.applyLinks(ctx, tx, request)
	var failure *operations.Failure
	if err != nil && !(errors.As(err, &failure) && failure.Code == "nothing_to_apply") {
		return applied, err
	}
	scoped := *w
	scoped.artistReleaseTx = tx
	scoped.artistReleaseID = request.ReleaseID
	return applied, fields(&scoped)
}
func (w *Writer) applyLinks(ctx context.Context, parent *sql.Tx, request LinkRequest) (LinkApplied, error) {
	external, err := request.linkSource()
	if err != nil {
		return LinkApplied{}, err
	}
	links, err := request.normalizedLinks()
	if err != nil {
		return LinkApplied{}, err
	}
	id := strings.ToLower(request.ReleaseID)
	fp := map[string]any{"type": operations.TypeExternalLink, "release_id": id, "links": links, "provider": request.Source.Provider, "method": request.Method}
	if request.RequireAll {
		fp["require_all"] = true
	}
	if request.ExpectedRevision != 0 {
		fp["expected_revision"] = request.ExpectedRevision
	}
	fingerprint := operations.Fingerprint(fp)
	if request.verification != nil && request.verification.decisionFingerprint != "" {
		fingerprint = request.verification.decisionFingerprint
	}
	spec, err := w.sourceSpec(ctx, operations.TypeExternalLink, id, fingerprint, request.Source, request.BatchID, request.Key, request.RequestID, request.ConfirmedBy, request.ConversationID)
	if err != nil {
		return LinkApplied{}, err
	}
	if request.ConfirmedBy != "" {
		spec.Origin.ConfirmedBy = request.ConfirmedBy
	}
	applied := LinkApplied{Written: []LinkIntent{}, Skipped: map[string]string{}}
	execute := func(ctx context.Context, tx *sql.Tx, operationID string) (operations.Outcome, error) {
		release, err := governance.LockAutoRelease(ctx, tx, id)
		if err != nil {
			return operations.Outcome{}, err
		}
		if parent == nil {
			if err := checkWrite(ctx, tx, spec, request.ConfirmedBy, id, request.ExpectedRevision, release.EditRevision()); err != nil {
				return operations.Outcome{}, err
			}
		}
		if request.verification != nil {
			if err := request.verification.check(ctx, tx); err != nil {
				return operations.Outcome{}, err
			}
		}
		if request.CheckEvidence != nil {
			if err := request.CheckEvidence(ctx, tx); err != nil {
				return operations.Outcome{}, err
			}
		}
		if err := validateLinkMembers(ctx, tx, id, links); err != nil {
			return operations.Outcome{}, err
		}
		if external == "musicbrainz" {
			if err := checkReleaseGroupCompatibility(ctx, tx, id, links); err != nil {
				return operations.Outcome{}, err
			}
		}
		decisions, err := addLinkBatch(ctx, tx, links, external, request.Method, request.Confidence, operationID)
		if err != nil {
			return operations.Outcome{}, err
		}
		var linkedArtists []string
		for _, intent := range links {
			decision := decisions[intent.key()]
			skip, existing := decision.skip, decision.existing
			if skip != "" {
				if (request.RequireAll || request.Source.Kind == "model" || intent.ObjectType == "release_group_match") && skip != "unchanged" {
					message := i18n.Tf("对象 %s 已对应外部编号 %s，本次选择的编号为 %s", "Item %s is already matched to external ID %s. You selected ID %s", intent.ObjectID, existing, intent.ExternalID)
					if skip == "suppressed" {
						message = i18n.Tf("对象 %s 与外部编号 %s 的对应已忽略。", "The match between item %s and external ID %s is ignored.", intent.ObjectID, intent.ExternalID)
					}
					return operations.Outcome{}, operations.Conflict(skip, message)
				}
				applied.Skipped[intent.key()] = skip
				continue
			}
			if intent.ObjectType == "artist" {
				linkedArtists = append(linkedArtists, intent.ObjectID)
			}
			applied.Written = append(applied.Written, intent)
		}
		if len(applied.Written) == 0 {
			return operations.Outcome{}, operations.Conflict("nothing_to_apply", i18n.T("没有需要建立的对应。", "There are no new matches to create."))
		}
		if err := catalog.RefreshMergedArtistProfiles(ctx, tx, linkedArtists); err != nil {
			return operations.Outcome{}, err
		}
		after := linkState{Source: external, Method: request.Method, Confidence: request.Confidence, External: request.External, Links: applied.Written}
		if request.ExternalSource != "" {
			after.Provider = request.Source.Provider
		}
		out, err := externalOutcome(ctx, release, map[string]any{}, after)
		applied.OperationID = operationID
		out.Response = applied
		if err == nil && request.verification != nil {
			err = request.verification.finish(ctx, tx, operationID)
		}
		return out, err
	}
	var result operations.Result
	if parent == nil {
		var artists []string
		for _, link := range request.Links {
			if link.ObjectType == "artist" {
				artists = append(artists, link.ObjectID)
			}
		}
		result, err = w.runMatchOperation(ctx, spec, execute, artists...)
	} else {
		result, _, err = operations.RunInTx(ctx, parent, spec, execute)
	}
	if err != nil {
		var failure *operations.Failure
		if errors.As(err, &failure) && failure.Code == "nothing_to_apply" {
			return applied, err
		}
		return LinkApplied{}, err
	}
	var response LinkApplied
	err = json.Unmarshal(result.Response, &response)
	return response, err
}

// 调用方已锁住发行，已有的版本身份与独立确认的组身份必须相容。
func checkReleaseGroupCompatibility(ctx context.Context, tx *sql.Tx, id string, links []LinkIntent) error {
	for _, l := range links {
		var existing string
		var message i18n.Text
		switch l.ObjectType {
		case "release_group_match":
			err := tx.QueryRowContext(ctx, `SELECT coalesce((SELECT r.external_id FROM external_links r WHERE r.source='musicbrainz' AND r.object_type='release' AND r.object_id=$1
   AND NOT EXISTS(SELECT FROM operations o CROSS JOIN LATERAL jsonb_to_recordset(o.after_state->'links') AS i(object_type text,object_id uuid,external_id text,external_group_id text)
   WHERE o.id=r.operation_id AND o.operation_type='external_link' AND o.target_id=r.object_id AND i.object_type=r.object_type AND i.object_id=r.object_id AND i.external_id=r.external_id AND i.external_group_id=$2)),'')`, id, l.ExternalID).Scan(&existing)
			if err != nil {
				return err
			}
			message = i18n.Tf("本地已有发行对应 %s，其所属发行组与此次选择的发行组 %s 的关系无法核实。", "The local release already matches release %s. Its release group could not be verified against your selected group %s.", existing, l.ExternalID)
		case "release":
			err := tx.QueryRowContext(ctx, `SELECT coalesce((SELECT external_id FROM external_links WHERE source='musicbrainz' AND object_type='release_group_match' AND object_id=$1 AND external_id<>$2),'')`, id, l.ExternalGroupID).Scan(&existing)
			if err != nil {
				return err
			}
			message = i18n.Tf("本地已有发行组对应 %s，所选外部发行 %s 的发行组为 %s", "The local release already matches release group %s. Your selected external release %s belongs to release group %s", existing, l.ExternalID, l.ExternalGroupID)
		}
		if existing != "" {
			return operations.Conflict("existing_link", message)
		}
	}
	return nil
}
