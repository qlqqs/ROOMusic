package skills_test

import (
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/steward/skills"
	"github.com/qlqq/roomusic/backend/internal/steward/tool"
)

func TestBundledSkillRoleVisibility(t *testing.T) {
	reg := tool.NewRegistry()
	if err := reg.Register(skills.Tool()); err != nil {
		t.Fatal(err)
	}
	admin := identity.User{Role: "admin"}
	member := identity.User{Role: "user"}
	var memberNames []string
	for _, skill := range skills.List(member) {
		if skill.MinRole != tool.RoleMember {
			t.Errorf("成员列表含管理员技能 %s", skill.Name)
		}
		memberNames = append(memberNames, skill.Name)
	}
	if !slices.Contains(memberNames, "playlist-generation") {
		t.Fatal("成员列表缺少生成歌单技能")
	}
	for _, skill := range skills.List(admin) {
		input, err := json.Marshal(map[string]string{"name": skill.Name})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := reg.Invoke(t.Context(), tool.Caller{User: admin}, skills.LoadToolName, input); err != nil {
			t.Fatalf("管理员读取 %s：%v", skill.Name, err)
		}
		_, err = reg.Invoke(t.Context(), tool.Caller{User: member}, skills.LoadToolName, input)
		if skill.MinRole == tool.RoleMember {
			if err != nil || !slices.Contains(memberNames, skill.Name) {
				t.Errorf("成员读取 %s：%v，列表 %v", skill.Name, err, memberNames)
			}
		} else {
			var failure *tool.Error
			if !errors.As(err, &failure) || failure.Code != tool.CodeTargetNotFound || slices.Contains(memberNames, skill.Name) {
				t.Errorf("成员能发现管理员技能 %s，错误 %v", skill.Name, err)
			}
		}
	}
}
