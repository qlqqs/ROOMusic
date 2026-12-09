package app

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/curation"
)

// 发送给模型时按发行提取相同标签；报告与出处核对继续读取完整文件。
func (input fillModelInput) MarshalJSON() ([]byte, error) {
	type modelRole struct {
		Role       string `json:"role"`
		Tag        string `json:"tag_key"`
		ValueIndex int    `json:"value_index"`
	}
	type modelFile struct {
		curation.FillFile
		Roles   []modelRole `json:"role_credits,omitempty"`
		NonReal []string    `json:"non_real_tag_keys,omitempty"`
	}
	type modelRelease struct {
		curation.FillRelease
		Common map[string][]string `json:"common_tags,omitempty"`
		Files  []modelFile         `json:"files"`
	}
	releases := make([]modelRelease, 0, len(input.Releases))
	for _, r := range input.Releases {
		release := modelRelease{FillRelease: r}
		for _, f := range r.Files {
			file := modelFile{FillFile: f}
			file.Tags = maps.Clone(f.Tags)
			file.Scan = maps.Clone(f.Scan)
			file.ScanTags.Comments = nil
			file.Real = nil
			for key := range file.Tags {
				if strings.HasPrefix(strings.ToLower(key), "mb_") {
					delete(file.Tags, key)
					continue
				}
				// 原始署名键随容器而变，真实标签表以语义字段为键。
				if !realFillTag(f, key) {
					file.NonReal = append(file.NonReal, key)
				}
			}
			slices.Sort(file.NonReal)
			for _, role := range f.RoleCredits {
				values := file.Tags[role.TagKey]
				index := slices.Index(values, role.RawValue)
				if index < 0 {
					if file.Tags == nil {
						file.Tags = map[string][]string{}
					}
					index = len(values)
					file.Tags[role.TagKey] = append(slices.Clone(values), role.RawValue)
				}
				file.Roles = append(file.Roles, modelRole{role.Role, role.TagKey, index})
				if file.Scan[role.Role] == role.RawValue {
					delete(file.Scan, role.Role)
				}
			}
			if len(release.Files) == 0 {
				release.Common = maps.Clone(file.Tags)
			} else {
				for key, values := range release.Common {
					if !slices.Equal(values, file.Tags[key]) {
						delete(release.Common, key)
					}
				}
			}
			release.Files = append(release.Files, file)
		}
		for i := range release.Files {
			for key := range release.Common {
				delete(release.Files[i].Tags, key)
			}
		}
		releases = append(releases, release)
	}
	type plainInput fillModelInput
	return json.Marshal(struct {
		plainInput
		Releases []modelRelease `json:"releases"`
	}{plainInput(input), releases})
}

func realFillTag(file curation.FillFile, key string) bool {
	if len(file.Real[key]) > 0 {
		return true
	}
	for _, role := range file.RoleCredits {
		if role.TagKey == key {
			return true
		}
	}
	if _, observed := file.Scan[key]; observed {
		return false
	}
	for _, comment := range file.ScanTags.Comments {
		if comment.Key == key {
			return false
		}
	}
	// 主署名可来自 ARTIST、TPE1、PERFORMER 等不同的原始标签键。
	for _, v := range file.Tags[key] {
		if slices.Contains(file.Real["artist"], v) || slices.Contains(file.Real["album_artist"], v) {
			return true
		}
	}
	return false
}
