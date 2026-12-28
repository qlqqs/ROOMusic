package searchindex

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog/textnorm"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

// legacyApply 是攒批之前逐个对象重建搜索值的写法，作为 Apply 的对照。
func legacyApply(ctx context.Context, tx *sql.Tx, s State, kind, id string) (bool, error) {
	if err := textnorm.LoadEmbedded(); err != nil {
		return false, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO catalog_projection_subject_state(subject_kind,subject_id)
		VALUES($1,$2::uuid) ON CONFLICT DO NOTHING`, kind, id); err != nil {
		return false, err
	}
	var revision, appliedGeneration, appliedRevision int64
	if err := tx.QueryRowContext(ctx, `SELECT input_revision,search_applied_generation,search_applied_input_revision
		FROM catalog_projection_subject_state WHERE subject_kind=$1 AND subject_id=$2::uuid`, kind, id).
		Scan(&revision, &appliedGeneration, &appliedRevision); err != nil {
		return false, err
	}
	if appliedGeneration == s.TargetGeneration && appliedRevision == revision {
		return false, nil
	}
	values, err := legacyValues(ctx, tx, kind, id)
	if err != nil {
		return false, err
	}
	sortTitle, err := normalizeValues(values)
	if err != nil {
		return false, err
	}
	column := kind + "_id"
	if _, err = tx.ExecContext(ctx, `DELETE FROM catalog_search_values WHERE `+column+`=$1::uuid`, id); err != nil {
		return false, err
	}
	data, err := json.Marshal(values)
	if err != nil {
		return false, err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO catalog_search_values(id,`+column+`,field,role,position,original_value,normalized_value,short_grams,loose_value,loose_grams,compact_value,compact_grams,normalization_version,projection_generation)
		SELECT gen_random_uuid(),$1::uuid,v.field,NULLIF(v.role,''),v.position,v.original,v.normalized,v.grams,NULLIF(v.loose,''),v.loose_grams,NULLIF(v.compact,''),v.compact_grams,$3,$4
		FROM jsonb_to_recordset($2::jsonb) AS v(field text,role text,position integer,original text,normalized text,grams text[],loose text,loose_grams text[],compact text,compact_grams text[])
		WHERE v.normalized<>''`, id, string(data), s.TextnormVersion, s.TargetGeneration); err != nil {
		return false, err
	}
	_, err = tx.ExecContext(ctx, `UPDATE catalog_projection_subject_state SET search_applied_generation=$3,search_applied_input_revision=$4,search_title=$5
		WHERE subject_kind=$1 AND subject_id=$2::uuid`, kind, id, s.TargetGeneration, revision, sortTitle)
	return true, err
}

func legacyValues(ctx context.Context, tx *sql.Tx, kind, id string) ([]value, error) {
	values := []value{}
	if kind == "release" {
		var title, artist, albumArtist, label, number string
		err := tx.QueryRowContext(ctx, `SELECT title,artist,COALESCE(album_artist,''),COALESCE(label,''),COALESCE(catalog_number,'')
			FROM release_effective WHERE id=$1::uuid`, id).Scan(&title, &artist, &albumArtist, &label, &number)
		if errors.Is(err, sql.ErrNoRows) {
			return values, nil
		}
		return appendReleaseValues(title, artist, albumArtist, label, number), err
	}
	var title, artist, workTitle, workCatalog string
	err := tx.QueryRowContext(ctx, `SELECT title,artist,COALESCE(work_title,''),COALESCE(work_catalog,'')
		FROM track_effective WHERE id=$1::uuid`, id).Scan(&title, &artist, &workTitle, &workCatalog)
	if errors.Is(err, sql.ErrNoRows) {
		return values, nil
	}
	if err != nil {
		return nil, err
	}
	values = appendValue(values, "track_title", "", title, 1)
	values = appendValue(values, "track_artist", "", artist, 1)
	values = appendValue(values, "work_title", "", workTitle, 1)
	values = appendValue(values, "work_catalog", "", workCatalog, 1)
	rows, err := tx.QueryContext(ctx, `SELECT role,name,position FROM track_credits WHERE track_id=$1::uuid ORDER BY role,position,id`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var role, name string
		var position int
		if err := rows.Scan(&role, &name, &position); err != nil {
			return nil, err
		}
		if values, err = appendCredit(values, role, name, position); err != nil {
			return nil, err
		}
	}
	return values, rows.Err()
}

