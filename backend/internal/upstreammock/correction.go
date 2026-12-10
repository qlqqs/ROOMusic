package upstreammock

import (
	"encoding/json"
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"
)

func correctionReply(input, encoding string) reply {
	var items []struct {
		ID          string `json:"item_id"`
		Digest      string `json:"digest"`
		Directories []struct {
			ID   string `json:"directory_id"`
			Path string
		}
		Releases []struct {
			CommonTags map[string][]string `json:"common_tags"`
			ID         string              `json:"release_id"`
			Files      []struct {
				ID          string `json:"file_id"`
				Path        string
				Tags        map[string][]string
				Readings    map[string]map[string]string
				RoleCredits []json.RawMessage `json:"role_credits"`
			}
		}
	}
	if json.Unmarshal([]byte(input), &items) != nil {
		return reply{Text: "修正请求中的范围数组无效。"}
	}
	rows := object{}
	for _, item := range items {
		row := object{"digest": item.Digest, "hints": []object{}}
		rows[item.ID] = row
		directoryIDs := make(map[string]string, len(item.Directories))
		for _, directory := range item.Directories {
			directoryIDs[directory.Path] = directory.ID
		}
		for _, release := range item.Releases {
			album := object{}
			for _, key := range strings.Fields("album album_artist year album_type region medium edition catalog_number barcode label genre release_date") {
				album[key] = "无"
			}
			row[release.ID] = album
			for _, file := range release.Files {
				f := object{"title": "无", "artist": "无", "isrc": "无"}
				if len(file.RoleCredits) > 0 {
					roles := object{}
					for i := range file.RoleCredits {
						roles[strconv.Itoa(i)] = "无"
					}
					f["role_credits"] = roles
				}
				row[file.ID] = f
			}
			if len(release.Files) == 0 {
				continue
			}
			var field object
			for _, file := range release.Files {
				if quote := file.Readings[encoding]["album"]; encoding != "" && quote != "" {
					field = correctionAlbumField(strings.TrimSpace(quote),
						object{"kind": "encoded_tag", "id": file.ID, "tag": "album", "encoding": encoding, "segment": 0, "quote": quote})
					break
				}
				tags := make(map[string][]string, len(file.Tags)+len(release.CommonTags))
				maps.Copy(tags, release.CommonTags)
				maps.Copy(tags, file.Tags)
				tag, quote := correctionTag(tags, "album")
				if quote == "" {
					continue
				}
				value := strings.TrimSpace(quote)
				for _, role := range []string{"album_artist", "albumartist", "artist"} {
					_, artist := correctionTag(tags, role)
					if artist = strings.TrimSpace(artist); artist != "" {
						if remainder, ok := strings.CutPrefix(value, artist+" - "); ok && strings.TrimSpace(remainder) != "" {
							value = strings.TrimSpace(remainder)
							break
						}
					}
				}
				field = correctionAlbumField(value, object{"kind": "tag", "id": file.ID, "tag": tag, "encoding": "", "segment": 0, "quote": quote})
				break
			}
			if field == nil {
				file := release.Files[0]
				dir := path.Dir(file.Path)
				if dir == "." || dir == "/" {
					continue
				}
				quote := path.Base(dir)
				source := object{"kind": "path", "id": file.ID, "tag": "", "encoding": "", "segment": strings.Count(dir, "/"), "quote": quote}
				if id := directoryIDs[dir]; id != "" {
					source["kind"], source["id"] = "directory_path", id
				}
				field = correctionAlbumField(strings.TrimSpace(quote), source)
			}
			album["album"] = field
		}
	}
	raw, _ := json.Marshal(object{"items": rows})
	return reply{Text: string(raw)}
}

func correctionAlbumField(value string, source object) object {
	return object{"value": value, "source": source}
}

func correctionTag(tags map[string][]string, name string) (string, string) {
	keys := make([]string, 0, len(tags))
	for key := range tags {
		if strings.EqualFold(key, name) {
			keys = append(keys, key)
		}
	}
	slices.Sort(keys)
	for _, key := range keys {
		for _, quote := range tags[key] {
			if strings.TrimSpace(quote) != "" {
				return key, quote
			}
		}
	}
	return "", ""
}
