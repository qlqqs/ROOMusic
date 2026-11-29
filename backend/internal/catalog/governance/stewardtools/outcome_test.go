package stewardtools

import (
	"encoding/json"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/operations"
)

func TestStewardOutcomeExcludedFromArtistOperationFingerprint(t *testing.T) {
	const artistID = "a0000000-0000-4000-8000-000000000001"
	name := "执行名称"
	want := (governance.ArtistRenameRequest{ArtistID: artistID, ExpectedRevision: 1, Mode: "set", Name: &name}).Fingerprint()
	input := map[string]any{"artist_id": artistID, "expected_revision": 1, "mode": "set", "name": name}
	for _, outcome := range []json.RawMessage{
		json.RawMessage(`{"kind":"set","current":"","next":"展示名称"}`),
		json.RawMessage(`{"kind":"set","current":"","next":"另一种展示名称"}`),
	} {
		input["outcome"] = outcome
		raw, err := json.Marshal(input)
		if err != nil {
			t.Fatal(err)
		}
		command, err := (adapter{}).command("rename_artist", raw)
		if err != nil {
			t.Fatal(err)
		}
		if command.kind != operations.TypeArtistRename || command.fingerprint != want {
			t.Errorf("改法 %s 的操作类型和指纹为 %s/%s，预期 %s/%s", outcome, command.kind, command.fingerprint, operations.TypeArtistRename, want)
		}
	}
}
