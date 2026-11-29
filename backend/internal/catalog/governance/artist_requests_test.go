package governance

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/operations"
)

const testArtistA = "ab000000-0000-4000-8000-000000000001"
const testArtistB = "ab000000-0000-4000-8000-000000000002"

func TestArtistRequestNormalization(t *testing.T) {
	for _, name := range []string{"", " \u00a0 ", "a\nb", "a\tb", "a\x00", strings.Repeat("x", 4097), string([]byte{0xff})} {
		if _, err := NormalizeArtistName(name); err == nil {
			t.Fatalf("accepted invalid name %q", name)
		}
	}
	name, err := NormalizeArtistName("  Beyoncé\u00a0  张三  ")
	if err != nil || name != "Beyoncé 张三" {
		t.Fatalf("name=%q err=%v", name, err)
	}
	a := ArtistSplitRequest{ArtistID: testArtistA, ExpectedRevision: 2, ArtistSplitScope: ArtistSplitScope{Mode: "aliases", NameKeyIDs: []string{strings.ToUpper(testArtistB), testArtistA, testArtistB}}, Basis: strings.Repeat("a", 64), Target: ArtistSplitTarget{Kind: "restore", ArtistID: testArtistB, ExpectedRevision: 3}}
	b := a
	b.NameKeyIDs = []string{testArtistA, testArtistB}
	if err := a.Normalize(); err != nil {
		t.Fatal(err)
	}
	if err := b.Normalize(); err != nil {
		t.Fatal(err)
	}
	if a.Fingerprint() != b.Fingerprint() {
		t.Fatal("set ordering affects fingerprint")
	}
	b.Target.ExpectedRevision++
	if a.Fingerprint() == b.Fingerprint() {
		t.Fatal("restore revision omitted")
	}
	b = a
	b.ArtistID = testArtistB
	if a.Fingerprint() == b.Fingerprint() {
		t.Fatal("route target omitted")
	}
	for _, scope := range []ArtistSplitScope{{Mode: "aliases"}, {Mode: "albums", NameKeyIDs: []string{testArtistA}}, {Mode: "aliases", NameKeyIDs: []string{testArtistA}, GroupIDs: []string{testArtistB}}, {Mode: "other", NameKeyIDs: []string{testArtistA}}, {Mode: "aliases", NameKeyIDs: []string{"bad"}}} {
		if scope.Normalize() == nil {
			t.Fatalf("accepted scope %+v", scope)
		}
	}
	ignored := true
	p := ArtistCandidateIgnoreRequest{ArtistID: testArtistA, ExpectedRevision: 1, OtherArtistID: testArtistB, OtherExpectedRevision: 1, Ignored: &ignored, KeyPairs: []ArtistKeyPair{{testArtistB, testArtistA}, {testArtistA, testArtistB}}}
	if err := p.Normalize(); err != nil || len(p.KeyPairs) != 1 || p.KeyPairs[0].LeftKeyID != testArtistA {
		t.Fatalf("pairs %+v: %v", p, err)
	}
}
func TestArtistSplitNeverReverts(t *testing.T) {
	_, err := (ArtistSplitKind{}).Revert(context.Background(), nil, "", operations.Record{})
	status, code, _ := operations.Problem(err)
	if status != 409 || code != "not_revertible" {
		t.Fatal(err)
	}
}
func TestArtistDescriptionRejectsDamagedState(t *testing.T) {
	before := emptyArtistState()
	after := emptyArtistState()
	after.Artists = []artistIdentity{{ID: testArtistA, Name: "甲", Revision: 2}}
	after.Changes = map[string]any{"kind": operations.TypeArtistRename, "from": map[string]string{"name": "原名", "source": "auto"}, "to": map[string]string{"name": "甲", "source": "manual"}}
	b, _ := json.Marshal(before)
	a, _ := json.Marshal(after)
	record := operations.Record{TargetID: testArtistA, Type: operations.TypeArtistRename, Before: b, After: a}
	if value, name := decodeArtistChanges(record); value == nil || name != "甲" {
		t.Fatal("valid description rejected")
	}
	for _, raw := range []string{`{}`, `{"schema_version":1,"changes":{"kind":"artist_merge","source":null}}`, `{"schema_version":1,"changes":{"kind":"artist_rename","path":"/private/music"}}`, `{"schema_version":2}`, `{"schema_version":1,"changes":{"kind":"artist_rename","from":{"name":"x","source":"invalid"},"to":{"name":"y","source":"auto"}}}`} {
		record.After = []byte(raw)
		if value, _ := decodeArtistChanges(record); value != nil {
			t.Fatalf("bad state accepted %s", raw)
		}
	}
}

func TestExternalArtistCandidateIgnoreRequest(t *testing.T) {
	ignored, restored := true, false
	valid := ArtistCandidateIgnoreRequest{
		ArtistID: testArtistA, ExpectedRevision: 1, OtherArtistID: testArtistB, OtherExpectedRevision: 1,
		Ignored: &ignored, ExternalID: "10000000-0000-4000-8000-000000000001", KeyPairs: []ArtistKeyPair{},
	}
	for _, tc := range []struct {
		name     string
		external string
		ignored  *bool
		pairs    []ArtistKeyPair
		want     bool
	}{
		{"空名字键对", valid.ExternalID, &ignored, []ArtistKeyPair{}, true},
		{"省略名字键对", valid.ExternalID, &ignored, nil, true},
		{"同时提交两个候选依据", valid.ExternalID, &ignored, []ArtistKeyPair{{testArtistA, testArtistB}}, false},
		{"省略忽略状态", valid.ExternalID, nil, nil, false},
		{"通过忽略入口恢复", valid.ExternalID, &restored, nil, false},
		{"缺少候选依据", "", &ignored, nil, false},
		{"编号含空字符", "external\x00id", &ignored, nil, false},
		{"编号超过上限", strings.Repeat("a", 129), &ignored, nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			request := valid
			request.ExternalID, request.Ignored, request.KeyPairs = tc.external, tc.ignored, tc.pairs
			err := request.Normalize()
			if (err == nil) != tc.want {
				t.Fatalf("外部艺人忽略请求校验：%v", err)
			}
			if tc.want && request.Fingerprint() != valid.Fingerprint() {
				t.Fatal("同一忽略意图的幂等摘要不同")
			}
		})
	}
	changed := valid
	changed.ExternalID = "10000000-0000-4000-8000-000000000002"
	if changed.Fingerprint() == valid.Fingerprint() {
		t.Fatal("幂等摘要缺少外部艺人编号")
	}
}
