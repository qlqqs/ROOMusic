// Package reports 保存管理员可审阅的问题报告。
package reports

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/qlqq/roomusic/backend/internal/platform/diagnostics"
	"github.com/qlqq/roomusic/backend/internal/platform/egress"
)

type Service struct {
	DB         *sql.DB
	Logs       *diagnostics.LogRing
	Runtime    any
	Origins    []string
	GitHubBase string
	Egress     egress.Options
}

type Issue struct {
	Number int    `json:"number"`
	Title  string `json:"title"`
	State  string `json:"state"`
	URL    string `json:"url"`
}

type Fix struct {
	Kind     string   `json:"kind"`
	Tools    []string `json:"tools,omitempty"`
	Changes  []string `json:"changes,omitempty"`
	Steps    []string `json:"steps,omitempty"`
	Commands []string `json:"commands,omitempty"`
}

type Body struct {
	Title        string  `json:"title"`
	Version      string  `json:"version"`
	WhatHappened string  `json:"what_happened"`
	Steps        string  `json:"steps"`
	RequestID    string  `json:"request_id"`
	Diagnostics  string  `json:"diagnostics"`
	Environment  string  `json:"environment"`
	Duplicates   []Issue `json:"duplicates"`
	Fix          *Fix    `json:"fix,omitempty"`
}

const publicRow = `to_jsonb(steward_reports)-'signature'`

// 普通聊天报告按会话归属读取，调查会话由管理员共享。
const visible = `(origin='background' OR EXISTS (SELECT FROM steward_conversations c WHERE c.id=conversation_id AND (c.user_id=$2::uuid OR c.kind='diagnosis')))`

func (s *Service) Read(ctx context.Context, id, actor string) (json.RawMessage, error) {
	var row json.RawMessage
	err := s.DB.QueryRowContext(ctx, `SELECT `+publicRow+` FROM steward_reports WHERE id=$1 AND `+visible, id, actor).Scan(&row)
	return row, err
}

func (s *Service) Mark(ctx context.Context, id, actor string, opened bool) (json.RawMessage, error) {
	change := "state='closed',closed_at=coalesce(closed_at,now())"
	condition := "state IN ('ready','closed')"
	if opened {
		change = "opened_on_github_at=coalesce(opened_on_github_at,now())"
		condition += " AND verdict='bug'"
	}
	var row json.RawMessage
	err := s.DB.QueryRowContext(ctx, `UPDATE steward_reports SET `+change+` WHERE id=$1 AND `+visible+` AND `+condition+` RETURNING `+publicRow, id, actor).Scan(&row)
	return row, err
}

// 一次事务同时保留调查名额并建立会话；并发实例在同一张报告表上串行计数。
func (s *Service) Reserve(ctx context.Context, actor, version, signature string, start, end time.Time) (string, error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "LOCK TABLE steward_reports IN SHARE ROW EXCLUSIVE MODE"); err != nil {
		return "", err
	}
	var id string
	err = tx.QueryRowContext(ctx, `INSERT INTO steward_reports(origin,app_version,signature,state)
        SELECT 'background',$1,$2,'investigating' WHERE (SELECT count(*) FROM steward_reports
        WHERE origin='background' AND created_at >= $3 AND created_at < $4)<3
        ON CONFLICT (app_version,signature) DO NOTHING RETURNING id`, version, signature, start, end).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	var conversation string
	err = tx.QueryRowContext(ctx, `INSERT INTO steward_conversations(id,user_id,title,model,mode,kind)
        VALUES(gen_random_uuid(),$1,'问题调查','','assistant','diagnosis') RETURNING id`, actor).Scan(&conversation)
	if err != nil {
		return "", err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE steward_reports SET conversation_id=$2 WHERE id=$1`, id, conversation); err != nil {
		return "", err
	}
	return conversation, tx.Commit()
}
