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
	for _, heading := range []string{"元数据问题", "外部匹配（有冲突）", "待认领", "重复艺人"} {
		if !slices.Contains(lines, "## "+heading) {
			t.Errorf("admin-queues 缺少 %q 小节", heading)
		}
	}
	if _, ok := skills.Read(identity.User{Role: "user"}, "admin-queues"); ok {
		t.Error("成员读到了管理员的队列技能")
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
	definitions = append(definitions, librarytools.ConfigTools(nil, nil, nil)...)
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
		"input_schema", "raw_tags", "inferred_fields", "issue", "basis", "basis_token", "source", "snapshot_id", "external_id", "reason",
		"fields", "uncertain", "model_external_mismatch", "model_rejected", "grouping", "missing_tracks",
	}
	inlineName := regexp.MustCompile("`([a-z][a-z0-9]*(?:_[a-z0-9]+)*)`")
	for _, match := range inlineName.FindAllStringSubmatch(content, -1) {
		name := match[1]
		if !registered[name] && !slices.Contains(fieldsAndFilters, name) {
			t.Errorf("admin-queues 引用了未注册的工具 %q", name)
		}
	}
}
