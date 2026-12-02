package catalog

import "context"

// PersonalTargetKind 将客户端给出的稳定身份映射到个人关系的目标类型，未知身份返回空串。
func (s *Store) PersonalTargetKind(ctx context.Context, id string) (string, error) {
	kinds, err := s.PersonalTargetKinds(ctx, []string{id})
	return kinds[id], err
}

func (s *Store) PersonalTargetKinds(ctx context.Context, ids []string) (map[string]string, error) {
	rows, err := s.database.QueryContext(ctx, `SELECT value,CASE
		WHEN EXISTS (SELECT FROM tracks WHERE id=value::uuid) THEN 'track'
		WHEN EXISTS (SELECT FROM release_groups WHERE id=value::uuid) THEN 'album'
		WHEN EXISTS (SELECT FROM artists WHERE id=value::uuid) THEN 'artist'
		ELSE '' END FROM unnest($1::text[]) AS targets(value)`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	kinds := make(map[string]string, len(ids))
	for rows.Next() {
		var id, kind string
		if err := rows.Scan(&id, &kind); err != nil {
			return nil, err
		}
		kinds[id] = kind
	}
	return kinds, rows.Err()
}
