package diagnostics

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
)

// 保留字段顺序和重复的 slog 键。解码成 map 会先覆盖同名字段，遗漏早先的凭据。
type jsonRedactor struct {
	reader *json.Decoder
	source []byte
	output bytes.Buffer
	copied int
}

func redactJSONLine(line []byte) ([]byte, error) {
	r := jsonRedactor{reader: json.NewDecoder(bytes.NewReader(line)), source: line}
	r.reader.UseNumber()
	if err := r.value(false); err != nil {
		return nil, err
	}
	if _, err := r.reader.Token(); err != io.EOF {
		return nil, errors.New("日志行不是单条 JSON")
	}
	if r.copied == 0 {
		return line, nil
	}
	r.output.Write(line[r.copied:])
	return r.output.Bytes(), nil
}

func (r *jsonRedactor) value(secret bool) error {
	start := int(r.reader.InputOffset())
	token, err := r.reader.Token()
	if err != nil {
		return err
	}
	if end, ok := token.(json.Delim); ok {
		for r.reader.More() {
			childSecret := secret
			if end == '{' {
				key, err := r.reader.Token()
				if err != nil {
					return err
				}
				name, ok := key.(string)
				if !ok {
					return errors.New("JSON 字段名无效")
				}
				childSecret = childSecret || CredentialKey(name) && !persistentCredentialExempt(name)
			}
			if err := r.value(childSecret); err != nil {
				return err
			}
		}
		_, err := r.reader.Token()
		return err
	}
	value, isText := token.(string)
	end := int(r.reader.InputOffset())
	cleaned := "[redacted]"
	if isText {
		if !secret {
			cleaned = RedactCredentials(value)
		}
		if cleaned == value {
			return nil
		}
		start += bytes.IndexByte(r.source[start:end], '"')
	} else {
		if !secret || token == nil {
			return nil
		}
		for start < end && bytes.IndexByte([]byte(" ,:\t\r\n"), r.source[start]) >= 0 {
			start++
		}
	}
	r.output.Write(r.source[r.copied:start])
	encoded, err := json.Marshal(cleaned)
	if err != nil {
		return err
	}
	r.output.Write(encoded)
	r.copied = end
	return nil
}
