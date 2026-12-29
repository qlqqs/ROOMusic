package zones

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"

	"github.com/qlqq/roomusic/backend/internal/zones/queue"
)

type removedZoneTracks struct {
	userID string
	state  PersistedZone
}

// RemoveTrackEntries 在调用方的事务里移除曲目，返回提交成功后发布最终队列的函数。
func (s *Service) RemoveTrackEntries(ctx context.Context, tx *sql.Tx, trackIDs []string) (func(), error) {
	// 与播放命令一致，先锁将要删除的条目，再锁所属播放区。目录事务已锁住曲目，无法再向队列加入这些曲目。
	if _, err := tx.ExecContext(ctx, `SELECT entry_id FROM playback_queue_entries
		WHERE track_id=ANY($1::uuid[]) ORDER BY zone_id,position FOR UPDATE`, trackIDs); err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT user_id,id,mode,coalesce(current_entry_id::text,''),to_json(history),to_json(shuffle_bag),
		position_seconds,position_saved_at,revision,queue_revision FROM playback_zones
		WHERE id IN (SELECT zone_id FROM playback_queue_entries WHERE track_id=ANY($1::uuid[]))
		ORDER BY id FOR UPDATE`, trackIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var changes []removedZoneTracks
	for rows.Next() {
		var change removedZoneTracks
		var history, bag []byte
		p := &change.state
		if err := rows.Scan(&change.userID, &p.ZoneID, &p.Queue.Mode, &p.Queue.CurrentEntryID, &history, &bag,
			&p.PositionSeconds, &p.PositionSavedAt, &p.Revision, &p.QueueRevision); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(history, &p.Queue.History); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(bag, &p.Queue.Bag); err != nil {
			return nil, err
		}
		changes = append(changes, change)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(changes) == 0 {
		return nil, nil
	}
	removed := make(map[string]bool, len(trackIDs))
	for _, id := range trackIDs {
		removed[id] = true
	}
	store := NewStore(tx)
	for i := range changes {
		change := &changes[i]
		state := &change.state
		before := *state
		q, err := store.queueWithoutTracks(ctx, state.ZoneID, state.Queue, removed, s.env())
		if err != nil {
			return nil, err
		}
		state.Queue = q
		if q.CurrentEntryID != before.Queue.CurrentEntryID {
			state.PositionSeconds = 0
			state.PositionSavedAt = s.Now()
		}
		state.Revision++
		state.QueueRevision++
		if err := store.writeZoneState(ctx, change.userID, before, *state, ""); err != nil {
			return nil, err
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM playback_queue_entries WHERE track_id=ANY($1::uuid[])`, trackIDs); err != nil {
		return nil, err
	}
	return func() {
		s.queuePublishMutex.Lock()
		defer s.queuePublishMutex.Unlock()
		for _, change := range changes {
			s.publishRemovedTracks(change)
		}
	}, nil
}

func (s *Store) queueWithoutTracks(ctx context.Context, zoneID string, q queue.State, removed map[string]bool, env queue.Env) (queue.State, error) {
	rows, err := s.tx.QueryContext(ctx, `SELECT entry_id,track_id FROM playback_queue_entries WHERE zone_id=$1 ORDER BY position`, zoneID)
	if err != nil {
		return q, err
	}
	defer rows.Close()
	deleted := map[string]bool{}
	for rows.Next() {
		var entry queue.Entry
		if err := rows.Scan(&entry.EntryID, &entry.TrackID); err != nil {
			return q, err
		}
		if removed[entry.TrackID] {
			deleted[entry.EntryID] = true
			if entry.EntryID != q.CurrentEntryID {
				continue
			}
		}
		q.Entries = append(q.Entries, entry)
	}
	if err := rows.Err(); err != nil {
		return q, err
	}
	q.History = slices.DeleteFunc(slices.Clone(q.History), func(id string) bool { return deleted[id] })
	q.Bag = slices.DeleteFunc(slices.Clone(q.Bag), func(id string) bool { return deleted[id] })
	// 其余待删条目已过滤，当前项只按队列命令的规则选择一次后继。
	if deleted[q.CurrentEntryID] {
		q = queue.RemoveEntry(q, q.CurrentEntryID, env).State
	}
	return q, nil
}
