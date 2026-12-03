package runtime

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/steward/provider"
)

const wantChatReferences = "\n\n回复里提到曲库中的专辑、版本、曲目、艺人或歌单时，写成站内引用，界面会显示成带封面的标签：[名字](roomusic:album/group_id)、[名字](roomusic:release/release_id)、[名字](roomusic:track/track_id)、[名字](roomusic:artist/artist_id)、[名字](roomusic:playlist/playlist_id)；ID 照抄工具结果里对应字段的值，拿不准就只写名字。列举几个对象时用列表，每项只写一个引用时界面会排成卡片；某项需要附带说明就写在引用后面，这时显示为普通列表。提到 MusicBrainz 发行时写成 [标题](https://musicbrainz.org/release/MBID)。"

func TestRunSystemPromptDisplayName(t *testing.T) {
	for _, tc := range []struct {
		name, displayName, suffix string
	}{
		{"named", "小曲", "用户称呼你为「小曲」。"},
		{"filtered", "「小\r\n曲」\n「」", "用户称呼你为「小曲」。"},
		{"empty", "", ""},
		{"filtered_empty", "\r\n「」\n", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := &memoryRunStore{}
			p := &fakeProvider{next: func(_ context.Context, step int, request provider.Request) ([]provider.Event, error) {
				if want := systemPrompt + tc.suffix + chatReplyStyle + "曲库修改直接调用对应的修改工具，不要先用文字征求确认。调用后系统会自动把它整理成方案，等用户在界面上确认后才执行；本会话已获用户免确认的工具会直接执行。" + wantChatReferences; request.System != want {
					t.Errorf("第 %d 步系统提示词=%q，期望=%q", step, request.System, want)
				}
				if step == 1 {
					return []provider.Event{modelCall("lookup", `{"query":"合成查询"}`), modelDone(provider.FinishToolCalls)}, nil
				}
				return []provider.Event{modelDone(provider.FinishNormal)}, nil
			}}
			params := runParams(p)
			params.DisplayName = tc.displayName
			runner := NewRunner(store, runtimeRegistry(t), slog.New(slog.NewTextHandler(io.Discard, nil)))
			if err := runner.Run(context.Background(), params, func(Event) {}); err != nil {
				t.Fatal(err)
			}
			if len(p.requests) != 2 {
				t.Fatalf("未完成工具调用后的模型请求：%d", len(p.requests))
			}
			assertReleased(t, store, p)
		})
	}
}

func TestMainRequestReferenceInstructions(t *testing.T) {
	params := RunParams{DisplayName: "小曲"}
	for _, mode := range []string{"assistant", "steward", "operator"} {
		t.Run(mode, func(t *testing.T) {
			prompt := mainRequest(params, mode, "", nil, nil).System
			if !strings.HasSuffix(prompt, wantChatReferences) || strings.Count(prompt, wantChatReferences) != 1 {
				t.Errorf("交互提示应以一段固定引用说明结尾：%q", prompt)
			}
		})
	}
	t.Run("background", func(t *testing.T) {
		params := params
		params.Background = true
		prompt := mainRequest(params, "operator", "", nil, nil).System
		if want := systemPrompt + "用户称呼你为「小曲」。"; prompt != want {
			t.Errorf("后台提示应只使用带称呼的基础提示，实际 %q，期望 %q", prompt, want)
		}
	})
}
