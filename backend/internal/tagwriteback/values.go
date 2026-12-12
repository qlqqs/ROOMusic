package tagwriteback

import (
	"context"
	"encoding/json"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/fieldresolve"
)

type tags map[string][]string

var releaseKeys = map[string]string{
	"title": "ALBUM", "album_artist": "ALBUMARTIST", "release_date": "DATE", "year": "DATE",
	"first_release_date": "ORIGINALDATE", "genre": "GENRE", "label": "LABEL", "catalog_number": "CATALOGNUMBER",
	"barcode": "BARCODE", "album_types": "RELEASETYPE", "media_type": "MEDIA", "country": "RELEASECOUNTRY", "artwork": "ARTWORK",
}
var trackKeys = map[string]string{
	"title": "TITLE", "artist": "ARTIST", "artists": "ARTISTS", "track_number": "TRACKNUMBER", "disc_number": "DISCNUMBER",
	"isrc": "ISRC", "works": "WORK", "lyrics": "LYRICS", "artwork": "ARTWORK",
}

var roleKeys = map[string]string{
	"composer": "COMPOSER", "lyricist": "LYRICIST", "arranger": "ARRANGER", "conductor": "CONDUCTOR", "performer": "PERFORMER",
	"producer": "PRODUCER", "remixer": "REMIXER", "engineer": "ENGINEER", "mixer": "MIXER",
}

func effectiveTags(ctx context.Context, db catalog.Queryer, releaseID string) (map[string]tags, error) {
	values, err := catalog.WritebackValues(ctx, db, releaseID, releaseKeys, trackKeys)
	if err != nil {
		return nil, err
	}
	result := map[string]tags{"": {}}
	for _, item := range values {
		out := result[item.TrackID]
		if out == nil {
			out = tags{}
			result[item.TrackID] = out
		}
		if item.Field == "role_credits" {
			var credits []fieldresolve.Credit
			if err := json.Unmarshal(item.Value, &credits); err != nil {
				return nil, err
			}
			if len(credits) == 0 {
				for _, key := range roleKeys {
					out[key] = nil
				}
			}
			for _, credit := range credits {
				if key := roleKeys[credit.Role]; key != "" {
					out[key] = append(out[key], credit.Name)
				}
			}
			continue
		}
		key := trackKeys[item.Field]
		if item.TrackID == "" {
			key = releaseKeys[item.Field]
		}
		if key == "" {
			continue
		}
		list, err := propertyValues(key, item.Value)
		if err != nil {
			return nil, err
		}
		out[key] = list
	}
	return result, nil
}

func propertyValues(key string, raw json.RawMessage) ([]string, error) {
	if string(raw) == "null" || string(raw) == `""` {
		return nil, nil
	}
	var list []string
	switch {
	case key == "ARTWORK":
		var ref fieldresolve.ArtworkRef
		if err := json.Unmarshal(raw, &ref); err != nil {
			return nil, err
		}
		if ref.Ref != "" {
			list = []string{ref.Ref}
		}
	case key == "WORK":
		var works []fieldresolve.Work
		if err := json.Unmarshal(raw, &works); err != nil {
			return nil, err
		}
		for _, work := range works {
			list = append(list, work.Title)
		}
	case raw[0] == '[':
		if err := json.Unmarshal(raw, &list); err != nil {
			return nil, err
		}
	case raw[0] == '"':
		var text string
		if err := json.Unmarshal(raw, &text); err != nil {
			return nil, err
		}
		list = []string{text}
	default:
		list = []string{string(raw)}
	}
	return list, nil
}
