package operations

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/platform/shortcache"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

// ErrNotFound 表示操作记录不存在（或 ID 不是 UUID）。
var ErrNotFound = errors.New("operation not found")

// ErrQuery 表示查询本身没能执行（数据库不可用）；不带它的读取错误表示读取行失败。
var ErrQuery = errors.New("operations query failed")

// Queryer 是读取记录所需的最小数据库能力；*sql.DB 与 *sql.Tx 都满足，所以执行器可以在自己的事务里读取记录。
type Queryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

// Record 是一条已提交的操作记录。Before 与 After 是执行器写入的类型化状态，只有对应的执行器知道怎么解释；
// 记录里没有请求体、路径或密钥。
type Record struct {
	BatchID          *string
	Origin           json.RawMessage
	ID               string
	ActorID          string
	Type             string
	TargetType       string
	TargetID         string
	ExpectedRevision int64
	ResultRevision   int64
	Before, After    json.RawMessage
	RevertsID        string // 撤销记录指向的原操作；其余记录为空
	OriginalType     string // 撤销记录所撤销的操作的类型；其余记录为空
	RevertedByID     string // 撤销了这条操作的记录；没有被撤销时为空
	CreatedAt        time.Time
}

// ChangeType 返回这条记录的前后状态按哪种类型解释：撤销记录的状态与它所撤销的操作同类型，其余记录就是自己的类型。
func (record Record) ChangeType() string {
	if record.Type == TypeRevert {
		return record.OriginalType
	}
	return record.Type
}

// recordProjection 与 recordSource 一起读取一条记录及“谁撤销了它”；撤销关系由唯一约束保证至多一条。
const (
	recordFields = `o.id::text, o.actor_id::text, o.operation_type, o.target_type, o.target_id::text,
		o.expected_revision, o.result_revision, o.before_state, o.after_state,
		COALESCE(o.reverts_operation_id::text, ''), COALESCE(original.operation_type, ''), COALESCE(reverted.id::text, ''), o.created_at, `
	recordProjection = recordFields + `o.origin, o.batch_id::text`
	// 公开操作列表的来源不包含确认者，管理员接口单独展示操作者。
	listRecordProjection = recordFields + `o.origin - 'confirmed_by', o.batch_id::text`
	recordSource         = ` FROM operations o LEFT JOIN operations reverted ON reverted.reverts_operation_id = o.id
		LEFT JOIN operations original ON original.id = o.reverts_operation_id`
)

func scanRecord(ctx context.Context, row interface{ Scan(...any) error }, extra ...any) (Record, error) {
	var record Record
	var before, after []byte
	columns := []any{&record.ID, &record.ActorID, &record.Type, &record.TargetType, &record.TargetID,
		&record.ExpectedRevision, &record.ResultRevision, &before, &after, &record.RevertsID, &record.OriginalType, &record.RevertedByID, &record.CreatedAt, (*[]byte)(&record.Origin), &record.BatchID}
	if err := row.Scan(append(columns, extra...)...); err != nil {
		return Record{}, err
	}
	if len(record.Origin) != 0 {
		var origin map[string]json.RawMessage
		if err := json.Unmarshal(record.Origin, &origin); err != nil {
			return Record{}, err
		}
		if raw, exists := origin["basis_i18n"]; exists {
			delete(origin, "basis_i18n")
			var basis i18n.Stored
			if err := json.Unmarshal(raw, &basis); err != nil {
				return Record{}, err
			}
			origin["basis"], _ = json.Marshal(basis.In(i18n.FromContext(ctx)))
			var err error
			record.Origin, err = json.Marshal(origin)
			if err != nil {
				return Record{}, err
			}
		}
	}
	record.Before, record.After = before, after
	return record, nil
}