// 成批补建与逐个对象处理的搜索值、search_title、完成代次和实际写入数相同；
// 同代同 revision 已完成的对象不覆盖，也不计入写入数。
func TestPostgreSQLApplyBatchMatchesSingle(t *testing.T) {
	f := newBatchFixture(t, 2*subjectRefreshChunk+4)
	f.exec(`UPDATE tracks SET title='',artist='' WHERE id=$1::uuid`, f.ids[1])
	f.exec(`DELETE FROM track_credits WHERE track_id=$1::uuid`, f.ids[1])
	f.exec(`UPDATE tracks SET title='第二块的曲名' WHERE id=$1::uuid`, f.ids[subjectRefreshChunk+1])
	// 再加几张发行，覆盖发行的五个字段。
	f.exec(`INSERT INTO releases(id,group_id,title,artist,album_artist,label,catalog_number,source_root_id,candidate_kind,candidate_anchor)
		SELECT ('30000000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid,group_id,'發行 '||n,'Beyoncé','专辑艺人 '||n,'厂牌','CAT-'||n,source_root_id,'ordinary_directory','anchor-'||n
		FROM releases CROSS JOIN generate_series(1,5) n`)
	var releases []string
	rows, err := f.tx.QueryContext(f.ctx, `SELECT id::text FROM releases ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		releases = append(releases, id)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	state, err := LoadState(f.ctx, f.tx)
	if err != nil {
		t.Fatal(err)
	}
	// 两块里各有本代已完成的对象，搜索值是哨兵；另有一个本代完成后输入又变了，应当重写。
	done := []string{f.ids[3], f.ids[subjectRefreshChunk+5]}
	stale := f.ids[7]
	f.exec(`UPDATE catalog_projection_subject_state SET search_applied_generation=$2,search_title='哨兵' WHERE subject_id=ANY($1::uuid[])`, append([]string{stale}, done...), state.TargetGeneration)
	f.exec(`UPDATE catalog_projection_subject_state SET input_revision=6 WHERE subject_id=$1::uuid`, stale)
	f.exec(`INSERT INTO catalog_projection_subject_state(subject_kind,subject_id,input_revision,search_applied_generation,search_applied_input_revision,search_title)
		VALUES('release',$1::uuid,2,$2,2,'哨兵')`, releases[0], state.TargetGeneration)
	f.exec(`INSERT INTO catalog_search_values(id,track_id,field,position,original_value,normalized_value,short_grams,normalization_version,projection_generation)
		SELECT gen_random_uuid(),id,'track_title',1,'哨兵','哨兵','{}',$2,$3 FROM unnest($1::uuid[]) id`, append([]string{stale}, done...), state.TextnormVersion, state.TargetGeneration)

	for _, tc := range []struct {
		kind string
		ids  []string
		want int
	}{
		{"track", append(append([]string{}, f.ids...), uuid.New()), len(f.ids) + 1 - len(done)},
		{"release", append(append([]string{}, releases...), uuid.New()), len(releases)},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			f.exec(`SAVEPOINT compare_single`)
			single := 0
			for _, id := range tc.ids {
				applied, err := legacyApply(f.ctx, f.tx, state, tc.kind, id)
				if err != nil {
					t.Fatal(err)
				}
				if applied {
					single++
				}
			}
			expected := f.snapshot()
			f.exec(`ROLLBACK TO SAVEPOINT compare_single`)
			before := f.snapshot()
			written, err := Apply(f.ctx, f.tx, state, tc.kind, tc.ids)
			if err != nil {
				t.Fatal(err)
			}
			if written != tc.want || single != tc.want {
				t.Errorf("写入数：批量 %d，逐个 %d，期望 %d", written, single, tc.want)
			}
			got := f.snapshot()
			if got == before {
				t.Fatal("批量补建没有写入")
			}
			if got != expected {
				t.Fatalf("批量与逐个补建不同\n批量 %.3000s\n逐个 %.3000s", got, expected)
			}
			if written, err = Apply(f.ctx, f.tx, state, tc.kind, tc.ids); err != nil || written != 0 {
				t.Errorf("重做又写入 %d 个：%v", written, err)
			}
		})
	}
	var kept int
	if err := f.tx.QueryRowContext(f.ctx, `SELECT count(*) FROM catalog_search_values WHERE original_value='哨兵' AND track_id=ANY($1::uuid[])`, f.ids).Scan(&kept); err != nil || kept != len(done) {
		t.Errorf("保留的哨兵 = %d，期望 %d：%v", kept, len(done), err)
	}
}
