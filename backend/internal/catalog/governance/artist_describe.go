package governance

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/catalog/internal/artistgraph"
	"github.com/qlqq/roomusic/backend/internal/catalog/textnorm"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

type artistChangeName struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}
type artistChangedDisplay struct {
	Name   string `json:"name"`
	Source string `json:"source"`
}
type artistChangeDescription struct {
	Kind         string                `json:"kind"`
	Name         string                `json:"name,omitempty"`
	Source       *artistChangeName     `json:"source,omitempty"`
	Target       *artistChangeName     `json:"target,omitempty"`
	OtherArtist  *artistChangeName     `json:"other_artist,omitempty"`
	Mode         string                `json:"mode,omitempty"`
	NameCount    *int                  `json:"name_count,omitempty"`
	ReleaseCount *int                  `json:"release_count,omitempty"`
	TrackCount   *int                  `json:"track_count,omitempty"`
	From         *artistChangedDisplay `json:"from,omitempty"`
	To           *artistChangedDisplay `json:"to,omitempty"`
	Ignored      *bool                 `json:"ignored,omitempty"`
}

func validArtistChangeName(n *artistChangeName) bool {
	if n == nil || !uuid.Valid(n.ID) {
		return false
	}
	v, e := NormalizeArtistName(n.Name)
	return e == nil && v == n.Name
}
func validArtistDisplay(n *artistChangedDisplay) bool {
	if n == nil || (n.Source != "auto" && n.Source != "manual") {
		return false
	}
	v, e := NormalizeArtistName(n.Name)
	return e == nil && v == n.Name
}
func validArtistCount(n *int, max int) bool { return n != nil && *n >= 0 && *n <= max }
func decodeArtistChanges(record operations.Record) (*artistChangeDescription, string) {
	var before, after struct {
		SchemaVersion int              `json:"schema_version"`
		Artists       []artistIdentity `json:"artists"`
		Changes       json.RawMessage  `json:"changes"`
	}
	if len(record.Before) > 8*1024*1024 || len(record.After) > 8*1024*1024 || json.Unmarshal(record.Before, &before) != nil || json.Unmarshal(record.After, &after) != nil || before.SchemaVersion != 1 || after.SchemaVersion != 1 {
		return nil, ""
	}
	var changes artistChangeDescription
	decoder := json.NewDecoder(bytes.NewReader(after.Changes))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&changes) != nil || changes.Kind != record.ChangeType() {
		return nil, ""
	}
	valid := false
	switch changes.Kind {
	case operations.TypeArtistMerge, operations.TypeArtistSplit:
		valid = validArtistChangeName(changes.Source) && validArtistChangeName(changes.Target) && validArtistCount(changes.NameCount, maxArtistBindings) && validArtistCount(changes.ReleaseCount, maxArtistTracks) && validArtistCount(changes.TrackCount, maxArtistTracks) && changes.From == nil && changes.To == nil && changes.OtherArtist == nil && changes.Ignored == nil
		if changes.Kind == operations.TypeArtistSplit {
			valid = valid && (changes.Mode == "aliases" || changes.Mode == "albums") && changes.Source.ID == record.TargetID
		} else {
			valid = valid && changes.Mode == "" && changes.Target.ID == record.TargetID
		}
	case operations.TypeArtistAliasAdd, operations.TypeArtistAliasRemove:
		name, err := NormalizeArtistName(changes.Name)
		valid = err == nil && name == changes.Name && changes == (artistChangeDescription{Kind: changes.Kind, Name: name})
	case operations.TypeArtistRename:
		valid = validArtistDisplay(changes.From) && validArtistDisplay(changes.To) && changes.Source == nil && changes.Target == nil && changes.OtherArtist == nil && changes.Ignored == nil && changes.NameCount == nil && changes.ReleaseCount == nil && changes.TrackCount == nil && changes.Mode == ""
	case operations.TypeArtistCandidateIgnore:
		valid = validArtistChangeName(changes.OtherArtist) && changes.Ignored != nil && changes.Source == nil && changes.Target == nil && changes.From == nil && changes.To == nil && changes.NameCount == nil && changes.ReleaseCount == nil && changes.TrackCount == nil && changes.Mode == ""
	}
	if !valid || (changes.Kind != operations.TypeArtistAliasAdd && changes.Kind != operations.TypeArtistAliasRemove && changes.Name != "") {
		return nil, ""
	}
	for _, a := range after.Artists {
		if a.ID == record.TargetID {
			if _, err := NormalizeArtistName(a.Name); err == nil {
				return &changes, a.Name
			}
		}
	}
	return nil, ""
}

// describeArtistRecords 用同一 SQL 快照判定发布状态和读取当前摘要，整理期间只使用历史名称。
func describeArtistRecords(ctx context.Context, q operations.Queryer, records []operations.Record) (map[string]operations.Description, error) {
	out := map[string]operations.Description{}
	if len(records) == 0 {
		return out, nil
	}
	ids := make([]string, 0, len(records))
	historical := map[string]string{}
	for _, r := range records {
		ids = append(ids, r.TargetID)
		change, name := decodeArtistChanges(r)
		d := operations.Description{}
		if change != nil {
			d.Changes = change
		}
		out[r.ID] = d
		historical[r.ID] = name
	}
	infos, err := LoadOperationArtists(ctx, q, ids)
	if err != nil {
		return nil, err
	}
	plans := map[string]*artistRevertPlan{}
	for _, record := range records {
		d := out[record.ID]
		if info, ok := infos[strings.ToLower(record.TargetID)]; ok {
			if info.Name != "" {
				if change, ok := d.Changes.(*artistChangeDescription); ok {
					if plan := decodeArtistRevert(record, change); plan != nil {
						plans[record.ID] = plan
					}
				}
			}
			d.Artist = info.Summary(historical[record.ID])
		}
		out[record.ID] = d
	}
	candidates, err := artistRevertible(ctx, q, plans)
	if err != nil {
		return nil, err
	}
	for id := range candidates {
		d := out[id]
		d.Revertible = true
		out[id] = d
	}
	return out, nil
}

