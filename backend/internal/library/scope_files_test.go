package library

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog/ingest"
)

type scopeReadResult struct {
	Attachments         []ingest.Attachment
	AttachmentError     string
	Evidence            []string
	Diagnostics         []ripLogDiagnostic
	Signature, SignFail string
}

// readScopeCandidate 按保存流程的次序读取一个候选用到的附件、抓轨证据与签名。
func readScopeCandidate(root registeredRoot, candidate ingest.OrganizedCandidate) scopeReadResult {
	message := func(err error) string {
		if err == nil {
			return ""
		}
		return err.Error()
	}
	var result scopeReadResult
	directory := candidateAttachments(root, candidate)
	signature, err := signatureWithAttachments(root, candidate, directory)
	result.Signature, result.SignFail = signature, message(err)
	result.Evidence, result.Diagnostics = discoverCandidateRipLogEvidence(root, candidate)
	result.Attachments, err = root.readAttachments(directory)
	result.AttachmentError = message(err)
	return result
}

func looseCandidates(count int) []ingest.OrganizedCandidate {
	modified := time.Unix(1_700_000_000, 0).UTC()
	candidates := make([]ingest.OrganizedCandidate, count)
	for i := range candidates {
		path := fmt.Sprintf("Loose/%02d.flac", i)
		candidates[i] = ingest.OrganizedCandidate{
			Anchor: ingest.CandidateAnchor{Kind: ingest.CandidateLooseUnknown, Scope: "Loose", Partition: path},
			Mediums: map[int][]ingest.OrganizedTrack{1: {{Position: 1, Disc: 1, Observation: ingest.SourceObservation{
				RelativePath: path, Directory: "Loose", SourceKind: "file", SourceSize: int64(i), SourceModifiedAt: modified, ParserVersion: "1:1"}}}},
		}
	}
	// 同目录另有一张普通专辑，它还会列文件夹封面。
	candidates[count-1].Anchor = ingest.CandidateAnchor{Kind: ingest.CandidateOrdinary, Scope: "Loose"}
	return candidates
}

// 同一范围内第一个候选读过之后，目录与文件的改动对其余候选都不可见，说明它们没有再读；
// 结果与各自重读相同。换一个范围后看到新内容。
func TestScopeFilesReadOncePerScope(t *testing.T) {
	const matching = "Exact Audio Copy V1.3\nCopy OK\n"
	instant := time.Unix(1_700_000_000, 0)
	for _, broken := range []bool{false, true} {
		t.Run(fmt.Sprintf("附件损坏=%v", broken), func(t *testing.T) {
			root := registeredRoot{ID: "root", Path: t.TempDir(), filter: newScanFilter(nil)}
			image := pngArtworkOfWidth(5)
			if broken {
				image = []byte("损坏的图片")
			}
			write := func(path string, data []byte) {
				writeCandidateSignatureFile(t, root, path, string(data), instant)
			}
			write("Loose/rip.log", []byte(matching))
			write("Loose/notes.pdf", []byte("%PDF"))
			write("Loose/Scans/page.png", image)
			candidates := looseCandidates(4)
			var want []scopeReadResult
			for _, candidate := range candidates {
				want = append(want, readScopeCandidate(root, candidate))
			}
			if (want[0].AttachmentError != "") != broken || len(want[0].Evidence) != 1 || want[0].SignFail != "" || want[0].Signature == want[1].Signature {
				t.Fatalf("夹具结果有误：%+v", want[0])
			}

			root.files = newScopeFiles()
			for i, candidate := range candidates {
				if got := readScopeCandidate(root, candidate); !reflect.DeepEqual(got, want[i]) {
					t.Errorf("候选 %d 复用后 = %+v，重读为 %+v", i, got, want[i])
				}
				if i > 0 {
					continue
				}
				// 日志大小与时间不变，签名逐候选取状态时仍与原先一致。
				write("Loose/rip.log", []byte(fmt.Sprintf("%-*s", len(matching), "plain text")))
				write("Loose/Scans/page.png", pngArtworkOfWidth(9))
				write("Loose/new.pdf", []byte("%PDF"))
				write("Loose/new.log", []byte(matching))
			}

			root.files = newScopeFiles()
			got := readScopeCandidate(root, candidates[0])
			if got.AttachmentError != "" || len(got.Attachments) != 3 || got.Attachments[0].Width != 9 || !reflect.DeepEqual(got.Evidence, []string{"Loose/new.log"}) {
				t.Errorf("新范围没有重新读取：%+v", got)
			}
		})
	}
}

// 日志读不了时每个候选都记同样的诊断；中途恢复权限也不改变本范围内的结果。
func TestScopeFilesKeepReadErrors(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root 不受文件权限限制")
	}
	root := registeredRoot{ID: "root", Path: t.TempDir(), filter: newScanFilter(nil)}
	writeCandidateSignatureFile(t, root, "Loose/rip.log", "Exact Audio Copy", time.Unix(1_700_000_000, 0))
	log := filepath.Join(root.Path, "Loose/rip.log")
	chmod := func(mode os.FileMode) {
		if err := os.Chmod(log, mode); err != nil {
			t.Fatal(err)
		}
	}
	chmod(0)
	candidates := looseCandidates(3)
	var want []scopeReadResult
	for _, candidate := range candidates {
		want = append(want, readScopeCandidate(root, candidate))
	}
	if len(want[0].Diagnostics) != 1 || want[0].Diagnostics[0].Kind != "rip_log_unreadable" {
		t.Fatalf("夹具没有产生日志诊断：%+v", want[0])
	}
	root.files = newScopeFiles()
	for i, candidate := range candidates {
		if got := readScopeCandidate(root, candidate); !reflect.DeepEqual(got, want[i]) {
			t.Errorf("候选 %d 复用后 = %+v，重读为 %+v", i, got, want[i])
		}
		chmod(0o644)
	}
}
