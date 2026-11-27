package library

import (
	"fmt"
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/library/parser/parsertest"
	"golang.org/x/text/encoding/unicode"
)

func TestPostgreSQLScanReadUTF16RipLogCD(t *testing.T) {
	f := newLibraryFixture(t)
	root := insertScannerRoot(t, f, "utf16-rip-logs")
	service := scannerTestApplication(f)
	cases := []struct {
		album, log string
		order      unicode.Endianness
		bom        unicode.BOMPolicy
		cd         bool
	}{
		{"EAC-LE", "抓轨记录\r\nExact Audio Copy V1.6", unicode.LittleEndian, unicode.UseBOM, true},
		{"EAC-BE", "抓轨记录\r\nEXACT AUDIO COPY V1.6", unicode.BigEndian, unicode.UseBOM, true},
		{"XLD-LE", "抓轨记录\r\nX Lossless Decoder version 2026", unicode.LittleEndian, unicode.UseBOM, true},
		{"XLD-BE", "抓轨记录\r\nX LOSSLESS DECODER version 2026", unicode.BigEndian, unicode.UseBOM, true},
		{"No-Signature", "CD，抓轨记录，校验通过", unicode.LittleEndian, unicode.UseBOM, false},
		{"No-BOM", "Exact Audio Copy V1.6", unicode.BigEndian, unicode.IgnoreBOM, false},
	}
	for i, tc := range cases {
		log, err := unicode.UTF16(tc.order, tc.bom).NewEncoder().String(tc.log)
		if err != nil {
			t.Fatal(err)
		}
		writeFixtureFile(t, root, tc.album+"/rip.log", []byte(log))
		writeFixtureFile(t, root, tc.album+"/01.flac", parsertest.FLACWithAudio(t, [16]byte{byte(i + 1)}, nil,
			"TITLE=Track", "ARTIST=Artist", "ALBUM="+tc.album, "TRACKNUMBER=1"))
	}
	scan := runFilterLifecycleScan(t, service)
	requireFilterScan(t, scan, "succeeded", 0)
	if scan.Diagnostics.Total != 0 {
		t.Errorf("抓轨日志扫描产生诊断：%+v", scan.Diagnostics)
	}
	for _, tc := range cases {
		t.Run(tc.album, func(t *testing.T) {
			var id, source, medium string
			err := f.database.QueryRowContext(t.Context(), `SELECT id,COALESCE(source_type,''),COALESCE(media_type,'')
				FROM releases WHERE source_root_id=$1 AND title=$2`, root.ID, tc.album).Scan(&id, &source, &medium)
			if err != nil {
				t.Fatal(err)
			}
			if tc.cd && (source != "CD" || medium != "CD") || !tc.cd && (source == "CD" || medium == "CD") {
				t.Errorf("发行来源/介质为 %q/%q，期望 CD 判定为 %t", source, medium, tc.cd)
			}
			wantDecisions := 0
			if tc.cd {
				wantDecisions = 2
			}
			assertDatabaseCount(t, f, `SELECT count(*) FROM release_field_decisions
				WHERE release_id=$1 AND field_key IN ('source_type','media_type') AND selected_source='rip_log'`, wantDecisions, id)
		})
	}
}

