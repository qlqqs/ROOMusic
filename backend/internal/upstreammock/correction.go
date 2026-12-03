package upstreammock

import (
	"encoding/json"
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
			ID    string `json:"release_id"`
			Files []struct {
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
	rows := make([]object, 0, len(items))
	for _, item := range items {
		fields := []object{}
		card := object{}
		directoryIDs := make(map[string]string, len(item.Directories))
		for _, directory := range item.Directories {
			directoryIDs[directory.Path] = directory.ID
		}
		for _, release := range item.Releases {
			album := object{}
			for _, key := range strings.Fields("album album_artist year album_type region medium edition catalog_number barcode label genre release_date") {
				album[key] = "none"
			}
			card[release.ID] = album
			for _, file := range release.Files {
				f := object{"title": "none", "artist": "none", "isrc": "none"}
				if len(file.RoleCredits) > 0 {
					roles := object{}
					for i := range file.RoleCredits {
						roles[strconv.Itoa(i)] = "none"
					}
					f["role_credits"] = roles
				}
				card[file.ID] = f
			}
			if len(release.Files) == 0 {
				continue
			}
			var field object
			for _, file := range release.Files {
				if quote := file.Readings[encoding]["album"]; encoding != "" && quote != "" {
					field = correctionAlbumField(release.ID, strings.TrimSpace(quote),
						object{"file_id": file.ID, "tag": "album", "encoding": encoding, "quote": quote})
					break
				}
				tag, quote := correctionTag(file.Tags, "album")
				if quote == "" {
					continue
				}
				value := strings.TrimSpace(quote)
				for _, role := range []string{"album_artist", "albumartist", "artist"} {
					_, artist := correctionTag(file.Tags, role)
					if artist = strings.TrimSpace(artist); artist != "" {
						if remainder, ok := strings.CutPrefix(value, artist+" - "); ok && strings.TrimSpace(remainder) != "" {
							value = strings.TrimSpace(remainder)
							break
						}
					}
				}
				field = correctionAlbumField(release.ID, value, object{"file_id": file.ID, "tag": tag, "quote": quote})
				break
			}
			if field == nil {
				file := release.Files[0]
				dir := path.Dir(file.Path)
				if dir == "." || dir == "/" {
					continue
				}
				quote := path.Base(dir)
				source := object{"segment": strings.Count(dir, "/"), "quote": quote}
				if id := directoryIDs[dir]; id != "" {
					source["directory_id"] = id
				} else {
					source["file_id"] = file.ID
				}
				field = correctionAlbumField(release.ID, strings.TrimSpace(quote), source)
			}
			fields = append(fields, field)
			album["album"] = "new"
		}
		rows = append(rows, object{"item_id": item.ID, "digest": item.Digest, "status": card, "fields": fields, "hints": []object{}})
	}
	raw, _ := json.Marshal(object{"items": rows})
	return reply{Text: string(raw)}
}

func correctionAlbumField(target, value string, source object) object {
	return object{"target": target, "field": "album", "value": value, "source": source}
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
