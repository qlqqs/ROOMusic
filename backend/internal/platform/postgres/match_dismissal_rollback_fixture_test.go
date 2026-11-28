package postgres

const matchDismissalRollbackBaseline = `
 INSERT INTO curation_release_match_results(release_id,source,status,checked_at,reason,conflicts,snapshot_id)
 VALUES('e1130000-0000-4000-8000-000000000002','musicbrainz','conflict','2026-01-02T00:00:00Z',
 'ambiguous_editions',ARRAY['ambiguous_editions'],'e1260000-0000-4000-8000-000000000001');
 INSERT INTO steward_conversations(id,user_id,title,model,mode)
 VALUES('f1260000-0000-4000-8000-000000000001','f1130000-0000-4000-8000-000000000001','合成冲突处理方案','synthetic','steward');
 INSERT INTO steward_messages(id,conversation_id,sequence,role,content)
 VALUES('f1260000-0000-4000-8000-000000000002','f1260000-0000-4000-8000-000000000001',1,'assistant','{}');
 INSERT INTO steward_tool_calls(id,message_id,position,tool_name,input,status)
 VALUES('f1260000-0000-4000-8000-000000000003','f1260000-0000-4000-8000-000000000002',0,'api_dismiss_match_conflict','{}','succeeded');
 INSERT INTO steward_plans(id,conversation_id,user_id,digest,expires_at,status)
 VALUES('f1260000-0000-4000-8000-000000000004','f1260000-0000-4000-8000-000000000001',
 'f1130000-0000-4000-8000-000000000001','fixture',now()+interval '1 day','applied');
 INSERT INTO steward_plan_items(id,plan_id,tool_call_id,position,tool_name,input,preview,revertible,idempotency_key,decision)
 SELECT 'f1260000-0000-4000-8000-000000000005','f1260000-0000-4000-8000-000000000004',id,0,tool_name,input,'{}',true,idempotency_key,'accepted'
 FROM steward_tool_calls WHERE id='f1260000-0000-4000-8000-000000000003';`

const matchDismissalRollbackFixture = `
 INSERT INTO operations(id,actor_id,operation_type,target_type,target_id,idempotency_key,fingerprint,expected_revision,result_revision,before_state,after_state,response,request_id)
 SELECT fixture.id::uuid,'f1130000-0000-4000-8000-000000000001','curation_match_dismissal','release',
 'e1130000-0000-4000-8000-000000000002',gen_random_uuid(),'fixture',1,2,'{}','{}','{}','fixture'
 FROM (VALUES ('d1260000-0000-4000-8000-000000000001'),('d1260000-0000-4000-8000-000000000002')) AS fixture(id);
 INSERT INTO operations(id,actor_id,operation_type,target_type,target_id,idempotency_key,fingerprint,expected_revision,result_revision,before_state,after_state,response,request_id,reverts_operation_id)
 SELECT 'd1260000-0000-4000-8000-000000000003',actor_id,'revert',target_type,target_id,gen_random_uuid(),'undo',2,3,'{}','{}','{}','fixture',id
 FROM operations WHERE id='d1260000-0000-4000-8000-000000000001';
 INSERT INTO curation_match_dismissals(release_id,source,file_digest,snapshot_id,reason,operation_id)
 SELECT release_id,source,curation_release_file_digest(release_id),snapshot_id,'合成不对应理由','d1260000-0000-4000-8000-000000000002'
 FROM curation_release_match_results WHERE release_id='e1130000-0000-4000-8000-000000000002';
 UPDATE steward_plan_items SET operation_id='d1260000-0000-4000-8000-000000000002' WHERE id='f1260000-0000-4000-8000-000000000005';`
