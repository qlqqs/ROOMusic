package fieldlayers

import (
	"slices"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog/fieldresolve"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres/postgrestest"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

func TestPostgreSQLFieldProjectionRegistryOrder(t *testing.T) {
	ctx := t.Context()
	db, err := postgres.Open(ctx, postgrestest.NewSchema(t, "field_registry_"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := tx.ExecContext(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	release, group, actor, operation := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	exec(`INSERT INTO release_groups(id) VALUES($1)`, group)
	exec(`INSERT INTO releases(id,group_id,title,artist,label) VALUES($1,$2,'合成专辑','合成艺人','扫描厂牌')`, release, group)
	exec(`INSERT INTO users(id,username,password_hash,role) VALUES($1,'fixture-admin','synthetic','admin')`, actor)
	exec(`INSERT INTO operations(id,actor_id,operation_type,target_type,target_id,idempotency_key,fingerprint,
		expected_revision,result_revision,before_state,after_state,response,request_id)
		VALUES($1,$2,'release_auto_correction','release',$3,$4,'fixture',1,2,'{}','{}','{}','fixture')`, operation, actor, release, uuid.New())
	const addedField = "synthetic_description"
	exec(`INSERT INTO release_external_values(release_id,field,source,mode,value,operation_id,scan_basis)
		VALUES($1,'label','musicbrainz','set','"外部厂牌"',$2,'"扫描厂牌"'),
		      ($1,$3,'musicbrainz','set','"合成新字段"',$2,'null')`, release, operation, addedField)
	readStorage := func() string {
		t.Helper()
		var raw string
		err := tx.QueryRowContext(ctx, `SELECT jsonb_agg(to_jsonb(v) ORDER BY v.field,v.layer,v.source)::text
			FROM catalog_layer_values v WHERE release_id=$1`, release).Scan(&raw)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	before := readStorage()
	if err := RefreshReleases(ctx, tx, []string{release}); err != nil {
		t.Fatal(err)
	}
	var persisted string
	if err := tx.QueryRowContext(ctx, `SELECT label FROM release_effective WHERE id=$1`, release).Scan(&persisted); err != nil {
		t.Fatal(err)
	}
	if persisted != "扫描厂牌" {
		t.Fatalf("默认层序显示 %q，期望扫描厂牌", persisted)
	}

	// 正式物化入口没有注册表参数。用同一个加载器读取真实视图，再在纯函数中更改一个字段的声明。
	rows, err := tx.QueryContext(ctx, candidateQuery+` WHERE release_id=$1`+candidateOrder, release)
	if err != nil {
		t.Fatal(err)
	}
	objects, err := loadObjects(ctx, tx, rows)
	if err != nil {
		t.Fatal(err)
	}
	obj := objects[objectKey{release: release}]
	if obj == nil {
		t.Fatal("公共加载器未返回发行")
	}
	reg := fieldresolve.NewRegistry()
	field, ok := reg.Field(fieldresolve.Release, "label")
	if !ok {
		t.Fatal("缺少厂牌字段声明")
	}
	field.Layers = slices.Clone(field.Layers)
	scan, ext := slices.Index(field.Layers, fieldresolve.Scan), slices.Index(field.Layers, fieldresolve.External)
	if scan < 0 || ext < 0 {
		t.Fatalf("厂牌声明缺少扫描或外部层：%v", field.Layers)
	}
	field.Layers[scan], field.Layers[ext] = field.Layers[ext], field.Layers[scan]
	reg.RegisterField(field)
	got, shown := reg.Resolve(obj.Object, obj.input).Display("label")
	if !shown || got.Layer != fieldresolve.External || string(got.Value) != `"外部厂牌"` {
		t.Errorf("更改声明层序后期望显示外部厂牌，实际 %+v", got)
	}
	if got, shown := reg.Resolve(obj.Object, obj.input).Display(addedField); shown {
		t.Errorf("未登记的字段意外参与取值：%+v", got)
	}
	reg.RegisterField(fieldresolve.Field{Object: fieldresolve.Release, Name: addedField, Kind: fieldresolve.Text,
		Displayable: true, Editable: true})
	got, shown = reg.Resolve(obj.Object, obj.input).Display(addedField)
	if !shown || string(got.Value) != `"合成新字段"` {
		t.Errorf("新增字段声明应参与取值，实际 %+v", got)
	}
	if after := readStorage(); after != before {
		t.Errorf("取值重算改变了各层存储，改前 %s，改后 %s", before, after)
	}
}