// OperationArtist 保存操作目标当前的安全摘要及目录未就绪时的初始名。
type OperationArtist struct {
	operations.ArtistInfo
	InitialName string
}

func (a OperationArtist) Summary(historical string) *operations.ArtistInfo {
	if a.Name == "" {
		a.Name = historical
		if a.Name == "" {
			a.Name = a.InitialName
		}
	}
	return &a.ArtistInfo
}

// LoadOperationArtists 在同一快照中读取发布状态、可见性与重定向。
func LoadOperationArtists(ctx context.Context, q operations.Queryer, ids []string) (map[string]OperationArtist, error) {
	rows, err := q.QueryContext(ctx, `WITH readiness AS (
 SELECT COALESCE((SELECT status='ready' AND manifest_sealed AND target_generation=published_generation
 AND target_generation>0 AND textnorm_version=published_textnorm_version AND search_projection_version=published_search_projection_version
 AND textnorm_version=$2 AND search_projection_version=$3 FROM catalog_projection_state WHERE capability='artists'),false) AS ready)
 SELECT a.id::text,CASE WHEN readiness.ready THEN COALESCE(p.effective_display_name,a.initial_name) ELSE NULL END,
 readiness.ready AND o.redirect_artist_id IS NULL AND EXISTS(SELECT 1 FROM artist_effective_credits e
 LEFT JOIN tracks t ON t.id=e.track_id WHERE e.artist_id=a.id AND (t.source_status='present' OR (e.release_id IS NOT NULL AND EXISTS(
 SELECT 1 FROM tracks rt JOIN media rm ON rm.id=rt.medium_id WHERE rm.release_id=e.release_id AND rt.source_status='present')))),
 CASE WHEN readiness.ready THEN o.redirect_artist_id::text ELSE NULL END,a.initial_name
 FROM artists a CROSS JOIN readiness LEFT JOIN artist_profiles p ON p.artist_id=a.id AND readiness.ready
 LEFT JOIN artist_overrides o ON o.artist_id=a.id WHERE a.id=ANY($1::text[]::uuid[])`, ids, textnorm.Version, artistgraph.Version)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	infos := map[string]OperationArtist{}
	for rows.Next() {
		var info operations.ArtistInfo
		var name sql.NullString
		var initial string
		if err := rows.Scan(&info.ID, &name, &info.Visible, &info.RedirectArtistID, &initial); err != nil {
			return nil, err
		}
		info.Name = name.String
		infos[info.ID] = OperationArtist{ArtistInfo: info, InitialName: initial}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return infos, nil
}

// ArtistOperations 为艺人操作装配收藏解析和自动合并标记写入能力。
func ArtistOperations(g *ArtistGovernance, s ArtistSuppressionWriter) []operations.Kind {
	k := artistReverter{governance: g, suppressions: s}
	return []operations.Kind{ArtistMergeKind{k}, ArtistSplitKind{}, ArtistRenameKind{k}, ArtistAliasAddKind{k}, ArtistAliasRemoveKind{k}, ArtistCandidateIgnoreKind{k}}
}

type ArtistMergeKind struct{ artistReverter }
type ArtistSplitKind struct{}
type ArtistAliasAddKind struct{ artistReverter }
type ArtistAliasRemoveKind struct{ artistReverter }
type ArtistRenameKind struct{ artistReverter }
type ArtistCandidateIgnoreKind struct{ artistReverter }

func (ArtistMergeKind) Type() string           { return operations.TypeArtistMerge }
func (ArtistSplitKind) Type() string           { return operations.TypeArtistSplit }
func (ArtistAliasAddKind) Type() string        { return operations.TypeArtistAliasAdd }
func (ArtistAliasRemoveKind) Type() string     { return operations.TypeArtistAliasRemove }
func (ArtistRenameKind) Type() string          { return operations.TypeArtistRename }
func (ArtistCandidateIgnoreKind) Type() string { return operations.TypeArtistCandidateIgnore }

func (ArtistSplitKind) Revert(context.Context, *sql.Tx, string, operations.Record) (operations.Outcome, error) {
	return operations.Outcome{}, operations.Conflict("not_revertible", i18n.T("无法撤销艺人拆分。如有需要，可重新合并。", "You can't undo an artist split. You can merge the artists again if needed."))
}
func (ArtistSplitKind) Describe(ctx context.Context, q operations.Queryer, records []operations.Record) (map[string]operations.Description, error) {
	return describeArtistRecords(ctx, q, records)
}
func (artistReverter) Describe(ctx context.Context, q operations.Queryer, records []operations.Record) (map[string]operations.Description, error) {
	return describeArtistRecords(ctx, q, records)
}
