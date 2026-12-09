package curation

import (
	"context"
	"database/sql"
	"errors"
	"slices"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

// localAlbumPeers 只接受能两两互证的一组版本。短曲表若同时符合两张互相矛盾的长曲表，就保留三个入口。
func localAlbumPeers(members []catalog.LocalAlbumMember, layouts []albumTracklist) [][]int {
	neighbors := make([][]int, len(members))
	for i, a := range members {
		for j := range i {
			b := members[j]
			if a.Group != b.Group {
				if a.PrimaryType != "" && b.PrimaryType != "" && a.PrimaryType != b.PrimaryType {
					continue
				}
				if _, ok := compareAlbumTracks(layouts[i], layouts[j]); !ok {
					continue
				}
			}
			neighbors[i] = append(neighbors[i], j)
			neighbors[j] = append(neighbors[j], i)
		}
	}
	seen := make([]bool, len(members))
	var result [][]int
	for i := range members {
		if seen[i] || len(neighbors[i]) == 0 {
			continue
		}
		cluster := []int{i}
		seen[i] = true
		for j := 0; j < len(cluster); j++ {
			for _, k := range neighbors[cluster[j]] {
				if !seen[k] {
					cluster = append(cluster, k)
					seen[k] = true
				}
			}
		}
		if slices.ContainsFunc(cluster, func(k int) bool { return len(neighbors[k]) != len(cluster)-1 }) {
			continue
		}
		slices.Sort(cluster)
		result = append(result, cluster)
	}
	return result
}

// 优先保留已有入口。同一批次遇到两个必须保留的入口或互相冲突的外部身份时跳过。
func localAlbumAnchor(members []catalog.LocalAlbumMember, cluster []int) (anchor int, ok bool) {
	anchor = cluster[0]
	external := ""
	for _, i := range cluster {
		m := members[i]
		if m.IdentityConflict || m.ExternalGroup != "" && external != "" && m.ExternalGroup != external {
			return 0, false
		}
		if m.ExternalGroup != "" {
			external = m.ExternalGroup
		}
		if m.Fixed {
			if members[anchor].Fixed && members[anchor].Group != m.Group {
				return 0, false
			}
			if !members[anchor].Fixed {
				anchor = i
			}
		} else if !members[anchor].Fixed && members[anchor].ExternalGroup == "" && m.ExternalGroup != "" {
			anchor = i
		}
	}
	return anchor, true
}

// 同时看标记的原入口和原依据发行的现入口，防止反过来移动另一版或借第三个入口重新合到一起。
func localAlbumJoinSuppressed(ctx context.Context, tx *sql.Tx, groups []string) (bool, error) {
	var suppressed bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(
 SELECT FROM curation_suppressions s JOIN releases r ON r.id=s.target_id
 LEFT JOIN operations undo ON undo.id=s.operation_id
 LEFT JOIN operations joined ON joined.id=undo.reverts_operation_id
 LEFT JOIN releases anchor ON anchor.id=nullif(coalesce(joined.after_state#>>'{local_album_evidence,anchor_release_id}',joined.after_state->>'anchor_release_id'),'')::uuid
 WHERE s.target_type='release' AND s.subject='group_join' AND r.group_id=ANY($1::uuid[])
 AND ((s.value->>'group_id'=ANY($1::uuid[]::text[]) AND s.value->>'group_id'<>r.group_id::text)
 OR (anchor.group_id=ANY($1::uuid[]) AND anchor.group_id<>r.group_id)))`, groups).Scan(&suppressed)
	return suppressed, err
}

func groupLocalAlbumEditions(ctx context.Context, tx *sql.Tx, members []catalog.LocalAlbumMember, moved *[]string) error {
	layouts := make([]albumTracklist, len(members))
	for i, m := range members {
		layouts[i] = indexAlbumTracks(m.Tracks)
	}
	scoped := Writer{matchTransaction: &stewardMatchTransaction{
		tx: tx, origin: operations.Origin{Source: "curation", Mode: "program"},
		withWriteLock: governance.CatalogWriteBatchContext(tx),
	}}
	for _, cluster := range localAlbumPeers(members, layouts) {
		anchor, ok := localAlbumAnchor(members, cluster)
		if !ok {
			continue
		}
		dest := members[anchor]
		groups := []string{dest.Group}
		for _, i := range cluster {
			if members[i].Group != dest.Group {
				groups = append(groups, members[i].Group)
			}
		}
		if len(groups) == 1 {
			continue
		}
		suppressed, err := localAlbumJoinSuppressed(ctx, tx, groups)
		if err != nil {
			return err
		}
		if suppressed {
			continue
		}
		for _, i := range cluster {
			m := members[i]
			if m.Group == dest.Group {
				continue
			}
			proof, _ := compareAlbumTracks(layouts[anchor], layouts[i])
			proof.AnchorReleaseID = dest.ID
			_, err := scoped.JoinGroup(ctx, JoinRequest{ReleaseID: m.ID, GroupID: dest.Group, localEvidence: &proof,
				Source: Source{Kind: "source", Provider: "local_tracks", BasisText: i18n.T("专辑名和艺人相同，曲目按碟号和曲序核对一致", "Album title, artist, disc numbers, and track order match.")}, Key: uuid.New()})
			var failure *operations.Failure
			if errors.As(err, &failure) && failure.Code == "nothing_to_apply" {
				continue
			}
			if err != nil {
				return err
			}
			*moved = append(*moved, m.ID)
		}
	}
	return nil
}

func reconcileLocalAlbumBucket(ctx context.Context, tx *sql.Tx, bucket string, moved *[]string) error {
	if err := governance.LockCatalogWrites(ctx, tx); err != nil {
		return err
	}
	settings, err := loadSettings(ctx, tx)
	if err != nil || !settings.Active || settings.Paused {
		return err
	}
	peers, err := catalog.LocalAlbumCandidates(ctx, tx, bucket)
	if err != nil {
		return err
	}
	// 本地核对依据整个入口运行；即使由模型整理触发，写入仍由开启程序整理的管理员授权。
	ctx = WithModelRun(ctx, nil)
	for _, members := range peers {
		if err := groupLocalAlbumEditions(ctx, tx, members, moved); err != nil {
			return err
		}
	}
	return nil
}

func refreshLocalAlbumGroups(ctx context.Context, tx *sql.Tx, ids []string, moved *[]string) error {
	if len(ids) == 0 {
		return nil
	}
	buckets, err := catalog.LocalAlbumTitleBuckets(ctx, tx, ids, "")
	if err != nil {
		return err
	}
	for _, bucket := range buckets {
		if err := reconcileLocalAlbumBucket(ctx, tx, bucket, moved); err != nil {
			return err
		}
	}
	return nil
}

func (w *Writer) RefreshReleaseLocalAlbumGroups(ctx context.Context, id string) error {
	return w.RefreshLocalAlbumGroups(ctx, []string{id})
}

func (w *Writer) RefreshLocalAlbumGroups(ctx context.Context, ids []string) error {
	tx, err := w.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	ctx = governance.CatalogWriteBatchContext(tx)(ctx)
	var moved []string
	if err := refreshLocalAlbumGroups(ctx, tx, ids, &moved); err != nil {
		return err
	}
	return w.commitProjectionChanges(tx, moved)
}

// ReconcileLocalAlbumGroups 启动和巡检时核对现有收藏；每个同名桶独立提交，下一次可接着处理。
func (w *Writer) ReconcileLocalAlbumGroups(ctx context.Context) error {
	after := ""
	for {
		buckets, err := catalog.LocalAlbumTitleBuckets(ctx, w.db, nil, after)
		if err != nil || len(buckets) == 0 {
			return err
		}
		for _, bucket := range buckets {
			tx, err := w.db.BeginTx(ctx, nil)
			if err != nil {
				return err
			}
			var moved []string
			bucketCtx := governance.CatalogWriteBatchContext(tx)(ctx)
			if err = reconcileLocalAlbumBucket(bucketCtx, tx, bucket, &moved); err != nil {
				tx.Rollback()
				return err
			}
			if err = w.commitProjectionChanges(tx, moved); err != nil {
				return err
			}
		}
		after = buckets[len(buckets)-1]
	}
}
