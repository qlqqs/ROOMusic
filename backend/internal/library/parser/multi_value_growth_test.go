package parser

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog/metadata"
	"github.com/qlqq/roomusic/backend/internal/library/parser/parsertest"
)

// TestFLACManyGenreCommentsAreLinearAndCapped 用两万条 GENRE 注释的合成 FLAC 确认流派累积是线性的，并按 64 条封顶。
// 原写法每来一条就对已收集的全部值重跑 SplitGenres，这个规模要几十秒以上。
func TestFLACManyGenreCommentsAreLinearAndCapped(t *testing.T) {
	const distinct = 10000
	comments := make([]string, 0, 2*distinct+1)
	comments = append(comments, "TITLE=畸形流派")
	for round := range 2 {
		for index := range distinct {
			// 第二轮是全角、大小写不同的重复写法，只能被已见键去掉。
			value := fmt.Sprintf("Genre %05d", index)
			if round == 1 {
				value = fmt.Sprintf("ＧＥＮＲＥ %05d", index)
			}
			comments = append(comments, "GENRE="+value)
		}
	}
	path := filepath.Join(t.TempDir(), "genres.flac")
	if err := os.WriteFile(path, parsertest.FLACWithComments(t, comments), 0o644); err != nil {
		t.Fatal(err)
	}

	start := time.Now()
	observation, err := ParseAudioFile(path)
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if elapsed > 5*time.Second {
		t.Fatalf("parsing %d GENRE comments took %v", len(comments)-1, elapsed)
	}
	if len(observation.Genres) != maxGenres {
		t.Fatalf("genres = %d, want cap %d", len(observation.Genres), maxGenres)
	}
	for index, genre := range observation.Genres {
		if want := fmt.Sprintf("Genre %05d", index); genre != want {
			t.Fatalf("genre[%d] = %q, want %q", index, genre, want)
		}
	}
	if observation.Title != "畸形流派" {
		t.Fatalf("title = %q", observation.Title)
	}
}

// TestGenreHigherPriorityKeyResetsSeenKeys 确认更高优先级的流派键替换时，已见集合随列表一起清空。
func TestGenreHigherPriorityKeyResetsSeenKeys(t *testing.T) {
	observation := AudioObservation{}
	for _, tag := range [][2]string{{"IGNR", "Rock; Folk"}, {"GENRE", "rock; Jazz"}, {"GENRE", "JAZZ; Pop"}} {
		if err := setAudioTag(&observation, tag[0], tag[1]); err != nil {
			t.Fatal(err)
		}
	}
	finalizeTags(&observation)
	if want := []string{"rock", "Jazz", "Pop"}; !reflect.DeepEqual(observation.Genres, want) {
		t.Fatalf("genres = %#v, want %#v", observation.Genres, want)
	}
}

// TestObservationCreditsDeduplicateLinearly 确认读取阶段的署名去重是线性的，顺序与原来逐个比较时一致。
func TestObservationCreditsDeduplicateLinearly(t *testing.T) {
	const distinct = 100000
	observation := AudioObservation{Credits: []metadata.Credit{{Role: "composer", Name: "已有", Source: "tag"}}}
	start := time.Now()
	for round := range 2 {
		for index := range distinct {
			appendObservationCredit(&observation, metadata.Credit{Role: "composer", Name: fmt.Sprintf("作曲 %06d", index), Source: "tag"})
		}
		appendObservationCredit(&observation, metadata.Credit{Role: "composer", Name: "已有", Source: "tag"})
		if round == 0 && len(observation.Credits) != distinct+1 {
			t.Fatalf("credits after first round = %d", len(observation.Credits))
		}
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("appending %d credits took %v", 2*distinct, elapsed)
	}
	if len(observation.Credits) != distinct+1 {
		t.Fatalf("credits = %d, want %d", len(observation.Credits), distinct+1)
	}
	if observation.Credits[0].Name != "已有" || observation.Credits[1].Name != "作曲 000000" || observation.Credits[distinct].Name != fmt.Sprintf("作曲 %06d", distinct-1) {
		t.Fatalf("credit order changed: %v %v %v", observation.Credits[0], observation.Credits[1], observation.Credits[distinct])
	}
}

// TestObservationCreditsAfterCanonicalization 确认规整改写署名后，已见集合按新切片重建，不会漏掉或误判重复。
func TestObservationCreditsAfterCanonicalization(t *testing.T) {
	observation := AudioObservation{}
	appendObservationCredit(&observation, metadata.Credit{Role: "composer", Name: "甲", Source: "tag"})
	appendObservationCredit(&observation, metadata.Credit{Role: "lyricist", Name: "乙", Source: "tag"})
	finalizeTags(&observation)
	before := len(observation.Credits)
	for _, credit := range observation.Credits {
		appendObservationCredit(&observation, credit)
	}
	if len(observation.Credits) != before {
		t.Fatalf("existing credits appended again: %v", observation.Credits)
	}
	appendObservationCredit(&observation, metadata.Credit{Role: "arranger", Name: "丙", Source: "tag"})
	if len(observation.Credits) != before+1 {
		t.Fatalf("new credit not appended: %v", observation.Credits)
	}
}
