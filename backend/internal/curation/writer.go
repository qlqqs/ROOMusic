package curation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

type ReleaseFieldSnapshot struct {
	ID, FileDigest string
	FetchedAt      time.Time
}

type Source struct {
	Snapshot         *ReleaseFieldSnapshot   `json:"-"`
	MatchOperationID string                  `json:"-"`
	WriterLevel      catalog.AutoWriterLevel `json:"-"`
	Kind             string
	Provider         string
	BasisText        i18n.Text `json:"-"`
	Basis            string
}

func (s Source) validBasis() bool {
	for _, value := range []string{s.Basis, s.BasisText.Zh, s.BasisText.En} {
		if len(value) > 500 || !utf8.ValidString(value) || strings.ContainsRune(value, 0) {
			return false
		}
	}
	return true
}

type Request struct {
	recordingID   string
	ArtistCredit  *ReleaseArtistCredit
	CheckEvidence func(context.Context, *sql.Tx) error

	localSplits                 []LocalSplit
	local                       *localSubmission
	verification                *verificationWrite
	ExpectedRevision            int64
	ConfirmedBy, ConversationID string

	ExpectedScan map[string]json.RawMessage
	ReleaseID    string
	Fields       map[string]catalog.CorrectionIntent
	Source       Source
	BatchID      string
	Key          string
	RequestID    string
}

type Applied struct {
	OperationID string            `json:"operation_id"`
	Written     []string          `json:"written"`
	Skipped     map[string]string `json:"skipped"`
}

var providerPattern = regexp.MustCompile(`^[a-z0-9._:-]{1,64}$`)

func (w *Writer) Apply(ctx context.Context, request Request) (Applied, error) {
	return w.applyFields(ctx, request, "", false)
}

type TrackRequest struct {
	RecordingID                 string
	ArtistCredit                *ReleaseArtistCredit
	TrackID, ReleaseID          string
	ExpectedRevision            int64
	ConfirmedBy, ConversationID string

	ExpectedScan            map[string]json.RawMessage
	Fields                  map[string]catalog.CorrectionIntent
	Source                  Source
	BatchID, Key, RequestID string
}

func (w *Writer) ApplyTrack(ctx context.Context, r TrackRequest) (Applied, error) {
	return w.applyFields(ctx, Request{recordingID: r.RecordingID, ArtistCredit: r.ArtistCredit, ReleaseID: r.ReleaseID, ExpectedRevision: r.ExpectedRevision, ConfirmedBy: r.ConfirmedBy, ConversationID: r.ConversationID, ExpectedScan: r.ExpectedScan, Fields: r.Fields, Source: r.Source, BatchID: r.BatchID, Key: r.Key, RequestID: r.RequestID}, strings.ToLower(r.TrackID), true)
}

type autoFieldTarget interface {
	BatchFields(*governance.AutoFieldBatch, string)
	SelectSource(context.Context, string, catalog.AutoWriterLevel, map[string]catalog.CorrectionIntent) error
	Current(string) (catalog.AutoValue, bool)
	ScanBasis(context.Context) (map[string]json.RawMessage, error)
	EditRevision() int64
	Write(context.Context, string, map[string]catalog.CorrectionIntent, catalog.AutoWriterLevel, map[string]json.RawMessage, string) (operations.Outcome, error)
}