// Load 读取一条记录；不存在返回 ErrNotFound。
func Load(ctx context.Context, database Queryer, id string) (Record, error) {
	if !uuid.Valid(id) {
		return Record{}, ErrNotFound
	}
	record, err := scanRecord(ctx, database.QueryRowContext(ctx, "SELECT "+recordProjection+recordSource+" WHERE o.id = $1::uuid", id))
	if errors.Is(err, sql.ErrNoRows) {
		return Record{}, ErrNotFound
	}
	if err != nil {
		return Record{}, fmt.Errorf("%w: load operation: %w", ErrQuery, err)
	}
	return record, nil
}

// LoadForUpdate 在事务里锁住一条记录的行，再读取它（含“谁撤销了它”），使对同一条记录的并发撤销串行：后到的请求等先到的提交之后，
// 读到的就是已有 RevertedByID 的记录。锁和读取必须是两条语句：READ COMMITTED 下带连接的 FOR UPDATE 等锁之后只重新检查被锁的行，
// 连接进来的其他行仍取自语句开始时的快照，读不到刚提交的撤销记录。不存在返回 ErrNotFound。
func LoadForUpdate(ctx context.Context, tx *sql.Tx, id string) (Record, error) {
	if !uuid.Valid(id) {
		return Record{}, ErrNotFound
	}
	var locked string
	err := tx.QueryRowContext(ctx, `SELECT id::text FROM operations WHERE id = $1::uuid FOR UPDATE`, id).Scan(&locked)
	if errors.Is(err, sql.ErrNoRows) {
		return Record{}, ErrNotFound
	}
	if err != nil {
		return Record{}, fmt.Errorf("%w: lock operation: %w", ErrQuery, err)
	}
	return Load(ctx, tx, id)
}

// Target 是列表的一个筛选目标：目标类型（TargetRelease、TargetReleaseGroup、TargetArtist）与目标 ID（UUID）。
type Target struct {
	Type string
	ID   string
}

// ListParams 是记录列表的已校验参数：Page 与 PageSize 都大于 0；Targets 与 Sources 都为空时列出全部，否则只列这些目标上的记录，
// 以及来源是 Sources 里某个发行的记录（并集）。并集让专辑详情的“修改记录”同时列出一个版本的记录和这张专辑的记录，
// 也让一个版本的记录同时包含以它为来源的认领（认领记录的目标是新版本，来源写在记录的状态里）。
type ListParams struct {
	Source   string
	Provider string
	BatchID  string
	Targets  []Target
	Sources  []string // 发行 ID（UUID）；匹配记录后态里的 source.release_id，认领与它的撤销记录都带这个键
	Page     int
	PageSize int
}

// Page 是一页记录和满足条件的总数；Items 永远非 nil。
type Page struct {
	Items []Record
	Total int64
}

// listFilter 返回列表的 WHERE 子句（没有筛选时为空）和它的参数。目标与来源各取一路 ID，用 UNION ALL 合起来再按主键连回 operations：
// 写成 OR 时其中的 EXISTS 子查询合不成 BitmapOr，每次都整表扫描。各路分别走 operations_release_targets_release_idx、
// operations_target_index、operations_artist_targets_artist_idx 与迁移 0020 的部分表达式索引 operations_claim_source_index；
// 来源表达式必须与该索引一致，测试用同一个函数拼出 EXPLAIN，所以表达式一旦不一致就会被发现。
func listFilter(params ListParams) (where string, arguments []any) {
	branches := make([]string, 0, len(params.Targets)*2+len(params.Sources))
	next := func(value any) string {
		arguments = append(arguments, value)
		return "$" + strconv.Itoa(len(arguments))
	}
	for _, target := range params.Targets {
		id := next(target.ID)
		switch target.Type {
		case TargetArtist:
			branches = append(branches, "SELECT operation_id FROM operations_artist_targets WHERE artist_id="+id+"::uuid")
			continue
		case TargetRelease:
			branches = append(branches, "SELECT operation_id FROM operations_release_targets WHERE release_id="+id+"::uuid")
		}
		branches = append(branches, "SELECT id FROM operations WHERE target_type="+next(target.Type)+" AND target_id="+id+"::uuid")
	}
	for _, source := range params.Sources {
		branches = append(branches, "SELECT id FROM operations WHERE (after_state #>> '{source,release_id}')="+next(source))
	}
	var filters []string
	if len(branches) != 0 {
		filters = append(filters, "o.id IN ("+strings.Join(branches, " UNION ALL ")+")")
	}
	if params.Source == "curation" || params.Provider != "" {
		filters = append(filters, "o.origin->>'source' = 'curation'")
	}
	if params.Provider != "" {
		filters = append(filters, "(o.origin->>'provider') = "+next(params.Provider))
	}
	if params.BatchID != "" {
		filters = append(filters, "o.batch_id = "+next(params.BatchID)+"::uuid")
	}
	if len(filters) == 0 {
		return "", nil
	}
	return " WHERE " + strings.Join(filters, " AND "), arguments
}

