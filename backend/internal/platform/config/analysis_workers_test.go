package config

import "testing"

func TestLoadAnalysisWorkers(t *testing.T) {
	for _, tc := range []struct {
		name, value string
		want        int
		invalid     bool
	}{
		{"default", "", 1, false}, {"serial", "1", 1, false}, {"maximum", "16", 16, false},
		{"zero", "0", 0, true}, {"too_many", "17", 0, true}, {"not_integer", "abc", 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setRequired(t)
			t.Setenv("ROOMUSIC_AUDIO_ANALYSIS_WORKERS", tc.value)
			settings, err := Load()
			if tc.invalid {
				if err == nil || err.Error() != "ROOMUSIC_AUDIO_ANALYSIS_WORKERS must be an integer between 1 and 16" {
					t.Fatalf("Load = %v", err)
				}
				return
			}
			if err != nil || settings.AnalysisWorkers != tc.want {
				t.Fatalf("AnalysisWorkers = %d，错误 %v，期望 %d", settings.AnalysisWorkers, err, tc.want)
			}
		})
	}
}