func (w *Writer) applyFields(ctx context.Context, request Request, trackID string, track bool) (Applied, error) {
	key, ok := operations.NormalizeKey(request.Key)
	if !ok || (track && !uuid.Valid(trackID)) || ((!track || request.ReleaseID != "") && !uuid.Valid(request.ReleaseID)) || (request.BatchID != "" && !uuid.Valid(request.BatchID)) {
		return Applied{}, operations.Invalid("invalid_input", i18n.T("发行、整理批次或请求标识无效。", "The release, curation batch, or request ID is invalid."))
	}
	source := request.Source
	if (source.Kind != "source" && source.Kind != "model") || !providerPattern.MatchString(source.Provider) ||
		!source.validBasis() {
		return Applied{}, operations.Invalid("invalid_input", i18n.T("自动整理来源或依据无效。", "The automatic curation source or supporting evidence is invalid."))
	}
	level := source.WriterLevel
	if level == 0 {
		level = catalog.LevelModelLocal
		if source.Kind == "source" {
			level = catalog.LevelProgramExternal
		}
	}
	if level < catalog.LevelModelLocal || level > catalog.LevelProgramExternal || (source.Kind == "source") != (level == catalog.LevelProgramExternal) {
		return Applied{}, operations.Invalid("invalid_input", i18n.T("修改方式与来源不匹配。", "The change method does not match the source."))
	}
	normalize := governance.NormalizeAutoFields
	kind, target, idField, id := operations.TypeReleaseAutoCorrection, "release", "release_id", strings.ToLower(request.ReleaseID)
	if track {
		normalize = governance.NormalizeTrackAutoFields
		kind, target, idField, id = governance.TypeTrackAutoCorrection, "track", "track_id", trackID
	}
	fields := request.Fields
	snapshotID := ""
	if source.Snapshot != nil {
		snapshotID = source.Snapshot.ID
		if !uuid.Valid(snapshotID) || (source.Provider != "musicbrainz" && !pluginLinkSource(source.Provider)) || level != catalog.LevelProgramExternal {
			return Applied{}, operations.Invalid("invalid_input", i18n.T("缺少可用的原发行信息。", "The original release information is unavailable."))
		}
	} else {
		var err error
		fields, err = normalize(fields)
		if err != nil {
			return Applied{}, err
		}
	}
	releaseID := strings.ToLower(request.ReleaseID)
	actor, err := w.writerActor(ctx, request.BatchID, request.ConfirmedBy, request.ConversationID)
	if err != nil {
		return Applied{}, err
	}
	fingerprint := map[string]any{"type": kind, idField: id, "fields": fields, "provider": source.Provider}
	if snapshotID != "" {
		fingerprint["snapshot_id"] = snapshotID
		fingerprint["file_digest"] = source.Snapshot.FileDigest
	}
	if request.ExpectedRevision != 0 {
		fingerprint["expected_revision"] = request.ExpectedRevision
	}
	var legacyFingerprints []string
	if level == catalog.LevelProgramExternal || level == catalog.LevelModelLocal {
		legacyFingerprints = append(legacyFingerprints, operations.Fingerprint(fingerprint))
	}
	if level == catalog.LevelProgramExternal || level == catalog.LevelModelExternal {
		fingerprint["only_empty"] = true
		legacyFingerprints = append(legacyFingerprints, operations.Fingerprint(fingerprint))
		delete(fingerprint, "only_empty")
	}
	fingerprint["writer_level"] = level
	if len(request.localSplits) > 0 {
		fingerprint["splits"] = request.localSplits
	}
	if len(request.ExpectedScan) > 0 {
		inputs := map[string]json.RawMessage{}
		for field := range fields {
			inputs[field] = request.ExpectedScan[field]
		}
		fingerprint["scan_basis"] = inputs
	}
	spec := operations.Spec{
		MatchOperationID: source.MatchOperationID, ActorID: actor, Key: key, Type: kind, BatchID: request.BatchID, RequestID: request.RequestID,
		Origin:      &operations.Origin{ConversationID: request.ConversationID, Source: "curation", ProviderKind: source.Kind, Provider: source.Provider, Basis: source.Basis, BasisText: source.BasisText},
		Fingerprint: operations.Fingerprint(fingerprint),
	}
	fingerprint["only_empty"] = true
	legacyFingerprints = append(legacyFingerprints, operations.Fingerprint(fingerprint))
	if request.local != nil {
		spec.Origin.Mode = "local_cleanup"
	}
	var applied Applied
	result, err := w.runMatchOperation(ctx, spec, func(ctx context.Context, tx *sql.Tx, operationID string) (operations.Outcome, error) {
		var locked autoFieldTarget
		var err error
		if track {
			var t *governance.LockedAutoTrack
			t, err = governance.LockAutoTrack(ctx, tx, id)
			if err == nil {
				if releaseID != "" && releaseID != t.ReleaseID() {
					return operations.Outcome{}, operations.Conflict("item_stale", i18n.T("曲目所属发行已变更。", "The track now belongs to a different release."))
				}
				releaseID = t.ReleaseID()
				locked = t
			}
		} else {
			locked, err = governance.LockAutoRelease(ctx, tx, releaseID)
		}
		if err != nil {
			return operations.Outcome{}, err
		}
		if err := w.checkFieldWrite(ctx, tx, spec, request, releaseID, locked.EditRevision()); err != nil {
			return operations.Outcome{}, err
		}
		if request.CheckEvidence != nil {
			if err := request.CheckEvidence(ctx, tx); err != nil {
				return operations.Outcome{}, err
			}
		}
		if request.local != nil {
			if _, err := request.local.read(ctx, tx); err != nil {
				return operations.Outcome{}, err
			}
		}
		if request.verification != nil {
			if err := request.verification.check(ctx, tx); err != nil {
				return operations.Outcome{}, err
			}
		}
		if err = locked.SelectSource(ctx, source.Provider, level, fields); err != nil {
			return operations.Outcome{}, err
		}
		var basis map[string]json.RawMessage
		if source.Snapshot != nil {
			basis, err = snapshotScanBasis(ctx, tx, releaseID, trackID, request, fields)
		} else {
			basis, err = locked.ScanBasis(ctx)
		}
		if err != nil {
			return operations.Outcome{}, err
		}
		if request.ExpectedScan != nil {
			for name := range fields {
				same, err := governance.SameScanBasis(request.ExpectedScan[name], basis[name])
				if err != nil {
					return operations.Outcome{}, err
				}
				if !same {
					return operations.Outcome{}, operations.Conflict("item_stale", i18n.T("整理方案依据的扫描信息已变化。", "The scan information used for the curation plan has changed."))
				}
			}
		}
		var write map[string]catalog.CorrectionIntent
		write, applied, err = filterAutoFields(ctx, tx, target, id, locked, fields, level, basis, snapshotID)
		if err != nil {
			return operations.Outcome{}, err
		}
		field := "album_artist"
		if track {
			field = "artist"
		}
		var accepted []LocalSplit
		for _, split := range request.localSplits {
			suppressed, err := suppressionExists(ctx, tx, target, id, "credit_parts_"+field, split.splitKey())
			if err != nil {
				return operations.Outcome{}, err
			}
			if !suppressed {
				accepted = append(accepted, split)
			}
		}
		if len(request.localSplits) > 0 && len(accepted) == 0 {
			delete(write, field)
			applied.Written = slices.DeleteFunc(applied.Written, func(s string) bool { return s == field })
			applied.Skipped[field] = "suppressed"
		}
		for _, split := range accepted {
			if _, ok := write[field]; !ok && applied.Skipped[field] != "unchanged" {
				continue
			}
			if err = storeLocalSplit(ctx, tx, operationID, split); err != nil {
				return operations.Outcome{}, err
			}
			if applied.Skipped[field] == "unchanged" {
				write[field] = fields[field]
				delete(applied.Skipped, field)
				applied.Written = append(applied.Written, field)
			}
		}
		if len(write) == 0 {
			return operations.Outcome{}, operations.Conflict("nothing_to_apply", i18n.T("此信息与现有内容相同或已忽略。", "This information matches existing content or is ignored."))
		}
		if w.fieldBatch != nil {
			locked.BatchFields(w.fieldBatch.AutoFieldBatch, operationID)
		}
		out, err := locked.Write(ctx, operationID, write, level, basis, snapshotID)
		if err != nil {
			return operations.Outcome{}, err
		}
		applied.OperationID = operationID
		out.Response = applied
		artistField := "album_artist"
		if track {
			artistField = "artist"
		}
		if _, changed := write[artistField]; changed {
			if w.fieldBatch != nil {
				w.fieldBatch.recordCredit(ctx, tx, operationID, releaseID, trackID, request.ArtistCredit, level)
			} else {
				proof, err := fieldArtistCredit(ctx, tx, request.ArtistCredit, level, releaseID, trackID)
				if err != nil {
					return operations.Outcome{}, err
				}
				if proof != nil {
					out.Response = struct {
						Applied
						ArtistCredit *fieldCreditProof `json:"artist_credit"`
					}{applied, proof}
					for _, link := range proof.Links {
						out.Targets = append(out.Targets, operations.Target{Type: operations.TargetArtist, ID: link.ObjectID})
					}
				}
				if err := refreshFieldArtistLinks(ctx, tx, []string{releaseID}, operationID, proof); err != nil {
					return operations.Outcome{}, err
				}
			}
		}
		if request.verification != nil {
			err = request.verification.finish(ctx, tx, operationID)
		}
		return out, err
	})
	if err != nil {
		var failure *operations.Failure
		if errors.As(err, &failure) {
			switch failure.Code {
			case "nothing_to_apply":
				return applied, err
			case "idempotency_conflict":
				return w.legacyAutoReplay(ctx, request, spec, legacyFingerprints, err)
			}
		}
		return Applied{}, err
	}
	if err := json.Unmarshal(result.Response, &applied); err != nil {
		return Applied{}, err
	}
	return applied, nil
}

