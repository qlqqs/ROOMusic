package catalog

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

// ArtistRef 的 Name 是链接文字：路径推断采用有效主名，其余保留署名原文。
// DisplayName 是艺人的有效主名。作用域拆分后的 ArtistID 由有效署名关系给出。
type ArtistRef struct {
	ArtistID    string `json:"artist_id"`
	Name        string `json:"name"`
	DisplayName string `json:"display_name"`
}

const maxArtistRefs = 100

func decodeArtistRefs(data []byte) ([]ArtistRef, error) {
	return decodeTrackArtistRefs(data, nil)
}

// 摘要的艺人文字也用于整张卡片的链接。文字与艺人链接共用同一组姓名和顺序。
func decodeArtistRefsForDisplay(data []byte, artistText *string) ([]ArtistRef, error) {
	refs, err := decodeArtistRefs(data)
	if err != nil {
		return nil, err
	}
	if artistText != nil && len(refs) > 0 {
		names := make([]string, 0, len(refs))
		for _, ref := range refs {
			names = append(names, ref.Name)
		}
		*artistText = strings.Join(names, " / ")
	}
	return refs, nil
}

func decodeTrackArtistRefs(data []byte, artistText *string) ([]ArtistRef, error) {
	// 姓名上限 4096 字节；JSON 转义最坏可放大为六倍，再加固定字段预算。
	if len(data) == 0 || len(data) > maxArtistRefs*(2*4096*6+256) || !utf8.Valid(data) {
		return nil, errors.New("invalid artist refs projection size or encoding")
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var projection []struct {
		ArtistRef
		PathInferred bool `json:"path_inferred"`
	}
	if err := decoder.Decode(&projection); err != nil {
		return nil, fmt.Errorf("decode artist refs: %w", err)
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return nil, errors.New("trailing artist refs projection")
	}
	if projection == nil || len(projection) > maxArtistRefs {
		return nil, errors.New("artist refs projection is null or exceeds bound")
	}
	seen := make(map[string]bool, len(projection))
	result := make([]ArtistRef, 0, len(projection))
	var names []string
	pathArtists := make(map[string]bool)
	for _, item := range projection {
		ref := item.ArtistRef
		if !uuid.Valid(ref.ArtistID) || !validArtistRefName(ref.Name) || !validArtistRefName(ref.DisplayName) {
			return nil, errors.New("invalid artist ref identity or name")
		}
		key := ref.ArtistID + "\x00" + ref.Name
		if seen[key] {
			return nil, errors.New("duplicate artist ref projection")
		}
		seen[key] = true
		if item.PathInferred {
			if pathArtists[ref.ArtistID] {
				continue
			}
			pathArtists[ref.ArtistID] = true
			ref.Name = ref.DisplayName
			if artistText != nil {
				names = append(names, ref.Name)
			}
		}
		result = append(result, ref)
	}
	if len(names) > 0 {
		*artistText = strings.Join(names, " / ")
	}
	return result, nil
}

func validArtistRefName(name string) bool {
	return strings.TrimSpace(name) != "" && len(name) <= 4096 && utf8.ValidString(name) && strings.IndexFunc(name, unicode.IsControl) < 0
}
