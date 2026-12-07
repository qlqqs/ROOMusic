package diagnostics

import "testing"

func TestRedactFieldTextRedactsTagURL(t *testing.T) {
	const comment = "录音资料见 https://notes.example.invalid/album?id=123 （合成备注）"
	const want = "录音资料见 [redacted] （合成备注）"
	if got := RedactFieldText(comment); got != want {
		t.Errorf("脱敏后的标签值 = %q，期望 %q", got, want)
	}
}

func TestSensitiveTagKey(t *testing.T) {
	for key, want := range map[string]bool{"ROOMUSIC_PASSWORD": true, "user": true, "PG_DBNAME": true, "u": true, "title": false, "composer": false, "username": false, "/data/fixture": true, "https://example.invalid": true} {
		if got := SensitiveTagKey(key); got != want {
			t.Errorf("SensitiveTagKey(%q) = %t，期望 %t", key, got, want)
		}
	}
}