func TestPostgreSQLScanReadEACAppendedPregap(t *testing.T) {
	f := newLibraryFixture(t)
	root := insertScannerRoot(t, f, "cue-appended-pregap")
	service := scannerTestApplication(f)
	const sheet = `PERFORMER "Cue Artist"
TITLE "Cue Album"
FILE "01.flac" WAVE
  TRACK 01 AUDIO
    TITLE "First"
    INDEX 01 00:00:00
  TRACK 02 AUDIO
    TITLE "Second"
    INDEX 00 03:58:00
FILE "02.flac" WAVE
    INDEX 01 00:00:00
`
	writeFixtureFile(t, root, "Album/album.cue", []byte(sheet))
	writeFixtureFile(t, root, "Album/01.flac", parsertest.FLACWithAudio(t, [16]byte{1}, nil))
	writeFixtureFile(t, root, "Album/02.flac", parsertest.FLACWithAudio(t, [16]byte{2}, nil))

	scan := runFilterLifecycleScan(t, service)
	requireFilterScan(t, scan, "succeeded", 0)
	if scan.Diagnostics.Total != 0 {
		t.Errorf("有效的跨 FILE 间隙产生诊断：%+v", scan.Diagnostics)
	}
	assertDatabaseCount(t, f, `SELECT count(*) FROM tracks WHERE source_root_id=$1 AND source_status='present'`, 2, root.ID)
	for i, title := range []string{"First", "Second"} {
		path := fmt.Sprintf("Album/%02d.flac", i+1)
		assertDatabaseCount(t, f, `SELECT count(*) FROM tracks t JOIN media m ON m.id=t.medium_id JOIN releases r ON r.id=m.release_id
			WHERE t.source_root_id=$1 AND t.relative_path=$2 AND t.position=$3 AND t.title=$4 AND t.source_status='present'
			AND t.cue_sheet_path='Album/album.cue' AND t.cue_parent_relative_path=$2 AND t.cue_index_frames=0
			AND t.source_kind='flac_vorbis_comment' AND r.title='Cue Album'`, 1, root.ID, path, i+1, title)
	}
}

func TestPostgreSQLScanReadCueDiagnosticQuota(t *testing.T) {
	f := newLibraryFixture(t)
	root := insertScannerRoot(t, f, "cue-diagnostic-quota")
	service := scannerTestApplication(f)
	const sheet = `FILE "missing-first.flac" FLAC
  TRACK 01 AUDIO
FILE "missing-second.flac" FLAC
  TRACK 02 AUDIO
    INDEX 01 00:00:00
`
	for i := 1; i <= 102; i++ {
		writeFixtureFile(t, root, fmt.Sprintf("A/%03d.cue", i), []byte(sheet))
	}
	writeFixtureFile(t, root, "Z/01.flac", []byte("unrecognized content"))
	writeFixtureFile(t, root, "Z/02.flac", []byte("fLaC\x80\x00\x00\x22"))
	writeFixtureFile(t, root, "Z/03.flac", []byte("another unrecognized file"))
	writeFixtureFile(t, root, "Z/04.flac", []byte("fLaC\x80\x00\x00\x22"))

	scan := runFilterLifecycleScan(t, service)
	if scan.Status != "succeeded" {
		t.Fatalf("扫描终态为 %q，期望 succeeded，诊断摘要为 %+v", scan.Status, scan.Diagnostics)
	}
	requireDiagnosticCount(t, f, scan.ID, "cue_reference", 98)
	requireDiagnosticCount(t, f, scan.ID, "unsupported_format", 1)
	requireDiagnosticCount(t, f, scan.ID, "parse_failure", 1)
	assertDatabaseCount(t, f, `SELECT count(DISTINCT relative_path) FROM scan_diagnostics WHERE scan_run_id=$1 AND kind='cue_reference'`, 98, scan.ID)
	for path, kind := range map[string]string{"Z/01.flac": "unsupported_format", "Z/02.flac": "parse_failure"} {
		assertDatabaseCount(t, f, `SELECT count(*) FROM scan_diagnostics WHERE scan_run_id=$1 AND relative_path=$2 AND kind=$3`, 1, scan.ID, path, kind)
	}
	var message string
	err := f.database.QueryRowContext(t.Context(), `SELECT message FROM scan_diagnostics
		WHERE scan_run_id=$1 AND kind='cue_reference' AND relative_path='A/001.cue'`, scan.ID).Scan(&message)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(message, "missing FILE reference: missing-first.flac") || !strings.Contains(message, "3 处引用问题") {
		t.Errorf("CUE 诊断为 %q，期望首个问题示例和 3 处问题的总数", message)
	}
	report, err := service.GetScanReport(t.Context(), scan.ID, 1, 10)
	if err != nil {
		t.Fatal(err)
	}
	if report.Issues.Recorded != 100 || !report.Issues.MayBeTruncated {
		t.Errorf("报告诊断摘要为 %+v，期望 100 条且标记可能截断", report.Issues)
	}
}
