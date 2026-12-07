package diagnostics

import (
	"fmt"
	"log/slog"
	"reflect"
	"strings"
)

const maxDetailBytes = 8 << 10

type logDetail struct {
	values map[string]string
	size   int
}

func (d *logDetail) add(key, value string) {
	value = RedactLogDetail(value)
	size := d.size - len(d.values[key]) + len(value)
	if size > maxDetailBytes {
		return
	}
	if d.values == nil {
		d.values = make(map[string]string, 3)
	}
	d.values[key] = value
	d.size = size
}

func detailText(v slog.Value) (text string, ok bool) {
	// 单个 Error 方法出错时仍保留该记录的其他字段。
	defer func() { _ = recover() }()
	switch value := v.Any().(type) {
	case error:
		return value.Error(), true
	case string:
		return value, true
	default:
		// fmt.Sprint 会省略结构体字段名，先按原字段名检查，避免格式化后失去屏蔽依据。
		if v.Kind() == slog.KindAny && sensitiveMember(reflect.ValueOf(value), 0) {
			return "[redacted]", true
		}
		return fmt.Sprint(value), true
	}
}

func sensitiveMember(value reflect.Value, depth int) bool {
	if !value.IsValid() {
		return false
	}
	if depth > 8 {
		return true
	}
	switch value.Kind() {
	case reflect.Interface, reflect.Pointer:
		return !value.IsNil() && sensitiveMember(value.Elem(), depth+1)
	case reflect.Struct:
		for i := 0; i < value.NumField(); i++ {
			field := value.Type().Field(i)
			name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
			if CredentialKey(field.Name) || CredentialKey(name) || sensitiveMember(value.Field(i), depth+1) {
				return true
			}
		}
	case reflect.Map:
		entries := value.MapRange()
		for entries.Next() {
			if entries.Key().Kind() == reflect.String && CredentialKey(entries.Key().String()) || sensitiveMember(entries.Value(), depth+1) {
				return true
			}
		}
	case reflect.Array, reflect.Slice:
		for i := 0; i < value.Len(); i++ {
			if sensitiveMember(value.Index(i), depth+1) {
				return true
			}
		}
	}
	return false
}

// 数值字段只接受数值，避免把同名业务文本带入导出。
func safeLogKey(key string) (text, number bool) {
	if len(key) > 128 {
		return false, false
	}
	if strings.HasSuffix(key, "_id") {
		return true, false
	}
	switch key {
	case "event", "module", "level", "msg", "kind", "status", "reason", "tool", "mode", "source_kind", "outcome", "error_code", "error_kind", "route_template", "subsonic_endpoint", "client_route", "method", "mime_type", "category", "stage", "trigger", "direction", "capability", "phase", "yield_status", "operation":
		return true, key == "status"
	case "count", "total", "bytes", "duration_ms", "response_bytes", "status_code", "exit_code", "keep_days", "keep_count",
		"conversations", "analyzed", "completed", "written", "batch_size", "skipped_current", "batch_ms", "yield_ms", "elapsed_ms", "eta_ms", "live_updated",
		"target_generation", "from_version", "to_version", "version", "textnorm_version", "search_projection_version", "artist_projection_version",
		"track_budget", "name_budget", "estimated_tracks", "estimated_input_names", "files_parsed", "parse_cache_hits", "parse_cache_writes", "candidates_written", "candidates_skipped", "artwork_deferred_loads",
		"matched", "rebound", "ambiguous_keys", "content_replaced", "deferred_scopes", "fingerprints_borrowed", "fingerprints_computed", "fingerprints_reused", "fingerprint_failures", "scope_failures",
		"input_tokens_before", "input_tokens_after", "input_limit", "folded_results",
		"step", "steps", "input_tokens", "output_tokens", "usage_known_steps", "search_count", "failed_count", "result_count", "approved", "rejected", "needs_human_confirmation":
		return false, true
	default:
		return false, false
	}
}

// 持久日志保留计量字段和令牌记录 ID，实际令牌及其他凭据键仍须屏蔽。
func persistentCredentialExempt(key string) bool {
	_, metric := safeLogKey(key)
	return metric || key == "token_id"
}

func redactAttr(target map[string]any, detail *logDetail, prefix string, attr slog.Attr, depth int, budget *int) {
	if *budget <= 0 || depth > 8 {
		return
	}
	*budget--
	key := attr.Key
	if prefix != "" {
		key = prefix
		if attr.Key != "" {
			key += "." + attr.Key
		}
	}
	if attr.Value.Kind() == slog.KindGroup && !CredentialKey(attr.Key) {
		for _, child := range attr.Value.Group() {
			redactAttr(target, detail, key, child, depth+1, budget)
			if *budget <= 0 {
				break
			}
		}
		return
	}
	allowText, allowNumber := safeLogKey(attr.Key)
	if prefix != "" || (!allowText && !allowNumber) {
		if len(key) > 128 || key == "" {
			return
		}
		if CredentialKey(key) {
			detail.add(key, "[redacted]")
		} else if value, ok := detailText(attr.Value); ok {
			detail.add(key, value)
		}
		return
	}
	storeLogField(target, attr, allowText, allowNumber)
}

func storeLogField(target map[string]any, attr slog.Attr, allowText, allowNumber bool) {
	if attr.Value.Kind() == slog.KindString && allowText {
		value := redactField(attr.Value.String(), attr.Key)
		if attr.Key == "msg" {
			if _, fixed := fixedLogMessages[attr.Value.String()]; !fixed {
				value = "[omitted]"
			}
		}
		target[attr.Key] = value
		return
	}
	if !allowNumber {
		return
	}
	switch attr.Value.Kind() {
	case slog.KindInt64:
		target[attr.Key] = attr.Value.Int64()
	case slog.KindUint64:
		target[attr.Key] = attr.Value.Uint64()
	case slog.KindFloat64:
		target[attr.Key] = attr.Value.Float64()
	case slog.KindDuration:
		target[attr.Key] = attr.Value.Duration().Milliseconds()
	case slog.KindAny:
		// 用量是可空整数指针，仅解引用已知数值类型。
		switch value := attr.Value.Any().(type) {
		case *int:
			if value != nil {
				target[attr.Key] = *value
			}
		case *int64:
			if value != nil {
				target[attr.Key] = *value
			}
		}
	}
}
