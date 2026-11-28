package app

import (
	"reflect"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

func TestPostgreSQLForcedRevert(t *testing.T) {
	t.Run("模型字段", testForcedFields)
	t.Run("对应", testForcedLinks)
	t.Run("艺人合并", testForcedArtistMerge)
	t.Run("专辑并入", testForcedReleaseMerge)
}

func forcedReverter(f *curationFixture) *curation.Reverter {
	kinds := governance.ArtistOperations(governance.NewArtistGovernance(artistResolutionAdapter{}), f.writer)
	return curation.NewReverter(f.application.database, append(kinds,
		curation.WithFieldArtistLinks(governance.AutoCorrectionOperations(f.writer)),
		curation.WithFieldArtistLinks(governance.TrackAutoCorrectionOperations(f.writer)),
		curation.ArtistLinkOperations(f.writer), curation.ExternalLinkOperations(f.writer),
		governance.ReleaseMergeOperations(operations.TypeReleaseAutoMerge, f.writer))...)
}

func requireForcedRevert(t *testing.T, f *curationFixture, op, key string, want operations.ForcedRevertDetails) operations.ForcedRevertResult {
	t.Helper()
	got, err := forcedReverter(f).RevertForced(t.Context(), f.admin.id, key, op)
	requireCurationOK(t, err)
	if !uuid.Valid(got.OperationID) || got.RevertsOperationID != op || !reflect.DeepEqual(got.ForcedRevertDetails, want) {
		t.Fatalf("撤销 %s 得到 %+v，期望明细 %+v", op, got, want)
	}
	b3RequireCount(t, f.application, 1, `SELECT count(*) FROM operations WHERE id=$1 AND reverts_operation_id=$2`, got.OperationID, op)
	return got
}

func requireForcedConflict(t *testing.T, f *curationFixture, op, code string) {
	t.Helper()
	_, err := forcedReverter(f).RevertForced(t.Context(), f.admin.id, uuid.New(), op)
	curationCRequireProblem(t, err, 409, code)
	b3RequireCount(t, f.application, 0, `SELECT count(*) FROM operations WHERE reverts_operation_id=$1`, op)
}

func testForcedFields(t *testing.T) {
	for _, target := range []string{"release", "track"} {
		for _, replaced := range []string{"仍持有", "部分改写", "全部改写"} {
			t.Run(target+"/"+replaced, func(t *testing.T) {
				f := newCurationFixture(t)
				f.enable(t)
				id, second := f.a, "label"
				if target == "track" {
					id, _ = externalTrack(t, f.application, f.a)
					second = "artist"
				}
				write := func(values map[string]any, confirmed string) string {
					t.Helper()
					req := autoRequest(f.a, "synthetic", "", values)
					req.Source.Kind, req.ConfirmedBy = "model", confirmed
					if target == "track" {
						return applyTrackAuto(t, f, curation.TrackRequest{TrackID: id, ReleaseID: f.a, Key: req.Key,
							Source: req.Source, Fields: req.Fields, ConfirmedBy: confirmed})
					}
					result, err := f.writer.Apply(t.Context(), req)
					requireCurationOK(t, err)
					return result.OperationID
				}
				old := write(map[string]any{"title": "原来标题", second: "原来内容"}, "")
				model := write(map[string]any{"title": "模型标题", second: "模型内容"}, "")
				titleOwner, title := old, "原来标题"
				secondOwner, secondValue := old, "原来内容"
				if replaced != "仍持有" {
					values := map[string]any{"title": "改写标题"}
					confirmed := f.admin.id
					if replaced == "全部改写" {
						values[second], confirmed = "改写内容", ""
					}
					titleOwner, title = write(values, confirmed), "改写标题"
					if replaced == "全部改写" {
						secondOwner, secondValue = titleOwner, "改写内容"
					} else {
						changes := map[string]any{"title": setChange("人工显示标题")}
						if target == "track" {
							correctTrackForCuration(t, f, id, 1, changes)
						} else {
							f.correct(t, id, 1, changes)
						}
					}
					requireAPIError(t, f.revert(t, &f.admin, model, uuid.New()), 409, "revert_conflict")
				}
				result := requireForcedRevert(t, f, model, uuid.New(), operations.ForcedRevertDetails{Superseded: replaced == "全部改写"})
				if target == "track" {
					requireTrackAutoOwner(t, f, id, "title", title, titleOwner)
					requireTrackAutoOwner(t, f, id, second, secondValue, secondOwner)
				} else {
					f.textOwner(t, "title", title, titleOwner)
					f.textOwner(t, second, secondValue, secondOwner)
				}
				if replaced == "部分改写" {
					view := "release_effective"
					if target == "track" {
						view = "track_effective"
					}
					b3RequireCount(t, f.application, 1, "SELECT count(*) FROM "+view+" WHERE id=$1 AND title='人工显示标题'", id)
				}
				b3RequireCount(t, f.application, 2, `SELECT count(*) FROM curation_suppressions WHERE target_type=$1 AND target_id=$2
					AND operation_id=$3 AND created_by=$4 AND ((subject='title' AND value='{"mode":"set","value":"模型标题"}')
					OR (subject=$5 AND value='{"mode":"set","value":"模型内容"}'))`, target, id, result.OperationID, f.admin.id, second)
			})
		}
	}
}

func testForcedLinks(t *testing.T) {
	for _, kind := range []string{operations.TypeArtistLink, operations.TypeExternalLink} {
		for _, replacement := range []string{"仍持有", "人工替换", "自动替换"} {
			t.Run(kind+"/"+replacement, func(t *testing.T) {
				var f *curationFixture
				var original, source, objectType, objectID, oldExternal, newExternal string
				var replace func() string
				if kind == operations.TypeArtistLink {
					a := newArtistLinkFixture(t)
					f = a.curationFixture
					source, objectType, objectID = "wikidata", "artist", a.artist
					oldExternal, newExternal = "Q900005", "Q900004"
					request := curation.ArtistLinkRequest{ArtistID: a.artist, ExternalSource: source,
						BatchID: f.batch(t, "model"), ConversationID: modelConversation(t, f),
						Source: curation.Source{Kind: "model", Provider: "synthetic", Basis: "合成对应"}}
					write := func(external string) string {
						t.Helper()
						request.Key, request.ExternalID, request.ExpectedRevision = uuid.New(), external, a.media(t).Revision
						applied, err := a.writer.ApplyArtistLink(t.Context(), a.gate, request)
						requireCurationOK(t, err)
						return applied.OperationID
					}
					original = write(oldExternal)
					replace = func() string {
						if replacement == "人工替换" {
							return a.setLink(t, source, newExternal)
						}
						mustExec(t, f.application, `DELETE FROM external_links WHERE operation_id=$1`, original)
						return write(newExternal)
					}
				} else {
					f = newCurationFixture(t)
					f.enable(t)
					source, objectType, objectID = "musicbrainz", "release", f.a
					oldExternal, newExternal = uuid.New(), uuid.New()
					req := curationCLinkRequest(f.a, "", curationCLink(objectType, objectID, oldExternal))
					req.ExternalSource, req.Source.Kind, req.Source.Provider = source, "model", "synthetic"
					original = curationCApplyLinks(t, f, req).OperationID
					replace = func() string {
						mustExec(t, f.application, `DELETE FROM external_links WHERE operation_id=$1`, original)
						req.Key, req.Links[0].ExternalID = uuid.New(), newExternal
						if replacement == "人工替换" {
							req.ConfirmedBy = f.admin.id
						}
						return curationCApplyLinks(t, f, req).OperationID
					}
				}
				var want operations.ForcedRevertDetails
				var row operations.RemovedLink
				if replacement != "仍持有" {
					writer := replace()
					row = operations.RemovedLink{Source: source, ObjectType: objectType, ObjectID: objectID, ExternalID: newExternal, OperationID: writer}
					row.ID = programString(t, f.application, `SELECT id FROM external_links WHERE source=$1 AND object_type=$2 AND object_id=$3 AND operation_id=$4`, source, objectType, objectID, writer)
					if replacement == "人工替换" {
						want.Forced, want.RemovedLinks = true, []operations.RemovedLink{row}
					} else {
						want.Superseded = true
					}
				}
				key := uuid.New()
				got := requireForcedRevert(t, f, original, key, want)
				if want.Superseded {
					b3RequireCount(t, f.application, 1, `SELECT count(*) FROM external_links WHERE id=$1 AND operation_id=$2 AND external_id=$3`, row.ID, row.OperationID, row.ExternalID)
				} else {
					b3RequireCount(t, f.application, 0, `SELECT count(*) FROM external_links WHERE source=$1 AND object_type=$2 AND object_id=$3`, source, objectType, objectID)
				}
				curationCRequireMarker(t, f, objectType, objectID, "external_link", source+"\x00"+oldExternal, got.OperationID,
					map[string]string{"source": source, "external_id": oldExternal})
				if want.Forced {
					replay := requireForcedRevert(t, f, original, key, want)
					if !reflect.DeepEqual(replay, got) {
						t.Fatalf("同键重试得到 %+v，首次为 %+v", replay, got)
					}
					_, err := forcedReverter(f).RevertForced(t.Context(), f.admin.id, uuid.New(), original)
					curationCRequireProblem(t, err, 409, "already_reverted")
					b3RequireCount(t, f.application, 1, `SELECT count(*) FROM operations WHERE reverts_operation_id=$1`, original)
				}
			})
		}
	}
}
