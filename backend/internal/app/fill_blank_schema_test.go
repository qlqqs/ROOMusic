package app

import (
	"encoding/json"
	"fmt"
	"regexp"
	"testing"
	"unicode/utf8"

	"github.com/qlqq/roomusic/backend/internal/catalog/metadata"
	"github.com/qlqq/roomusic/backend/internal/curation"
)

func blankBatch(scopes, files int) []curation.FillItem {
	items := make([]curation.FillItem, scopes)
	for i := range items {
		release := curation.FillRelease{ID: fmt.Sprintf("发行%d", i+1)}
		for f := 1; f <= files; f++ {
			release.Files = append(release.Files, curation.FillFile{
				ID: fmt.Sprintf("文件%d-%d", i+1, f), Path: "合成目录/曲.flac",
				Tags:        map[string][]string{"COMMENT": {"初版"}},
				RoleCredits: []metadata.ArtistTagEvidence{{Role: "composer", TagKey: "COMPOSER", OccurrenceIndex: 4, RawValue: "甲 & 乙"}},
			})
		}
		items[i] = curation.FillItem{ID: fmt.Sprintf("范围%d", i+1), Digest: fmt.Sprintf("%064x", i+1),
			Directories: []string{"合成目录"}, Releases: []curation.FillRelease{release}}
	}
	return items
}

func TestFillBlankSchemaContract(t *testing.T) {
	items := blankBatch(2, 1)
	items[0].Releases[0].Files[0].RoleCredits = append(items[0].Releases[0].Files[0].RoleCredits,
		metadata.ArtistTagEvidence{Role: "composer", TagKey: "COMPOSER", OccurrenceIndex: 7})
	items[1].Releases[0].Files[0].RoleCredits = nil
	var inputs []fillModelInput
	batch := fillTestObject{}
	for i, item := range items {
		input := newFillRow(item, i+1).modelInput
		inputs = append(inputs, input)
		// 固定答复独立列出协议字段，防止 Schema 和夹具同时漏掉一个格。
		file := fillTestObject{"title": "无", "artist": "无", "isrc": "无"}
		if i == 0 {
			file["role_credits"] = fillTestObject{"0": "无", "1": "无"}
		}
		batch[input.ID] = fillTestObject{"digest": item.Digest, "f1": file,
			"r1": fillTestObject{"album": "无", "album_artist": "无", "year": "无", "album_type": "无",
				"region": "无", "medium": "无", "edition": "无", "catalog_number": "无", "barcode": "无",
				"label": "无", "genre": "无", "release_date": "无"}}
	}
	schema := fillAnswerSchema(inputs)
	answer := fillTestObject{"items": batch}
	validate := func() error { return validateFillSchema(schema, answerJSON(t, answer)) }
	if err := validate(); err != nil {
		t.Fatal(err)
	}
	var checkKeys func(string, fillTestObject)
	checkKeys = func(path string, obj fillTestObject) {
		obj["unexpected"] = "无"
		if validate() == nil {
			t.Errorf("接受了多余键 %s.unexpected", path)
		}
		delete(obj, "unexpected")
		for key, value := range obj {
			delete(obj, key)
			if validate() == nil {
				t.Errorf("漏交 %s.%s 仍通过", path, key)
			}
			obj[key] = value
			if child, ok := value.(fillTestObject); ok {
				checkKeys(path+"."+key, child)
			}
		}
	}
	checkKeys("$", answer)
	noRoles := batch["i2"].(fillTestObject)["f1"].(fillTestObject)
	noRoles["role_credits"] = fillTestObject{"0": "无"}
	if validate() == nil {
		t.Error("无角色文件接受了角色格")
	}
}

// 按已序列化的 Schema 统计，anyOf 的候选与父节点处在同一答复层。
type blankSchemaNode struct {
	Defs       map[string]blankSchemaNode `json:"$defs"`
	Properties map[string]blankSchemaNode
	Items      *blankSchemaNode
	AnyOf      []blankSchemaNode
	Enum       []string
	Const      string
}

func TestFillBlankSchemaBounds(t *testing.T) {
	shortID := regexp.MustCompile(`^[fd][0-9]+$`)
	for _, tc := range []struct {
		items, files int
		over         bool
	}{{1, 97, false}, {8, 35, false}, {8, 650, true}} {
		t.Run(fmt.Sprintf("%dx%d", tc.items, tc.files), func(t *testing.T) {
			var inputs []fillModelInput
			for i, item := range blankBatch(tc.items, tc.files) {
				inputs = append(inputs, newFillRow(item, i+1).modelInput)
			}
			tree := fillBatchSchema(inputs)
			var root blankSchemaNode
			if err := json.Unmarshal(answerJSON(t, tree), &root); err != nil {
				t.Fatal(err)
			}
			var properties, chars, depth int
			var walk func(blankSchemaNode, int)
			walk = func(n blankSchemaNode, level int) {
				depth = max(depth, level)
				for key, def := range n.Defs {
					chars += utf8.RuneCountInString(key)
					walk(def, 1)
				}
				properties += len(n.Properties)
				for k, child := range n.Properties {
					chars += utf8.RuneCountInString(k)
					walk(child, level+1)
				}
				for _, v := range n.Enum {
					if shortID.MatchString(v) {
						t.Fatalf("Schema 枚举包含短号 %q", v)
					}
					chars += utf8.RuneCountInString(v)
				}
				chars += utf8.RuneCountInString(n.Const)
				for _, child := range n.AnyOf {
					walk(child, level)
				}
				if n.Items != nil {
					walk(*n.Items, level+1)
				}
			}
			walk(root, 1)
			got := tree.size()
			if depth > 8 || properties != got.properties || chars != got.characters {
				t.Fatalf("深度 %d，Schema 实际为 %d 属性、%d 字符，预检统计 %+v", depth, properties, chars, got)
			}
			schema := fillAnswerSchema(inputs)
			if (properties > 5000) != tc.over || chars > 120000 || (schema == nil) != tc.over || (!tc.over && len(schema) == 0) {
				t.Fatalf("属性 %d，字符 %d，Schema 长度 %d，期望属性超限 %t", properties, chars, len(schema), tc.over)
			}
			t.Logf("深度 %d，属性 %d，字符 %d", depth, properties, chars)
		})
	}
}
