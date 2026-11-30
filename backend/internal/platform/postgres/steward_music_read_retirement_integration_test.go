package postgres

import (
	"testing"

	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/migrations"
)

func TestPostgreSQLStewardMusicReadRetirement(t *testing.T) {
	available, err := loadMigrations(migrations.Files)
	if err != nil {
		t.Fatal(err)
	}
	old, current := migrationPrefix(available, 141), migrationPrefix(available, 142)
	db := openMigrationTestDatabase(t)
	rollbackApply(t, db, old)
	userID := uuid.New()
	rollbackExec(t, db, `INSERT INTO users(id,username,password_hash,role) VALUES($1,'synthetic-steward','synthetic','user')`, userID)

	const (
		pending   = `{"code":"musicbrainz_retry_pending","retry_at":"2026-12-01T00:00:00Z"}`
		stopped   = `{"code":"source_unavailable","message":"这次查询没查完，需要时可以再查。"}`
		published = `{"retried":true,"results":[{"title":"已读资料"}]}`
		preview   = `{"retried":true,"preview":"已查回的曲表片段"}`
		missing   = `{"code":"not_found","message":"来源没有这条记录"}`
	)
	rows := []struct {
		name, ready, wantCode, wantOutput string
		published, claimed, truncated     bool
		summarized                        bool
		callID, resultID, boundaryID      string
	}{
		{name: "等待首次补查", wantCode: "source_unavailable", wantOutput: stopped, summarized: true},
		{name: "已领取", claimed: true, wantCode: "source_unavailable", wantOutput: stopped},
		{name: "暂存了再次限流", ready: `{"Status":"failed","RetryAt":"2026-12-01T00:00:00Z","WaitedForQuota":true,"ErrorCode":"musicbrainz_retry_pending","Output":` + pending + `}`,
			wantCode: "source_unavailable", wantOutput: stopped},
		{name: "查回了截断的曲表", ready: `{"Status":"succeeded","RetryAt":null,"ErrorCode":null,"Truncated":true,"Output":` + preview + `}`,
			wantOutput: preview, truncated: true, summarized: true},
		{name: "来源已经确认不存在", ready: `{"Status":"failed","RetryAt":null,"ErrorCode":"not_found","Output":` + missing + `}`,
			wantCode: "not_found", wantOutput: missing},
		{name: "早已发布的结果", published: true, wantOutput: published, summarized: true},
	}
	for i := range rows {
		row := &rows[i]
		conversationID, assistantID := uuid.New(), uuid.New()
		row.callID, row.resultID, row.boundaryID = uuid.New(), uuid.New(), assistantID
		if row.summarized {
			row.boundaryID = row.resultID
		}
		status, output, code := "failed", pending, "musicbrainz_retry_pending"
		if row.published {
			status, output, code = "succeeded", published, ""
		}
		rollbackExec(t, db, `INSERT INTO steward_conversations(id,user_id,title,model,summary,summary_through_message_id,summary_updated_at)
			VALUES($1,$2,$3,'synthetic','原摘要',$4,now())`, conversationID, userID, row.name, row.boundaryID)
		rollbackExec(t, db, `INSERT INTO steward_messages(id,conversation_id,sequence,role,content)
			VALUES($1,$2,1,'assistant','{}'),($3,$2,2,'tool',json_build_object('role','tool','content',json_build_array(
				json_build_object('type','tool_result','tool_result',json_build_object('call_id','查版本','content',$4::text,'is_error',$5::boolean))),
				'source',json_build_object('name','search_music_metadata','truncated',false,'untrusted',true)))`,
			assistantID, conversationID, row.resultID, output, !row.published)
		rollbackExec(t, db, `INSERT INTO steward_tool_calls(id,message_id,position,tool_name,input,untrusted,status,output,error_code,duration_ms)
			VALUES($1,$2,0,'search_music_metadata','{"entity":"release","query":"合成曲名"}',true,$3,$4,NULLIF($5,''),45000)`,
			row.callID, assistantID, status, output, code)
		if !row.published {
			rollbackExec(t, db, `INSERT INTO steward_music_read_retries(tool_call_id,result_message_id,due_at,ready_result,claim_id)
				VALUES($1,$2,now(),NULLIF($3,'')::json,CASE WHEN $4 THEN gen_random_uuid() END)`, row.callID, row.resultID, row.ready, row.claimed)
		}
	}

	assertHistory := func() {
		t.Helper()
		for _, row := range rows {
			var toolOK, messageOK, summaryOK bool
			err := db.QueryRowContext(t.Context(), `SELECT
				t.input::jsonb='{"entity":"release","query":"合成曲名"}' AND t.duration_ms=45000 AND t.untrusted
					AND t.status=CASE WHEN $3='' THEN 'succeeded' ELSE 'failed' END AND t.error_code IS NOT DISTINCT FROM NULLIF($3,'')
					AND t.output::jsonb=$4::jsonb AND t.truncated=$5,
				m.content #>> '{content,0,tool_result,content}'=t.output::text
					AND (m.content #>> '{content,0,tool_result,is_error}')::boolean=($3<>'')
					AND m.content #>> '{content,0,tool_result,call_id}'='查版本'
					AND m.content #>> '{source,name}'=t.tool_name AND m.content #>> '{source,untrusted}'='true'
					AND (m.content #>> '{source,truncated}')::boolean=$5,
				CASE WHEN $6 THEN c.summary='' AND c.summary_through_message_id IS NULL AND c.summary_updated_at IS NULL
					ELSE c.summary='原摘要' AND c.summary_through_message_id=$7 AND c.summary_updated_at IS NOT NULL END
				FROM steward_tool_calls t JOIN steward_messages m ON m.id=$2
				JOIN steward_conversations c ON c.id=m.conversation_id WHERE t.id=$1`,
				row.callID, row.resultID, row.wantCode, row.wantOutput, row.truncated, row.summarized && !row.published, row.boundaryID).
				Scan(&toolOK, &messageOK, &summaryOK)
			if err != nil || !toolOK || !messageOK || !summaryOK {
				t.Fatalf("%s：工具结果 %t，消息 %t，摘要 %t，错误 %v", row.name, toolOK, messageOK, summaryOK, err)
			}
		}
	}
	rollbackApply(t, db, current)
	var removed bool
	if err := db.QueryRowContext(t.Context(), `SELECT to_regclass('steward_music_read_retries') IS NULL`).Scan(&removed); err != nil || !removed {
		t.Fatalf("升级后补查表已移除 %t，错误 %v", removed, err)
	}
	assertHistory()
	rollbackApply(t, db, old)
	var queued int
	if err := db.QueryRowContext(t.Context(), `SELECT count(*) FROM steward_music_read_retries`).Scan(&queued); err != nil || queued != 0 {
		t.Fatalf("降级后排队数 %d，错误 %v", queued, err)
	}
	assertHistory()
}
