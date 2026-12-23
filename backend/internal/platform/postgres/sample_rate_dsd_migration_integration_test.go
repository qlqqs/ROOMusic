package postgres

import (
	"testing"

	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/migrations"
)

// 0194 只把策略 dsd 改成 none，同一行的 custom_rate、filter 原样保留，其他策略的行不变。
func TestPostgreSQLMigration0194RemovesDSDStrategy(t *testing.T) {
	db := openMigrationTestDatabase(t)
	available, err := loadMigrations(migrations.Files)
	if err != nil {
		t.Fatal(err)
	}
	rollbackApply(t, db, migrationPrefix(available, 193))
	userID := uuid.New()
	rollbackExec(t, db, `INSERT INTO users(id,username,password_hash) VALUES($1,'dsd-migration','test-only')`, userID)
	rows := []struct {
		name, before, after string
	}{
		{"dsd 带指定率", `{"strategy":"dsd","custom_rate":96000,"filter":"minimum_smooth"}`, `{"strategy":"none","custom_rate":96000,"filter":"minimum_smooth"}`},
		{"dsd 默认滤波", `{"strategy":"dsd","custom_rate":null,"filter":"linear_precise"}`, `{"strategy":"none","custom_rate":null,"filter":"linear_precise"}`},
		{"指定率", `{"strategy":"custom","custom_rate":96000,"filter":"minimum_precise"}`, `{"strategy":"custom","custom_rate":96000,"filter":"minimum_precise"}`},
		{"最高率", `{"strategy":"max_sample_rate","custom_rate":null,"filter":"linear_smooth"}`, `{"strategy":"max_sample_rate","custom_rate":null,"filter":"linear_smooth"}`},
		{"不转换", `{"strategy":"none","custom_rate":null,"filter":"linear_precise"}`, `{"strategy":"none","custom_rate":null,"filter":"linear_precise"}`},
	}
	zoneIDs := make([]string, len(rows))
	for i, row := range rows {
		deviceID, zoneID := uuid.New(), uuid.New()
		zoneIDs[i] = zoneID
		rollbackExec(t, db, `INSERT INTO playback_devices(id,user_id,name) VALUES($1,$2,$3)`, deviceID, userID, row.name)
		rollbackExec(t, db, `INSERT INTO playback_zones(id,user_id,device_id,sample_rate) VALUES($1,$2,$3,$4::jsonb)`, zoneID, userID, deviceID, row.before)
	}

	rollbackApply(t, db, migrationPrefix(available, 194))
	for i, row := range rows {
		var got string
		var matches bool
		if err := db.QueryRow(`SELECT sample_rate::text, sample_rate = $2::jsonb FROM playback_zones WHERE id=$1`, zoneIDs[i], row.after).Scan(&got, &matches); err != nil || !matches {
			t.Errorf("%s：迁移后 = %s，期望 %s，错误 %v", row.name, got, row.after, err)
		}
	}
}
