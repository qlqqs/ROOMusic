package skills_test

import (
	"net/http"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	governancetools "github.com/qlqq/roomusic/backend/internal/catalog/governance/stewardtools"
	catalogtools "github.com/qlqq/roomusic/backend/internal/catalog/stewardtools"
	curationtools "github.com/qlqq/roomusic/backend/internal/curation/stewardtools"
	"github.com/qlqq/roomusic/backend/internal/identity"
	librarytools "github.com/qlqq/roomusic/backend/internal/library/stewardtools"
	operationtools "github.com/qlqq/roomusic/backend/internal/operations/stewardtools"
	"github.com/qlqq/roomusic/backend/internal/steward/apitools"
	"github.com/qlqq/roomusic/backend/internal/steward/runtime"
	"github.com/qlqq/roomusic/backend/internal/steward/skills"
	"github.com/qlqq/roomusic/backend/internal/steward/web"
)

func TestAdminQueuesSkill(t *testing.T) {
	admin := identity.User{Role: "admin"}
	content, ok := skills.Read(admin, "admin-queues")
	if !ok {
		t.Fatal("管理员读不到 admin-queues 技能")
	}
	lines := strings.Split(content, "\n")
	for _, heading := range []string{"元数据问题", "外部匹配", "待认领", "重复艺人"} {
		if !slices.Contains(lines, "## "+heading) {
			t.Errorf("admin-queues 缺少 %q 小节", heading)
		}
	}
	if _, ok := skills.Read(identity.User{Role: "user"}, "admin-queues"); ok {
		t.Error("成员读到了管理员的队列技能")
	}
}

func TestAdminQueuesExternalMatchRejectionGuidance(t *testing.T) {
	content, ok := skills.Read(identity.User{Role: "admin"}, "admin-queues")
	if !ok {
		t.Fatal("读不到 admin-queues 技能")
	}
	_, section, found := strings.Cut(content, "## 外部匹配\n")
	if !found {
		t.Fatal("缺少外部匹配小节")
	}
	section, _, _ = strings.Cut(section, "\n## ")
	for _, tc := range []struct {
		reason string
		want   []string
	}{
		{"外部资料库收录有限", []string{"匹配不到是正常结果", "查完本地线索和当前来源", "api_dismiss_match_conflict", "`reason`", "为什么没对上"}},
		{"查询超时或来源报错", []string{"核查没能完成", "保留待处理"}},
		{"已有 MusicBrainz 发行组编号", []string{"get_music_metadata", "next_offset", "fetched_at", "说明还缺哪份资料", "等用户要求重查"}},
		{"忽略冲突时", []string{"`source`", "`snapshot_id`", "专辑名、艺人、曲序", "理由"}},
		{"用 `api_list_inbox`", []string{"category=source", "`open.source.state`", "`query_error`", "api_get_match_results", "`unresolved`", "`retry_at`"}},
		{"先用 `api_recheck_release`", []string{"重新查询", "后台写回"}},
		{"仍然出错时", []string{"match_release_external", "api_dismiss_match_conflict", "`scope=release`", "整张专辑"}},
		{"用 `api_list_unmatched`", []string{"查完仍没找到就提议忽略", "file_digest", "snapshot_id", "具体理由"}},
		{"规则未通过", []string{"直接点名", "本地资料无需修改"}},
		{"严格区分版本", []string{"锁定具体版本", "分不清具体版本，就提议忽略"}},
		{"允许代表版本", []string{"曲目内容吻合", "版本差异"}},
		{"工具提示“不再提出”", []string{"先用 `api_list_operations`", "release_id", "产生标记的撤销操作", "撤销的具体对应", "再向用户说明来由"}},
		{"本地证据", []string{"确实有误", "才请用户修正", "字段和依据"}},
	} {
		t.Run(tc.reason, func(t *testing.T) {
			for _, line := range strings.Split(section, "\n") {
				if !strings.Contains(line, tc.reason) {
					continue
				}
				for _, want := range tc.want {
					if !strings.Contains(line, want) {
						t.Errorf("处置说明 %q 缺少 %q", line, want)
					}
				}
				return
			}
			t.Fatalf("外部匹配小节缺少对 %q 的处置", tc.reason)
		})
	}
}

func TestAdminQueuesToolReferences(t *testing.T) {
	content, ok := skills.Read(identity.User{Role: "admin"}, "admin-queues")
	if !ok {
		t.Fatal("读不到 admin-queues 技能")
	}

	definitions := catalogtools.StewardTools(catalog.NewStore(nil), governance.NewStore(nil))
	definitions = append(definitions, governancetools.StewardTools(nil, nil)...)
	definitions = append(definitions, librarytools.BrowseTools(nil)...)
	definitions = append(definitions, librarytools.ConfigTools(nil, nil)...)
	definitions = append(definitions, operationtools.RevertTools(nil)...)
	definitions = append(definitions, curationtools.RegroupLocalFiles(nil), curationtools.MatchReleaseExternal(nil))
	definitions = append(definitions, web.New(nil, nil, nil, nil).StewardTools()...)
	definitions = append(definitions, apitools.Definitions(http.NewServeMux(), nil, nil, nil)...)
	definitions = append(definitions, runtime.AskUserTool())
	registered := make(map[string]bool, len(definitions))
	for _, definition := range definitions {
		registered[definition.Name] = true
	}

	// 技能中的工具、字段和筛选值都用行内代码。
	fieldsAndFilters := []string{
		"plugin_unverified", "evidence", "id", "title", "artist", "release_id",
		"input_schema", "raw_tags", "inferred_fields", "issue", "basis", "basis_token", "source", "snapshot_id", "external_id", "reason",
		"fields", "uncertain", "model_rejected", "model_unverified", "grouping", "missing_tracks", "next_offset", "fetched_at",
		"summary", "same_external", "identity", "resolve_artist_identity", "verify_artist_credit", "verify_artist_merge",
		"unidentified", "correction_shelved", "inferred_value", "album_artist_track_roster", "pending_item_id",
		"artwork_unselected", "artwork_missing", "root_id", "path", "revision", "provider", "coverartarchive", "kind", "release", "release_group", "album",
		"sources", "unresolved", "query_error", "source_name", "failed_at", "retry_at", "file_digest",
	}
	inlineName := regexp.MustCompile("`([a-z][a-z0-9]*(?:_[a-z0-9]+)*)`")
	for _, match := range inlineName.FindAllStringSubmatch(content, -1) {
		name := match[1]
		if !registered[name] && !slices.Contains(fieldsAndFilters, name) {
			t.Errorf("admin-queues 引用了未注册的工具 %q", name)
		}
	}
}
