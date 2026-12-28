package artwork

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"strconv"
	"testing"
)

func TestKnownResourcesRotateTwoBoundedGenerations(t *testing.T) {
	var known knownResources
	add := func(from, to int) {
		for i := from; i < to; i++ {
			known.add(known.current(), Resource{ID: strconv.Itoa(i), MIMEType: "image/png"})
		}
	}
	hit := func(i int) bool {
		resource, ok := known.get(strconv.Itoa(i))
		if ok && resource != (Resource{ID: strconv.Itoa(i), MIMEType: "image/png"}) {
			t.Errorf("第 %d 项得到 %+v", i, resource)
		}
		return ok
	}
	const generation = 30_000
	add(0, generation)
	if len(known.recent) != generation || len(known.older) != 0 {
		t.Fatalf("第一代 %d 项、上一代 %d 项，期望记满一代才换代", len(known.recent), len(known.older))
	}
	add(generation, generation+1)
	if len(known.recent) != 1 || len(known.older) != generation {
		t.Fatalf("换代后新一代 %d 项、上一代 %d 项", len(known.recent), len(known.older))
	}
	// 上一代里最近用过的搬进新一代，再换代时留下；没用过的随上一代丢弃。
	if !hit(0) {
		t.Fatal("上一代的记录没有命中")
	}
	add(generation+1, 2*generation)
	if len(known.recent)+len(known.older) > 2*generation {
		t.Fatalf("合计 %d 项，超过两代上限", len(known.recent)+len(known.older))
	}
	add(2*generation, 2*generation+1)
	if !hit(0) {
		t.Error("最近用过的记录换代时丢失")
	}
	if hit(1) {
		t.Error("两代之前且没有用过的记录仍然命中")
	}
	if !hit(generation) || !hit(2*generation) {
		t.Error("近两代的记录没有命中")
	}
	add(3*generation, 6*generation)
	if len(known.recent) > generation || len(known.older) > generation {
		t.Errorf("新一代 %d 项、上一代 %d 项，超过上限", len(known.recent), len(known.older))
	}
}

func TestKnownResourcesForgetBothGenerations(t *testing.T) {
	var known knownResources
	known.put("cover.png", "image/png")
	known.older = map[string]string{"cover.png": "image/png", "old.png": "image/png"}
	known.forget("cover.png")
	known.forget("old.png")
	for _, id := range []string{"cover.png", "old.png"} {
		if _, ok := known.get(id); ok {
			t.Errorf("删除后 %s 仍然命中", id)
		}
	}
}

// lookupConnector 让 Lookup 的查询返回一行封面，查询执行期间先运行 during。
type lookupConnector struct{ during func() }

func (c lookupConnector) Connect(context.Context) (driver.Conn, error) { return c, nil }
func (c lookupConnector) Driver() driver.Driver                        { return nil }
func (lookupConnector) Prepare(string) (driver.Stmt, error)            { return nil, errors.New("unused") }
func (lookupConnector) Begin() (driver.Tx, error)                      { return nil, errors.New("unused") }
func (lookupConnector) Close() error                                   { return nil }
func (c lookupConnector) QueryContext(_ context.Context, _ string, args []driver.NamedValue) (driver.Rows, error) {
	c.during()
	return &lookupRows{key: args[0].Value.(string)}, nil
}

type lookupRows struct{ key string }

func (*lookupRows) Columns() []string { return []string{"storage_key", "mime_type"} }
func (*lookupRows) Close() error      { return nil }
func (r *lookupRows) Next(dest []driver.Value) error {
	if r.key == "" {
		return io.EOF
	}
	dest[0], dest[1], r.key = r.key, "image/png", ""
	return nil
}

func TestLookupIsNotRememberedWhenACoverIsDeletedMeanwhile(t *testing.T) {
	store := newTestStore(t)
	during := func() {}
	database := sql.OpenDB(lookupConnector{during: func() { during() }})
	defer database.Close()
	lookup := func(id string) {
		t.Helper()
		if resource, err := store.Lookup(t.Context(), database, id); err != nil || resource.ID != id {
			t.Fatalf("Lookup(%s) = %+v，%v", id, resource, err)
		}
	}

	lookup("kept.png")
	if resource, ok := store.Known("kept.png"); !ok || resource.MIMEType != "image/png" {
		t.Fatalf("查到的封面没有记住：%+v，%v", resource, ok)
	}
	// 查询读到记录之后、写回之前，封面被删除：查到的可能正是被删的那一个，不能记成存在。
	during = func() { store.known.forget("deleted.png") }
	lookup("deleted.png")
	if _, ok := store.Known("deleted.png"); ok {
		t.Error("查库期间被删的封面记成了存在")
	}
	// 与删除无关的旧记录不受影响，删除结束后的查询照常记住。
	if _, ok := store.Known("kept.png"); !ok {
		t.Error("删除其他封面时丢掉了已有记录")
	}
	during = func() {}
	lookup("deleted.png")
	if _, ok := store.Known("deleted.png"); !ok {
		t.Error("没有并发删除时的查询结果没有记住")
	}
}
