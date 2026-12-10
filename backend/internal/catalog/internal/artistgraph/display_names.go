package artistgraph

// FamilyCTE 枚举指定艺人及所有重定向到该艺人的身份。
const FamilyCTE = `artist_family(id) AS (
 SELECT $1::uuid UNION SELECT o.artist_id FROM artist_overrides o JOIN artist_family f ON o.redirect_artist_id=f.id
)`

// NamesCTE 同时供名字分页和治理写入的重复校验使用。
const NamesCTE = FamilyCTE + `, selected_keys AS (
 SELECT b.key_id FROM artist_family f JOIN artist_name_bindings b ON b.artist_id=f.id
 UNION
 SELECT k.id FROM artist_family f JOIN artist_name_keys k ON k.initial_artist_id=f.id
 WHERE NOT EXISTS (SELECT FROM artist_name_bindings b WHERE b.key_id=k.id)
 UNION
 SELECT n.key_id FROM artist_effective_credits e JOIN artist_names n ON n.id=e.name_id WHERE e.artist_id=$1::uuid
 ), artist_names_selected AS (
 SELECT n.id,n.key_id,n.spelling,n.origin FROM selected_keys k JOIN artist_names n ON n.key_id=k.key_id
 UNION ALL SELECT m.id,NULL,m.name,'manual' FROM artist_manual_aliases m JOIN artist_family f ON f.id=m.artist_id
)`
