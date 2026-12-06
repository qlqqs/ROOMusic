package catalog

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/qlqq/roomusic/backend/internal/catalog/internal/releasesql"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

var ErrInvalidGroupID = errors.New("invalid release group ID")

// CurationReportMember 汇集诊断所需的目录快照，包括文件的登记根 ID、根内路径和扫描状态。
type CurationReportMember struct {
	ID, Title string
	Links     []CurationReportLink
	Attention []string
	Files     []CurationReportFile
	Evidence  ReleaseEvidence
}

type CurationReportLink struct {
	Source     string `json:"source"`
	ExternalID string `json:"external_id"`
	Method     string `json:"method"`
	Confidence string `json:"confidence"`
}

type CurationReportFile struct {
	RootID       string `json:"root_id"`
	Path         string `json:"path"`
	SourceStatus string `json:"source_status"`
}

func (s *Store) LoadCurationReportMembers(ctx context.Context, groupID string) ([]CurationReportMember, error) {
	if !uuid.Valid(groupID) {
		return nil, ErrInvalidGroupID
	}
	return browseRead(ctx, s, func(snapshot *Store) ([]CurationReportMember, error) {
		members, err := snapshot.curationReportMembers(ctx, groupID)
		if err != nil {
			return nil, err
		}
		for i := range members {
			members[i].Evidence, err = snapshot.releaseEvidence(ctx, members[i].ID)
			if err != nil {
				return nil, err
			}
		}
		return members, nil
	})
}

func (s *Store) curationReportMembers(ctx context.Context, groupID string) ([]CurationReportMember, error) {
	rows, err := s.database.QueryContext(ctx, `SELECT releases.id::text,releases.title,
		COALESCE((SELECT jsonb_agg(jsonb_build_object('source',l.source,'external_id',l.external_id,'method',l.method,'confidence',l.confidence) ORDER BY l.source,l.object_type)
			FROM external_links l WHERE l.object_type IN ('release','release_group_match') AND l.object_id=releases.id),'[]'),
		COALESCE((SELECT jsonb_agg(DISTINCT kind ORDER BY kind) FROM catalog_attention_reviews a WHERE a.release_id=releases.id AND NOT reviewed),'[]'),
		COALESCE((SELECT jsonb_agg(to_jsonb(f) ORDER BY f.root_id,f.path COLLATE "C",f.source_status) FROM (
			SELECT DISTINCT t.source_root_id::text AS root_id,COALESCE(t.cue_parent_relative_path,t.relative_path) AS path,t.source_status
			FROM media m JOIN tracks t ON t.medium_id=m.id WHERE m.release_id=releases.id) f),'[]')
		FROM `+releasesql.ReleaseSource+` WHERE releases.group_id=$1::uuid AND `+releasesql.ReleaseVisiblePredicate+` ORDER BY `+releasesql.ReleaseGroupMemberOrder, groupID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var members []CurationReportMember
	for rows.Next() {
		var m CurationReportMember
		var links, attention, files []byte
		if err := rows.Scan(&m.ID, &m.Title, &links, &attention, &files); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(links, &m.Links); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(attention, &m.Attention); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(files, &m.Files); err != nil {
			return nil, err
		}
		members = append(members, m)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(members) == 0 {
		return nil, ErrReleaseGroupNotFound
	}
	return members, nil
}
