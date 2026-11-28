package metadata

import "strings"

// 顺序与 MusicBrainz 的发行组类型表一致。
var primaryAlbumTypes = [...]string{"Album", "Single", "EP", "Broadcast", "Other"}
var secondaryAlbumTypes = [...]string{"Compilation", "Soundtrack", "Spokenword", "Interview", "Audiobook", "Audio drama", "Live", "Remix", "DJ-mix", "Mixtape/Street", "Demo", "Field recording"}

// NormalizeAlbumTypes 返回首个主类型和有序的副类型。遇到未知词或相冲突的主类型时，valid 为 false。
func NormalizeAlbumTypes(values []string) (types []string, valid bool) {
	valid = true
	primary := ""
	seen := map[string]bool{}
	for _, value := range values {
		value = strings.TrimSpace(value)
		found := false
		for _, name := range primaryAlbumTypes {
			if strings.EqualFold(value, name) {
				found = true
				if primary == "" {
					primary = name
				} else if primary != name {
					valid = false
				}
				break
			}
		}
		if found {
			continue
		}
		for _, name := range secondaryAlbumTypes {
			if strings.EqualFold(value, name) {
				seen[name] = true
				found = true
				break
			}
		}
		if !found {
			valid = false
		}
	}
	if primary != "" {
		types = append(types, primary)
	}
	for _, name := range secondaryAlbumTypes {
		if seen[name] {
			types = append(types, name)
		}
	}
	return types, valid
}