func filterAutoFields(ctx context.Context, tx *sql.Tx, target, id string, locked autoFieldTarget, fields map[string]catalog.CorrectionIntent, level catalog.AutoWriterLevel, basis map[string]json.RawMessage, snapshotID string) (map[string]catalog.CorrectionIntent, Applied, error) {
	write := make(map[string]catalog.CorrectionIntent, len(fields))
	result := Applied{Written: []string{}, Skipped: map[string]string{}}
	definitions := catalog.CorrectableFields
	if target == "track" {
		definitions = catalog.TrackCorrectableFields
	}
	for _, name := range governance.OrderedAutoNames(definitions, fields) {
		intent := fields[name]
		current, exists := locked.Current(name)
		_, hash, err := governance.AutoValueKey(name, intent)
		if err != nil {
			return nil, Applied{}, err
		}
		suppressed, err := governance.FieldSuppressed(ctx, tx, target, id, name, intent)
		if err != nil {
			return nil, Applied{}, err
		}
		if suppressed {
			result.Skipped[name] = "suppressed"
			continue
		}
		if exists {
			_, currentHash, err := governance.AutoValueKey(name, current.Intent())
			if err != nil {
				return nil, Applied{}, err
			}
			sameBasis, err := governance.SameScanBasis(current.ScanBasis, basis[name])
			if err != nil {
				return nil, Applied{}, err
			}
			if currentHash == hash && current.WriterLevel == level && sameBasis && current.SnapshotID == snapshotID {
				result.Skipped[name] = "unchanged"
				continue
			}
		}
		write[name] = intent
		result.Written = append(result.Written, name)
	}
	return write, result, nil
}

// 0088 之前的操作指纹没有级别。只重放旧写入入口原本就能产生的请求。
func (w *Writer) legacyAutoReplay(ctx context.Context, r Request, spec operations.Spec, fingerprints []string, conflict error) (Applied, error) {
	var raw []byte
	err := w.db.QueryRowContext(ctx, `SELECT response FROM operations WHERE actor_id=$1 AND idempotency_key=$2
	AND fingerprint=ANY($3::text[]) AND origin->>'provider_kind'=$4`, spec.ActorID, spec.Key, fingerprints, r.Source.Kind).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return Applied{}, conflict
	}
	if err != nil {
		return Applied{}, err
	}
	var result Applied
	err = json.Unmarshal(raw, &result)
	return result, err
}

func storeLocalSplit(ctx context.Context, tx *sql.Tx, operationID string, split LocalSplit) error {
	parts, err := json.Marshal(split.Parts)
	if err != nil {
		return err
	}
	joins, err := json.Marshal(split.Joins)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO local_credit_parts(operation_id,target_id,role,source_ref,raw,parts,joins) VALUES($1,$2,$3,$4,$5,$6,$7)`, operationID, split.Target, split.Role, split.Ref, split.raw(), parts, joins)
	return err
}
