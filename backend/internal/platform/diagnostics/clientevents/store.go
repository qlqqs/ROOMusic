package clientevents

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/qlqq/roomusic/backend/internal/platform/buildinfo"
)

// 能进日志的请求编号：前端 newRequestId 的 web- 格式与后端中间件生成的 req- 格式，其余视为不可信文本不进日志。
var loggedRequestID = regexp.MustCompile(`^(web-[0-9a-f]{16}|req-[0-9]{1,20})$`)

// Service 校验、屏蔽并保存页面上传的诊断记录。
type Service struct {
	db     *sql.DB
	logger *slog.Logger
}

func New(db *sql.DB, logger *slog.Logger) *Service {
	return &Service{db: db, logger: logger}
}

func (s *Service) Record(ctx context.Context, userID string, originTrusted bool, batch Batch) error {
	now := time.Now().UTC()
	batch.Events = slices.Clone(batch.Events)
	warn, err := s.prepare(&batch, now)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return err
	}
	defer tx.Rollback()

	admitted, err := withinQuota(ctx, tx, userID, len(batch.Events), now)
	if err != nil {
		return err
	}
	if err := storePage(ctx, tx, batch.Page, userID, originTrusted, now); err != nil {
		return inputError(err)
	}
	if admitted {
		err = storeEvents(ctx, tx, batch.Events, userID, batch.Page.PageID, now)
	} else {
		err = recordDropped(ctx, tx, userID, batch.Page.PageID, len(batch.Events), now)
	}
	if err != nil {
		return inputError(err)
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if admitted {
		for i, report := range warn {
			if report {
				e := batch.Events[i]
				attrs := []any{"event", "client.event.reported", "module", "frontend", "kind", e.Kind, "user_id", userID, "page_id", batch.Page.PageID}
				if e.Status != nil {
					attrs = append(attrs, "status", int(*e.Status))
				}
				if e.RequestID != nil && loggedRequestID.MatchString(*e.RequestID) {
					attrs = append(attrs, "request_id", *e.RequestID)
				}
				s.logger.WarnContext(ctx, "client event reported", attrs...)
			}
		}
	}
	return nil
}

// PostgreSQL 的 JSONB 与文本不能表示 NUL，numeric 也有精度范围。
func inputError(err error) error {
	var state interface{ SQLState() string }
	if errors.As(err, &state) && strings.HasPrefix(state.SQLState(), "22") {
		return ErrInvalid
	}
	return err
}

func storePage(ctx context.Context, tx *sql.Tx, p Page, userID string, originTrusted bool, received time.Time) error {
	result, err := tx.ExecContext(ctx, `INSERT INTO client_diagnostic_pages AS current
		(page_id,user_id,started_at,last_seen_at,frontend_build,backend_version,user_agent,origin,origin_trusted,environment)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)
		ON CONFLICT (page_id) DO UPDATE SET
			last_seen_at=EXCLUDED.last_seen_at,
			frontend_build=EXCLUDED.frontend_build,backend_version=EXCLUDED.backend_version,
			user_agent=EXCLUDED.user_agent,origin=EXCLUDED.origin,origin_trusted=EXCLUDED.origin_trusted,
			environment=EXCLUDED.environment
		WHERE current.user_id=EXCLUDED.user_id AND current.last_seen_at<=EXCLUDED.last_seen_at`,
		p.PageID, userID, p.StartedAt, received, *p.FrontendBuild, buildinfo.Current().Version, *p.UserAgent, p.Origin, originTrusted, string(p.Environment))
	if err != nil {
		return err
	}
	updated, err := result.RowsAffected()
	if err != nil || updated != 0 {
		return err
	}
	// 较早收到的同页批次仍可入库，但不能覆盖较新批次的页面环境。
	var owner string
	if err := tx.QueryRowContext(ctx, `SELECT user_id FROM client_diagnostic_pages WHERE page_id=$1`, p.PageID).Scan(&owner); err != nil {
		return err
	}
	if owner != userID {
		return ErrInvalid
	}
	return nil
}

func storeEvents(ctx context.Context, tx *sql.Tx, events []Event, userID, pageID string, received time.Time) error {
	raw, err := json.Marshal(events)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO client_diagnostic_events
		(page_id,user_id,occurred_at,received_at,kind,route,request_id,status,data)
		SELECT $1,$2,event.occurred_at,$3,event.kind,event.route,event.request_id,event.status,event.data
		FROM jsonb_to_recordset($4::jsonb) AS event(
			occurred_at timestamptz,kind text,route text,request_id text,status integer,data jsonb)`,
		pageID, userID, received, string(raw))
	return err
}
