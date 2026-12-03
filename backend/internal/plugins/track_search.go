package plugins

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strconv"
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
	header, items, ok := decodeSearch(p, raw, limit, false, (*trackDecoder).candidate)
	return sources.TrackSearchResult{Total: header.total, TotalKnown: header.totalKnown, Complete: header.complete, Items: items}, ok
}

type searchHeader struct {
	total                int
	totalKnown, complete *bool
}

func decodeSearch[T any](p *Source, raw []byte, limit int, allowEmpty bool, decode func(*trackDecoder, trackObject) T) (searchHeader, []T, bool) {
	if !utf8.Valid(raw) {
		return searchHeader{}, nil, false
	}
	d := trackDecoder{source: p}
	obj := d.object(raw)
	entries := trackValue[[]json.RawMessage](&d, obj.take("items"))
	total := obj.take("total")
	header := searchHeader{total: d.count(total), totalKnown: d.boolean(obj.take("total_known")), complete: d.boolean(obj.take("complete"))}
	if d.invalid || len(obj.fields) != 0 || total == nil || entries == nil || !allowEmpty && len(entries) == 0 || len(entries) > limit || header.total < len(entries) {
		return searchHeader{}, nil, false
	}
	items := make([]T, 0, len(entries))
	dropped := DroppedItems{}
	for i, raw := range entries {
		d := trackDecoder{source: p, path: "/items/" + strconv.Itoa(i)}
		item := readTrackObject(&d, raw, func(obj trackObject) T { return decode(&d, obj) })
		if d.invalid {
			dropped.Count++
			if dropped.FirstReason == "" {
				dropped.FirstReason = d.reason
			}
			continue
		}
		items = append(items, item)
	}
	if dropped.Count > 0 {
		p.droppedItems.Store(&dropped)
	} else {
		p.droppedItems.Store(nil)
	}
	return header, items, true
}

type trackDecoder struct {
	source  *Source
	invalid bool
	path    string
	reason  string
}

func (d *trackDecoder) fail(path string) {
	if !d.invalid {
		d.reason = fmt.Sprintf("%s 字段无效", path)
	}
	d.invalid = true
}

type trackObject struct {
	fields map[string]json.RawMessage
	d      *trackDecoder
	path   string
}

func (d *trackDecoder) object(raw json.RawMessage) trackObject {
	return trackObject{fields: trackValue[map[string]json.RawMessage](d, raw), d: d, path: d.path}
}

// 取过的字段从对象移除，解码结束时剩余的键都是未声明字段。
func (obj trackObject) take(key string) json.RawMessage {
	obj.d.path = obj.path + "/" + key
	value := obj.fields[key]
	delete(obj.fields, key)
	return value
}

func (obj trackObject) fail(key string) {
	obj.d.fail(obj.path + "/" + key)
}

func trackValue[T any](d *trackDecoder, raw json.RawMessage) T {
	var v T
	if len(raw) != 0 && (raw[0] == 'n' || json.Unmarshal(raw, &v) != nil) {
		d.fail(d.path)
	}
	return v
}

func readTrackObject[T any](d *trackDecoder, raw json.RawMessage, decode func(trackObject) T) T {
	obj := d.object(raw)
	value := decode(obj)
	if len(obj.fields) != 0 {
		d.fail(obj.path)
	}
	return value
}

func trackList[T any](d *trackDecoder, raw json.RawMessage, item func(json.RawMessage) T) []T {
	values := trackValue[[]json.RawMessage](d, raw)
	if values == nil {
		return nil
	}
	path := d.path
	items := make([]T, len(values))
	for i, v := range values {
		d.path = path + "/" + strconv.Itoa(i)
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
		d.fail(d.path)
	}
	return v
}

func (d *trackDecoder) id(raw json.RawMessage) string {
	v := d.text(raw)
	if utf8.RuneCountInString(v) > maxExternalIDRunes {
		d.fail(d.path)
	}
	return v
}

func (d *trackDecoder) count(raw json.RawMessage) int {
	v := trackValue[int](d, raw)
	if v < 0 {
		d.fail(d.path)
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
		d.fail(d.path)
	}
	return v
}

func (d *trackDecoder) url(raw json.RawMessage) string {
	v := d.text(raw)
	if v != "" {
		if _, ok := webURL(v); !ok {
			d.fail(d.path)
		}
	}
	return v
}

func (d *trackDecoder) imageURL(raw json.RawMessage) string {
	v := d.text(raw)
	if v != "" {
		if _, _, _, err := d.source.imageEndpoint(v); err != nil {
			d.fail(d.path)
		}
	}
	return v
}
