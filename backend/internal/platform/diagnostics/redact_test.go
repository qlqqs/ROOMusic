package diagnostics

import "testing"

func TestRedactorTextRedactsTagURL(t *testing.T) {
	const comment = "录音资料见 https://notes.example.invalid/album?id=123 （合成备注）"
	const want = "录音资料见 [redacted] （合成备注）"
	if got := NewRedactor().Text(comment); got != want {
		t.Errorf("脱敏后的标签值 = %q，期望 %q", got, want)
	}
}
