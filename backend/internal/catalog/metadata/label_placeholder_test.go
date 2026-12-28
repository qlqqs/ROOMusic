package metadata

import "testing"

func TestMissingLabelValue(t *testing.T) {
	for value, want := range map[string]bool{
		"none": true, "[none]": true, "None": true, "N/A": true, "[no label]": true, "[No  Label]": true, " no label ": true,
		"": false, "None Records": false, "NONE-001": false, "NA-1": false, "No Label Records": false,
	} {
		if got := MissingLabelValue(value); got != want {
			t.Errorf("%q 是不是占位写法=%t，期望 %t", value, got, want)
		}
	}
}
