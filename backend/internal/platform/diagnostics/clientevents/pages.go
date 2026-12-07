package clientevents

import (
	"context"
	"database/sql"
	"net/url"
	"slices"
	"sync"
	"time"
)

type pageOwner struct{ userID, pageID string }

// connection 是页面的一条推送通道，现场检查的指令经它写进播放事件流。
type connection struct{ commands chan []byte }

// Pages 关联数据库中的页面元数据、当前进程的推送通道和等待中的现场检查。
type Pages struct {
	db          *sql.DB
	build       string
	mu          sync.Mutex
	connections map[pageOwner][]*connection
	waiting     map[string]*waiter
}

func NewPages(db *sql.DB, build string) *Pages {
	return &Pages{db: db, build: build, connections: make(map[pageOwner][]*connection), waiting: make(map[string]*waiter)}
}

// Connect 登记页面的推送通道；页面编号不合格时不登记，返回的通道为 nil。
func (p *Pages) Connect(userID, pageID string) (<-chan []byte, func()) {
	if !ValidPageID(pageID) {
		return nil, func() {}
	}
	key := pageOwner{userID, pageID}
	conn := &connection{commands: make(chan []byte, 4)}
	p.mu.Lock()
	p.connections[key] = append(p.connections[key], conn)
	p.mu.Unlock()
	return conn.commands, func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		remaining := slices.DeleteFunc(p.connections[key], func(c *connection) bool { return c == conn })
		if len(remaining) == 0 {
			delete(p.connections, key)
		} else {
			p.connections[key] = remaining
		}
	}
}

func (p *Pages) online(key pageOwner) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.connections[key]) > 0
}

type PageInfo struct {
	PageID          string    `json:"page_id"`
	UserID          string    `json:"user_id"`
	Username        string    `json:"username"`
	Route           string    `json:"route"`
	FrontendBuild   string    `json:"frontend_build"`
	FrontendCurrent bool      `json:"frontend_current"`
	Probeable       bool      `json:"probeable"`
	StartedAt       time.Time `json:"started_at"`
	LastSeenAt      time.Time `json:"last_seen_at"`
}

func (p *Pages) List(ctx context.Context, user string, onlineOnly bool) ([]PageInfo, error) {
	rows, err := p.db.QueryContext(ctx, `
		SELECT p.page_id, p.user_id, u.username, p.frontend_build, p.started_at, p.last_seen_at,
		       COALESCE(CASE WHEN p.environment->>'url' LIKE '/%' THEN p.environment->>'url' END, (
		         SELECT e.route FROM client_diagnostic_events e
		         WHERE e.page_id = p.page_id AND e.kind NOT IN ('request_summary','dropped')
		         ORDER BY e.occurred_at DESC, e.id DESC LIMIT 1
		       ), '')
		FROM client_diagnostic_pages p JOIN users u ON u.id=p.user_id
		WHERE $1='' OR u.username=$1 OR u.id::text=$1
		ORDER BY p.last_seen_at DESC, p.page_id`, user)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	pages := make([]PageInfo, 0)
	for rows.Next() {
		var page PageInfo
		var route string
		if err := rows.Scan(&page.PageID, &page.UserID, &page.Username, &page.FrontendBuild, &page.StartedAt, &page.LastSeenAt, &route); err != nil {
			return nil, err
		}
		if u, err := url.Parse(route); err == nil && u.Path != "" {
			page.Route = u.EscapedPath()
		}
		page.FrontendCurrent = p.build != "" && page.FrontendBuild == p.build
		page.Probeable = p.online(pageOwner{page.UserID, page.PageID})
		if !onlineOnly || page.Probeable {
			pages = append(pages, page)
		}
	}
	return pages, rows.Err()
}
