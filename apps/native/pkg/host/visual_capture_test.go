package host

import (
	"os"
	"path/filepath"
	"testing"
)

func TestVisualCaptureRulesStartAtDroid139(t *testing.T) {
	t.Parallel()
	for version, want := range map[string]bool{
		"1.36.1": false, "1.38.9": false, "1.39.0": true, "1.39.1": true, "1.42.0": true,
		"v1.39.0": true, "": true, "garbage": true,
	} {
		if got := VisualCaptureRules(version); got != want {
			t.Errorf("VisualCaptureRules(%q) = %v, want %v", version, got, want)
		}
	}
}

func TestProactiveVisualCaptureReadsTheSharedSetting(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, body string
		want       bool
	}{
		{"no file", "", true},
		{"off", `{"proactiveVisualCapture": false}`, false},
		{"on", `{"proactiveVisualCapture": true}`, true},
		{"other keys", `{"todoDisplayMode": "compact"}`, true},
		{"bad value", `{"proactiveVisualCapture": "off"}`, true},
		{"bad json", `{not-json`, true},
	}
	for _, c := range cases {
		home := t.TempDir()
		if c.body != "" {
			dir := filepath.Join(home, ".factory")
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(c.body), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		h := New(Config{UserData: t.TempDir(), Home: home, Env: func(string) string { return "" }})
		if got := h.ProactiveVisualCapture(); got != c.want {
			t.Errorf("%s: ProactiveVisualCapture = %v, want %v", c.name, got, c.want)
		}
	}
}
