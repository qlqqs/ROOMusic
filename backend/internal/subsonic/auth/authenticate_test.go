package auth

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/subsonic/protocol"
	"golang.org/x/crypto/bcrypt"
)

// authFakeDriver 只回答 p 方式认证用到的两条查询：兼容接口开关与按用户名读用户。
// 读用户的查询计数，gate 非 nil 时阻塞到 gate 关闭，用来让并发请求在核对途中重叠。
type authFakeDriver struct {
	hash       string
	userReads  *atomic.Int32
	gate       chan struct{}
	gateActive *atomic.Bool
}

func (d authFakeDriver) Open(string) (driver.Conn, error) { return authFakeConn{d}, nil }

type authFakeConn struct{ authFakeDriver }

func (authFakeConn) Prepare(string) (driver.Stmt, error) { return nil, errors.New("unused") }
func (authFakeConn) Close() error                        { return nil }
func (authFakeConn) Begin() (driver.Tx, error)           { return nil, errors.New("unused") }
func (c authFakeConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	switch {
	case strings.Contains(query, "FROM subsonic_settings"):
		return &authFakeRows{columns: []string{"subsonic_enabled"}, row: []driver.Value{true}}, nil
	case strings.Contains(query, "FROM users WHERE username=$1"):
		c.userReads.Add(1)
		if c.gateActive.Load() {
			select {
			case <-c.gate:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		if args[0].Value != "member" {
			return &authFakeRows{columns: []string{"id", "password_hash", "role", "locale"}}, nil
		}
		return &authFakeRows{columns: []string{"id", "password_hash", "role", "locale"},
			row: []driver.Value{"00000000-0000-0000-0000-000000000001", c.hash, "user", "zh-CN"}}, nil
	}
	return nil, fmt.Errorf("unexpected query %q", query)
}

type authFakeRows struct {
	columns []string
	row     []driver.Value
}

func (r *authFakeRows) Columns() []string { return r.columns }
func (*authFakeRows) Close() error        { return nil }
func (r *authFakeRows) Next(dest []driver.Value) error {
	if r.row == nil {
		return io.EOF
	}
	copy(dest, r.row)
	r.row = nil
	return nil
}

var authDriverID atomic.Int64

type authFixture struct {
	service    *Service
	throttle   *identity.LoginThrottle
	userReads  atomic.Int32
	gate       chan struct{}
	gateActive atomic.Bool
}

func newAuthFixture(t *testing.T, password string) *authFixture {
	t.Helper()
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	f := &authFixture{gate: make(chan struct{}), throttle: identity.NewLoginThrottle(nil)}
	name := fmt.Sprintf("subsonic-auth-fake-%d", authDriverID.Add(1))
	sql.Register(name, authFakeDriver{hash: string(hash), userReads: &f.userReads, gate: f.gate, gateActive: &f.gateActive})
	db, err := sql.Open(name, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	f.service = New(db, nil, f.throttle, nil)
	return f
}

func (f *authFixture) authenticate(ctx context.Context, password string) (identity.User, error) {
	values := url.Values{"u": {"member"}, "p": {password}, "v": {"1.16.1"}, "c": {"auth-test"}}
	return f.service.Authenticate(ctx, protocol.Request{Endpoint: "ping", Values: values}, "192.0.2.1")
}

// 同一凭据的并发未命中合并为一次核对：核对途中只有一次读用户，其余请求等同一个结果。
func TestAuthenticateMergesConcurrentPasswordMisses(t *testing.T) {
	const password = "subsonic-merge-password"
	f := newAuthFixture(t, password)
	f.gateActive.Store(true)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	errs := make(chan error, 20)
	var group sync.WaitGroup
	for i := 0; i < 20; i++ {
		group.Add(1)
		go func() {
			defer group.Done()
			user, err := f.authenticate(ctx, password)
			if err == nil && user.Username != "member" {
				err = fmt.Errorf("认证得到 %+v", user)
			}
			errs <- err
		}()
	}
	for f.userReads.Load() == 0 {
		if ctx.Err() != nil {
			t.Fatal("没有请求开始核对")
		}
		time.Sleep(time.Millisecond)
	}
	// 给其余请求足够时间到达；未合并的实现在这期间会各自读一次用户。
	time.Sleep(100 * time.Millisecond)
	reads := f.userReads.Load()
	f.gateActive.Store(false)
	close(f.gate)
	group.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("合并后的请求失败：%v", err)
		}
	}
	if reads != 1 {
		t.Fatalf("20 个并发未命中在核对途中读了 %d 次用户，期望合并为 1 次", reads)
	}
}

// p 方式先查缓存：账号被别人猜错锁住时，已核对过的正确密码仍可用，未核对过的凭据照常被限流。
func TestAuthenticateCachedPasswordBeforeThrottle(t *testing.T) {
	const password = "subsonic-cached-password"
	f := newAuthFixture(t, password)
	ctx := context.Background()
	if _, err := f.authenticate(ctx, password); err != nil {
		t.Fatalf("预热缓存失败：%v", err)
	}
	for i := 0; i < 5; i++ {
		if _, err := f.authenticate(ctx, fmt.Sprintf("wrong-%d", i)); !errors.Is(err, identity.ErrInvalidCredentials) {
			t.Fatalf("第 %d 次错误密码：%v", i+1, err)
		}
	}
	var throttled *identity.ThrottledError
	if _, err := f.authenticate(ctx, "wrong-again"); !errors.As(err, &throttled) || throttled.Scope != "account" {
		t.Fatalf("账号应已锁定：%v", err)
	}
	if user, err := f.authenticate(ctx, password); err != nil || user.Username != "member" {
		t.Fatalf("缓存命中应先于限流：user=%+v err=%v", user, err)
	}
	f.service.Forget("00000000-0000-0000-0000-000000000001")
	if _, err := f.authenticate(ctx, password); !errors.As(err, &throttled) {
		t.Fatalf("缓存失效后应回到限流：%v", err)
	}
}
