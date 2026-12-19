package runtime

import (
	"context"
	"encoding/json"

	"github.com/qlqq/roomusic/backend/internal/steward/provider"
)

// BackgroundClaims 在独立审查续作时读取原始模型输入绑定的摘要。
func (s *Store) BackgroundClaims(ctx context.Context, userID, conversationID string) (map[string]string, error) {
	var raw []byte
	err := s.db.QueryRowContext(ctx, `SELECT COALESCE(m.content->'background_claims','{}'::json)
 FROM steward_messages m JOIN steward_conversations c ON c.id=m.conversation_id
 WHERE c.id=$1 AND c.user_id=$2 AND c.kind='curation' AND m.role='user' ORDER BY m.sequence DESC LIMIT 1`, conversationID, userID).Scan(&raw)
	if err != nil {
		return nil, err
	}
	var digests map[string]string
	err = json.Unmarshal(raw, &digests)
	return digests, err
}

// BackgroundPage 只核实指定项本轮取得的网页。补全介绍要求搜索命中或成功读取，认人要求搜索命中或原生引用。
func (s *Store) BackgroundPage(ctx context.Context, userID, conversationID, itemID, url string, description bool) (bool, string, bool, error) {
	detail, err := s.GetConversation(ctx, userID, conversationID)
	if err != nil {
		return false, "", false, err
	}
	var searched, fetched, cited bool
	var text string
	for i := len(detail.Messages) - 1; i >= 0; i-- {
		msg := detail.Messages[i]
		var content messageContent
		if err := json.Unmarshal(msg.Content, &content); err != nil {
			return false, "", false, err
		}
		if content.Role == provider.RoleUser {
			seen := searched || cited
			if description {
				seen = searched || fetched
			}
			return seen && content.BackgroundItemID == itemID, text, fetched, nil
		}
		for _, citation := range content.Citations {
			cited = cited || citation.URL == url
		}
		for _, search := range content.Searches {
			for _, result := range search.Results {
				searched = searched || result.URL == url
			}
		}
		for _, call := range msg.ToolCalls {
			if call.Status != "succeeded" {
				continue
			}
			if call.Truncated {
				if description && call.Name == "fetch_page" {
					var in struct{ URL string }
					if err := json.Unmarshal(call.Input, &in); err != nil {
						return false, "", false, err
					}
					fetched = fetched || in.URL == url
				}
				continue
			}
			switch call.Name {
			case "web_search":
				var out struct{ Results []struct{ URL string } }
				if err := json.Unmarshal(call.Output, &out); err != nil {
					return false, "", false, err
				}
				for _, result := range out.Results {
					searched = searched || result.URL == url
				}
			case "fetch_page":
				var out struct{ URL, Text string }
				if err := json.Unmarshal(call.Output, &out); err != nil {
					return false, "", false, err
				}
				if out.URL == url && text == "" {
					text = out.Text
					fetched = true
				}
			}
		}
	}
	return false, "", false, nil
}
