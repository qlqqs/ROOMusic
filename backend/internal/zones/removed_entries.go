package zones

import "slices"

// publishRemovedTracks 只向已加载的播放区发布。修订号避免较晚执行的旧回调覆盖已经生效的新队列。
func (s *Service) publishRemovedTracks(change removedZoneTracks) {
	s.mu.Lock()
	u := s.users[change.userID]
	s.mu.Unlock()
	if u == nil {
		return
	}
	u.mu.RLock()
	defer u.mu.RUnlock()
	state := change.state
	z := u.zones[state.ZoneID]
	if z == nil {
		return
	}
	z.dispatch.Lock()
	defer z.dispatch.Unlock()
	z.mu.Lock()
	defer z.mu.Unlock()
	if z.persisted.QueueRevision > state.QueueRevision || z.persisted.QueueRevision == state.QueueRevision && z.persisted.Revision >= state.Revision {
		return
	}
	currentChanged := z.persisted.Queue.CurrentEntryID != state.Queue.CurrentEntryID
	plan := commandPlan{persisted: z.persisted, change: &QueueChange{Kind: "reload", QueueRevision: state.QueueRevision}}
	plan.persisted.Queue = state.Queue
	plan.persisted.QueueRevision = state.QueueRevision
	plan.persisted.Revision = state.Revision
	plan.persisted.PositionSeconds = state.PositionSeconds
	plan.persisted.PositionSavedAt = state.PositionSavedAt
	entries := make(map[string]bool, len(state.Queue.Entries))
	for _, entry := range state.Queue.Entries {
		entries[entry.EntryID] = true
	}
	z.failures = slices.DeleteFunc(z.failures, func(f Failure) bool { return !entries[f.EntryID] })
	if z.visit != nil && !entries[z.visit.entryID] {
		z.visit = nil
	}
	tracks, err := s.loadSummaries(s.ctx, state.Queue.Entries)
	if err != nil {
		s.reportAsync("remove_library_root_summaries", change.userID, state.ZoneID, err)
		tracks = z.cursorTracks
	}
	if err := s.planRemovedEntry(z, &plan, currentChanged); err != nil {
		plan.pause = true
	}
	s.applyCommandPlan(change.userID, z, Command{}, plan, tracks, s.Now())
	s.publishQueue(change.userID, state.ZoneID, plan.change)
	s.publishZone(change.userID, s.zoneOf(z, tracks))
}

// planRemovedEntry 为队列命令和目录移除安排后继曲目的播放。
func (s *Service) planRemovedEntry(z *zoneRuntime, p *commandPlan, currentRemoved bool) error {
	if !currentRemoved {
		p.notify = true
		return nil
	}
	p.close = true
	if z.intent == "play" && p.persisted.Queue.CurrentEntryID != "" {
		if err := s.startAllowed(z); err != nil {
			return err
		}
		p.start, p.open, p.newVisit = true, true, true
	} else {
		p.pause = true
	}
	return nil
}
