package artistgraph

const ArtistFieldsScope = `release_id=ANY($1::uuid[]) AND
 ((track_id IS NULL AND field='album_artist') OR (track_id IS NOT NULL AND field='artist'))`

// 逐字核准的拆分沿用本地署名；主署名的事实层由当前取值行决定。
const RoutedArtistCreditsCTE = `, facts AS (
 SELECT c.id,c.release_id,c.track_id,c.role,c.name_id,c.position,c.layer,c.release_id AS owner_release_id
 FROM artist_credits c WHERE c.release_id=ANY($1::uuid[])
 UNION ALL
 SELECT c.id,c.release_id,c.track_id,c.role,c.name_id,c.position,c.layer,m.release_id
 FROM media m JOIN tracks t ON t.medium_id=m.id JOIN artist_credits c ON c.track_id=t.id
 WHERE m.release_id=ANY($1::uuid[])
 ), scoped AS (
 SELECT c.* FROM facts c LEFT JOIN selected f
 ON f.release_id=c.owner_release_id AND f.track_id IS NOT DISTINCT FROM c.track_id
 WHERE c.layer=CASE
 WHEN c.track_id IS NOT NULL AND c.role<>'track_artist' THEN 'scan'
 WHEN f.layer='manual' THEN 'correction'
 WHEN f.layer IN ('model','external') OR EXISTS (SELECT FROM release_match_credit_parts p
 WHERE p.release_id=c.owner_release_id AND p.track_id IS NOT DISTINCT FROM c.track_id AND p.role=c.role)
 THEN 'auto' ELSE 'scan' END
 ), routed AS (
 SELECT c.*,n.spelling,coalesce(o.redirect_artist_id,route.artist_id) AS artist_id
 FROM scoped c JOIN artist_names n ON n.id=c.name_id JOIN artist_name_keys k ON k.id=n.key_id
 LEFT JOIN artist_assignment_overrides ot ON ot.track_id=c.track_id AND ot.key_id=k.id
 LEFT JOIN artist_assignment_overrides ore ON ore.release_id=c.owner_release_id AND ore.key_id=k.id
 LEFT JOIN artist_name_bindings b ON b.key_id=k.id
 CROSS JOIN LATERAL(SELECT coalesce(ot.artist_id,ore.artist_id,b.artist_id,k.initial_artist_id) AS artist_id) route
 LEFT JOIN artist_overrides o ON o.artist_id=route.artist_id
 )`

const shownArtistCreditsCTE = `selected AS (SELECT * FROM catalog_field_layers WHERE shown AND ` + ArtistFieldsScope + `)` + RoutedArtistCreditsCTE
