package artistgraph

// FamilyCTE 枚举指定艺人及所有重定向到该艺人的身份。
const FamilyCTE = `artist_family(id) AS (
 SELECT $1::uuid UNION SELECT o.artist_id FROM artist_overrides o JOIN artist_family f ON o.redirect_artist_id=f.id
)`

// NamesCTE 同时供名字分页和治理写入的重复校验使用。
const NamesCTE = FamilyCTE + `, artist_names_selected AS (
 SELECT n.id,n.key_id,n.spelling,n.origin FROM artist_names n JOIN artist_name_keys k ON k.id=n.key_id
 LEFT JOIN artist_name_bindings b ON b.key_id=k.id
 WHERE COALESCE(b.artist_id,k.initial_artist_id) IN (SELECT id FROM artist_family)
 OR EXISTS (SELECT 1 FROM artist_effective_credits e JOIN artist_names en ON en.id=e.name_id WHERE e.artist_id=$1::uuid AND en.key_id=n.key_id)
 UNION ALL SELECT m.id,NULL,m.name,'manual' FROM artist_manual_aliases m JOIN artist_family f ON f.id=m.artist_id
)`
