package cfg_g

import "testing"

func assertBoolDefaultPref(t *testing.T, name string, set func(*FileConfig, *bool), get func(*Config) bool) {
	t.Helper()
	off, on := false, true
	for _, tc := range []struct {
		label string
		file  *bool
		want  bool
	}{
		{"unset", nil, true},
		{"false", &off, false},
		{"true", &on, true},
	} {
		config := newDefaultConfig(t.TempDir())
		fc := &FileConfig{}
		set(fc, tc.file)
		applyFileFilterAndToolConfig(config, fc)
		if got := get(config); got != tc.want {
			t.Errorf("%s %s = %v, want %v", name, tc.label, got, tc.want)
		}
	}
}

// The TUI watches for new mail unless config.json says "tui_watch": false, and
// detaches unread mail from folded threads unless "detach_unread": false.
func TestDefaultOnBoolPrefsFollowTheFile(t *testing.T) {
	assertBoolDefaultPref(t, "TuiWatch", func(fc *FileConfig, v *bool) { fc.TuiWatch = v }, func(c *Config) bool { return c.TuiWatch })
	assertBoolDefaultPref(t, "DetachUnread", func(fc *FileConfig, v *bool) { fc.DetachUnread = v }, func(c *Config) bool { return c.DetachUnread })
	assertBoolDefaultPref(t, "TuiKeyHints", func(fc *FileConfig, v *bool) { fc.TuiKeyHints = v }, func(c *Config) bool { return c.TuiKeyHints })
}
