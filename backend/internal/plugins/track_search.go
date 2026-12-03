package plugins

import (
	"context"
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/qlqq/roomusic/backend/internal/sources"
)

const maxExternalIDRunes = 128

func (p *Source) SearchTracks(ctx context.Context, q sources.TrackSearchQuery) (sources.TrackSearchResult, error) {
	if !slices.Contains(p.Capabilities, sources.TrackSearch) {
		return sources.TrackSearchResult{}, sources.ErrUnavailable
	}
	limit := 10
	if q.Limit != nil {
		limit = *q.Limit
	}
	if limit < 1 || limit > 50 || q.DurationSeconds < 0 {
		return sources.TrackSearchResult{}, sources.ErrInvalidQuery
	}
	if strings.TrimSpace(q.Title) == "" {
		return sources.TrackSearchResult{}, sources.ErrNotFound
	}
	q.Limit = &limit
	var result sources.TrackSearchResult
	err := p.callDecoded(ctx, string(sources.TrackSearch), q, func(raw []byte) bool {
		var ok bool
		result, ok = p.decodeTrackSearch(raw, limit)
		return ok
	})
	if err != nil {
		return sources.TrackSearchResult{}, err
	}
	return result, nil
}

func (p *Source) decodeTrackSearch(raw []byte, limit int) (sources.TrackSearchResult, bool) {
	if !utf8.Valid(raw) {
		return sources.TrackSearchResult{}, false
	}
	d := trackDecoder{source: p}
	obj := trackValue[trackObject](&d, raw)
	entries := trackValue[[]json.RawMessage](&d, obj.take("items"))
	result := sources.TrackSearchResult{
		Total: d.count(obj.take("total")), TotalKnown: d.boolean(obj.take("total_known")), Complete: d.boolean(obj.take("complete")),
	}
	if d.invalid || len(obj) != 0 || len(entries) == 0 || len(entries) > limit || result.Total < len(entries) {
		return sources.TrackSearchResult{}, false
	}
	result.Items = make([]sources.TrackCandidate, len(entries))
	for i, v := range entries {
		result.Items[i] = readTrackObject(&d, v, d.candidate)
		if d.invalid {
			return sources.TrackSearchResult{}, false
		}
	}
	return result, true
}

type trackDecoder struct {
	source  *Source
	invalid bool
}

type trackObject map[string]json.RawMessage

// 取过的字段从对象移除，解码结束时剩余的键都是未声明字段。
func (obj trackObject) take(key string) json.RawMessage {
	value := obj[key]
	delete(obj, key)
	return value
}

func trackValue[T any](d *trackDecoder, raw json.RawMessage) T {
	var v T
	if len(raw) != 0 && (raw[0] == 'n' || json.Unmarshal(raw, &v) != nil) {
		d.invalid = true
	}
	return v
}

func readTrackObject[T any](d *trackDecoder, raw json.RawMessage, decode func(trackObject) T) T {
	obj := trackValue[trackObject](d, raw)
	value := decode(obj)
	if len(obj) != 0 {
		d.invalid = true
	}
	return value
}

func trackList[T any](d *trackDecoder, raw json.RawMessage, item func(json.RawMessage) T) []T {
	values := trackValue[[]json.RawMessage](d, raw)
	if values == nil {
		return nil
	}
	items := make([]T, len(values))
	for i, v := range values {
		items[i] = item(v)
	}
	return items
}

func trackObjects[T any](d *trackDecoder, raw json.RawMessage, decode func(trackObject) T) []T {
	return trackList(d, raw, func(item json.RawMessage) T { return readTrackObject(d, item, decode) })
}

func trackOptional[T any](d *trackDecoder, raw json.RawMessage, decode func(trackObject) T) *T {
	if raw == nil {
		return nil
	}
	v := readTrackObject(d, raw, decode)
	return &v
}

func (d *trackDecoder) text(raw json.RawMessage) string {
	return trackValue[string](d, raw)
}

func (d *trackDecoder) name(raw json.RawMessage) string {
	v := d.text(raw)
	if strings.TrimSpace(v) == "" {
		d.invalid = true
	}
	return v
}

func (d *trackDecoder) id(raw json.RawMessage) string {
	v := d.text(raw)
	if utf8.RuneCountInString(v) > maxExternalIDRunes {
		d.invalid = true
	}
	return v
}

func (d *trackDecoder) count(raw json.RawMessage) int {
	v := trackValue[int](d, raw)
	if v < 0 {
		d.invalid = true
	}
	return v
}

func (d *trackDecoder) boolean(raw json.RawMessage) *bool {
	return trackValue[*bool](d, raw)
}

var trackDate = regexp.MustCompile(`^[0-9]{4}(-(0[1-9]|1[0-2])(-(0[1-9]|[12][0-9]|3[01]))?)?$`)
var identifierScheme = regexp.MustCompile(`^[a-z][a-z0-9._-]*$`)

func (d *trackDecoder) date(raw json.RawMessage) string {
	v := d.text(raw)
	if v != "" && !trackDate.MatchString(v) {
		d.invalid = true
	}
	return v
}

func (d *trackDecoder) url(raw json.RawMessage) string {
	v := d.text(raw)
	if v != "" {
		if _, ok := webURL(v); !ok {
			d.invalid = true
		}
	}
	return v
}

func (d *trackDecoder) imageURL(raw json.RawMessage) string {
	v := d.text(raw)
	if v != "" {
		if _, _, _, err := d.source.imageEndpoint(v); err != nil {
			d.invalid = true
		}
	}
	return v
}
