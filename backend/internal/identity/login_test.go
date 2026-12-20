package identity

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// loginUsersDriver 只回答 CheckLogin 读用户的那条查询：用户名命中时返回一行，否则没有行。
type loginUsersDriver struct{ hashes map[string]string }

func (d loginUsersDriver) Open(string) (driver.Conn, error) { return loginUsersConn{d}, nil }

type loginUsersConn struct{ loginUsersDriver }

func (loginUsersConn) Prepare(string) (driver.Stmt, error) { return nil, errors.New("unused") }
func (loginUsersConn) Close() error                        { return nil }
func (loginUsersConn) Begin() (driver.Tx, error)           { return nil, errors.New("unused") }
func (c loginUsersConn) QueryContext(_ context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	if !strings.Contains(query, "FROM users WHERE username=$1") || len(args) != 1 {
		return nil, fmt.Errorf("unexpected query %q", query)
	}
	username, _ := args[0].Value.(string)
	hash, ok := c.hashes[username]
	if !ok {
		return &loginUsersRows{}, nil
	}
	return &loginUsersRows{row: []driver.Value{"00000000-0000-0000-0000-000000000001", hash, "user", "zh-CN"}}, nil
}

type loginUsersRows struct{ row []driver.Value }

func (*loginUsersRows) Columns() []string { return []string{"id", "password_hash", "role", "locale"} }
func (*loginUsersRows) Close() error      { return nil }
func (r *loginUsersRows) Next(dest []driver.Value) error {
	if r.row == nil {
		return io.EOF
	}
	copy(dest, r.row)
	r.row = nil
	return nil
}

var loginDriverID atomic.Int64

func loginUsersDB(t *testing.T, hashes map[string]string) *sql.DB {
	t.Helper()
	name := fmt.Sprintf("identity-login-users-%d", loginDriverID.Add(1))
	sql.Register(name, loginUsersDriver{hashes: hashes})
	db, err := sql.Open(name, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func passwordVerifier(password string) func(User, string) (bool, error) {
	return func(_ User, hash string) (bool, error) { return VerifyPassword(hash, password), nil }
}

// 先前核对通过的缓存在账号被锁时仍放行：缓存只存正确结果，猜测命中不了。
func TestCheckLoginCachedHitBypassesAccountThrottle(t *testing.T) {
	hash, err := HashPassword("member-password")
	if err != nil {
		t.Fatal(err)
	}
	db := loginUsersDB(t, map[string]string{"member": hash})
	limiter := NewLoginThrottle(newThrottleClock().read)
	for i := 0; i < accountThreshold; i++ {
		_, _, attempt, err := CheckLogin(context.Background(), db, limiter, "member", "source", "wrong-password", nil, passwordVerifier("wrong-password"))
		if !errors.Is(err, ErrInvalidCredentials) || attempt == nil || attempt.Failures() != i+1 {
			t.Fatalf("第 %d 次错误密码：attempt=%v err=%v", i+1, attempt, err)
		}
	}
	_, _, attempt, err := CheckLogin(context.Background(), db, limiter, "member", "source", "member-password", nil, passwordVerifier("member-password"))
	requireThrottle(t, attempt, err, "account", time.Minute)

	calls := 0
	cached := func(user User, gotHash string) bool {
		calls++
		return user.Username == "member" && gotHash == hash
	}
	verify := func(User, string) (bool, error) {
		t.Fatal("缓存命中时不应再核对")
		return false, nil
	}
	user, gotHash, attempt, err := CheckLogin(context.Background(), db, limiter, "member", "source", "member-password", cached, verify)
	if err != nil || attempt != nil || user.Username != "member" || gotHash != hash || calls != 1 {
		t.Fatalf("缓存命中应直接通过：user=%+v attempt=%v err=%v calls=%d", user, attempt, err, calls)
	}
	if state := throttleAccount(limiter, "member", "source"); state.failures != accountThreshold || state.inflight != 0 {
		t.Fatalf("缓存命中改变了限速状态：failures=%d inflight=%d", state.failures, state.inflight)
	}
	// 未命中照常进限速。
	_, _, attempt, err = CheckLogin(context.Background(), db, limiter, "member", "source", "member-password", func(User, string) bool { return false }, passwordVerifier("member-password"))
	requireThrottle(t, attempt, err, "account", time.Minute)
}

// 底层故障释放名额但不算成功：已有的失败计数保留，也不新增。
func TestCheckLoginVerifyErrorKeepsFailures(t *testing.T) {
	hash, err := HashPassword("member-password")
	if err != nil {
		t.Fatal(err)
	}
	db := loginUsersDB(t, map[string]string{"member": hash})
	limiter := NewLoginThrottle(newThrottleClock().read)
	for i := 0; i < 3; i++ {
		if _, _, _, err := CheckLogin(context.Background(), db, limiter, "member", "source", "wrong", nil, passwordVerifier("wrong")); !errors.Is(err, ErrInvalidCredentials) {
			t.Fatal(err)
		}
	}
	broken := errors.New("synthetic verify failure")
	_, _, attempt, err := CheckLogin(context.Background(), db, limiter, "member", "source", "", nil, func(User, string) (bool, error) { return false, broken })
	if !errors.Is(err, broken) || attempt != nil {
		t.Fatalf("底层故障应原样返回且不带尝试：attempt=%v err=%v", attempt, err)
	}
	if state := throttleAccount(limiter, "member", "source"); state == nil || state.failures != 3 || state.inflight != 0 {
		t.Fatal("底层故障清掉或改变了已有的失败计数")
	}
	_, _, attempt, err = CheckLogin(context.Background(), db, limiter, "member", "source", "wrong", nil, passwordVerifier("wrong"))
	if !errors.Is(err, ErrInvalidCredentials) || attempt.Failures() != 4 {
		t.Fatalf("下一次失败应计为 4：attempt=%v err=%v", attempt, err)
	}
}

// 超长密码：账号存在（真实 bcrypt 哈希）与不存在两条路径都做一次同成本 bcrypt。
// 只比较两条路径耗时的量级（同一进程内取最小值），不依赖机器速度。
func TestCheckLoginOverlongPasswordTimingMatchesMissingAccount(t *testing.T) {
	hash, err := HashPassword("member-password")
	if err != nil {
		t.Fatal(err)
	}
	db := loginUsersDB(t, map[string]string{"member": hash})
	overlong := strings.Repeat("x", MaxPasswordLength+1)
	measure := func(username string) time.Duration {
		fastest := time.Duration(1<<63 - 1)
		for run := 0; run < 3; run++ {
			limiter := NewLoginThrottle(newThrottleClock().read)
			started := time.Now()
			_, _, attempt, err := CheckLogin(context.Background(), db, limiter, username, "source", overlong, nil, passwordVerifier(overlong))
			elapsed := time.Since(started)
			if !errors.Is(err, ErrInvalidCredentials) || attempt == nil || attempt.Failures() != 1 {
				t.Fatalf("%s 的超长密码应计一次失败：attempt=%v err=%v", username, attempt, err)
			}
			fastest = min(fastest, elapsed)
		}
		return fastest
	}
	existing, missing := measure("member"), measure("missing")
	if existing*4 < missing || missing*4 < existing {
		t.Fatalf("超长密码耗时不一致：账号存在 %s，账号不存在 %s", existing, missing)
	}
}
