package program

// 与前端 matchCandidateDecoder 的条数上限对应。
const conflictCandidateLimit = 50

func conflictDisplayCandidates(rows []Candidate) []Candidate {
	groups := make(map[string][]Candidate)
	var order []string
	for _, row := range rows {
		id := row.ReleaseGroupID
		if len(groups[id]) == 0 {
			order = append(order, id)
		}
		groups[id] = append(groups[id], row)
	}
	limit := min(conflictCandidateLimit, len(rows))
	if len(order) < 2 {
		return rows[:limit]
	}
	out := make([]Candidate, 0, limit)
	for len(out) < limit {
		for _, id := range order {
			if group := groups[id]; len(group) > 0 {
				out = append(out, group[0])
				groups[id] = group[1:]
				if len(out) == limit {
					break
				}
			}
		}
	}
	return out
}
