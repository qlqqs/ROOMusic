package operations

// HandledBySQL 从别名 o 的操作记录投影处理者。早期网页操作的 origin 为空。
const HandledBySQL = `jsonb_build_object(
 'kind',CASE WHEN coalesce(o.origin->>'source','web')='web' THEN 'user'
             WHEN o.origin->>'source' IN ('chat','mcp') THEN 'steward'
             WHEN o.origin @> '{"source":"curation","provider_kind":"model"}' THEN 'model' ELSE 'program' END,
 'user',CASE WHEN coalesce(o.origin->>'source','web')='web' THEN
   (SELECT jsonb_build_object('id',u.id,'username',u.username) FROM users u WHERE u.id=o.actor_id) END,
 'model',CASE WHEN o.origin @> '{"source":"curation","provider_kind":"model"}' THEN o.origin->>'provider' END)`
