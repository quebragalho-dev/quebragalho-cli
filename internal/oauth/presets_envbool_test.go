package oauth

import "testing"

func TestPresetsAllowedUnifiesBooleanParsing(t *testing.T) {
	cases := []struct {
		value string
		want  bool
	}{
		{"1", true},
		{"true", true},
		{"yes", true},
		{"on", true},
		{"YES", true},
		{" on ", true},
		{"", false},
		{"0", false},
		{"false", false},
		{"no", false},
		{"off", false},
		{"banana", false},
	}
	for _, tc := range cases {
		if got := presetsAllowed(map[string]string{"QG_OAUTH_ALLOW_PRESETS": tc.value}); got != tc.want {
			t.Errorf("QG_OAUTH_ALLOW_PRESETS=%q: presetsAllowed = %v, want %v", tc.value, got, tc.want)
		}
	}
}
