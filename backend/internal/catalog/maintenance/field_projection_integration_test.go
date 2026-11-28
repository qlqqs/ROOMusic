package maintenance

import (
	"io"
	"log/slog"
	"testing"
)

func TestPostgreSQLFieldProjectionMaintenanceBatches(t *testing.T) {
	for _, capability := range []string{"search", "artists"} {
		t.Run(capability, func(t *testing.T) {
			f := newFixture(t, 1)
			f.exec(`UPDATE tracks SET title='旧库待回填曲目' WHERE medium_id=$1`, f.medium)
			if n := f.count(`SELECT count(*) FROM catalog_field_layers WHERE release_id=$1`, f.release); n != 0 {
				t.Fatalf("旧库夹具意外包含 %d 行取值缓存", n)
			}
			if err := Initialize(f.ctx, f.db); err != nil {
				t.Fatal(err)
			}
			conn := f.lease()
			defer releaseLease(conn, f.leaseKey)
			switch capability {
			case "search":
				if err := runSearchLocked(f.ctx, conn, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
					t.Fatal(err)
				}
			case "artists":
				state := f.artistState()
				if err := discoverArtists(f.ctx, conn, state, false); err != nil {
					t.Fatal(err)
				}
				f.artistBatch(conn, state, 1)
			}
			if n := f.count(`SELECT count(*) FROM catalog_field_layers WHERE release_id=$1 AND field='title'
				AND layer='scan' AND valid AND shown AND ((track_id IS NULL AND value='"繁體發行"')
				OR (track_id IS NOT NULL AND value='"旧库待回填曲目"'))`, f.release); n != 2 {
				t.Errorf("%s 回填留下 %d 行有效扫描标题，期望 2 行", capability, n)
			}
			if n := f.count(`SELECT count(*) FROM release_effective r JOIN media m ON m.release_id=r.id
				JOIN track_effective t ON t.medium_id=m.id WHERE r.id=$1 AND r.title='繁體發行' AND t.title='旧库待回填曲目'`, f.release); n != 1 {
				t.Errorf("%s 回填后显示视图未同时读到发行和曲目标题", capability)
			}
		})
	}
}