// Reader 从连接池读取操作记录，并缓存全部记录的条数；网页与管家共用一个。
type Reader struct {
	database *sql.DB
	// total 的键是修订号，同一个键的结果不会变，有效期只用来清掉旧键。
	total shortcache.Cache[int64]
}

// NewReader 返回读取 database 的操作记录读取对象。
func NewReader(database *sql.DB) *Reader {
	return &Reader{database: database, total: shortcache.Cache[int64]{TTL: time.Minute}}
}

// List 与包级 List 返回相同的内容，不带筛选时总数取自缓存。
func (r *Reader) List(ctx context.Context, params ListParams) (Page, error) {
	return list(ctx, r.database, params, r.count)
}

// allRecordsCountKeySQL 取 operations 所属域的修订号，每次写入 operations 都会推进它。
const allRecordsCountKeySQL = `SELECT indexes::text FROM catalog_read_versions WHERE id`

// count 没有筛选时要扫完整张表，按修订号缓存；修订号先于条数读取，条数不会比键旧。
func (r *Reader) count(ctx context.Context, database Queryer, where string, arguments []any) (int64, error) {
	if where != "" {
		return countRecords(ctx, database, where, arguments)
	}
	var key string
	if err := database.QueryRowContext(ctx, allRecordsCountKeySQL).Scan(&key); err != nil {
		return 0, err
	}
	return r.total.Get(key, func() (int64, error) {
		// 读取由同时到达的请求共用，发起者离开时不取消。
		return countRecords(context.WithoutCancel(ctx), database, where, arguments)
	})
}

func countRecords(ctx context.Context, database Queryer, where string, arguments []any) (total int64, err error) {
	err = database.QueryRowContext(ctx, "SELECT COUNT(*) FROM operations o"+where, arguments...).Scan(&total)
	return total, err
}

// List 按时间倒序（再按 ID 倒序）返回一页记录，总数每次现算；供在事务里读取的调用方使用。
func List(ctx context.Context, database Queryer, params ListParams) (Page, error) {
	return list(ctx, database, params, countRecords)
}

func list(ctx context.Context, database Queryer, params ListParams, count func(context.Context, Queryer, string, []any) (int64, error)) (Page, error) {
	where, arguments := listFilter(params)
	total, err := count(ctx, database, where, arguments)
	if err != nil {
		return Page{}, fmt.Errorf("%w: count operations: %w", ErrQuery, err)
	}
	next := len(arguments) + 1
	query := "SELECT " + listRecordProjection + recordSource + where +
		" ORDER BY o.created_at DESC, o.id DESC LIMIT $" + strconv.Itoa(next) + " OFFSET $" + strconv.Itoa(next+1)
	listArguments := append(append([]any{}, arguments...), params.PageSize, (params.Page-1)*params.PageSize)
	rows, err := database.QueryContext(ctx, query, listArguments...)
	if err != nil {
		return Page{}, fmt.Errorf("%w: list operations: %w", ErrQuery, err)
	}
	defer rows.Close()
	items := make([]Record, 0, params.PageSize)
	for rows.Next() {
		record, scanErr := scanRecord(ctx, rows)
		if scanErr != nil {
			return Page{}, scanErr
		}
		items = append(items, record)
	}
	if err := rows.Err(); err != nil {
		return Page{}, err
	}
	return Page{Items: items, Total: total}, nil
}
