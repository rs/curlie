package formatter

import (
	"bytes"
	"testing"
)

func TestDefaultColorSchemeAvoidsHardCodedBlackAndWhite(t *testing.T) {
	// Issue #32: hard-coded black or white foregrounds are unreadable on
	// dark or light terminals respectively. The default scheme must use
	// the terminal's own default foreground for plain text.
	banned := map[string]bool{
		"\x1b[30m": true, // black
		"\x1b[37m": true, // white
		"\x1b[97m": true, // bright white
	}
	for _, tc := range []struct {
		name  string
		color string
	}{
		{"Default", DefaultColorScheme.Default},
		{"Comment", DefaultColorScheme.Comment},
		{"Status", DefaultColorScheme.Status},
		{"Field", DefaultColorScheme.Field},
		{"Value", DefaultColorScheme.Value},
		{"Literal", DefaultColorScheme.Literal},
		{"Error", DefaultColorScheme.Error},
	} {
		if banned[tc.color] {
			t.Errorf("DefaultColorScheme.%s uses hard-coded black/white color %q", tc.name, tc.color)
		}
	}
	if got, want := DefaultColorScheme.Default, "\x1b[39m"; got != want {
		t.Errorf("DefaultColorScheme.Default = %q, want %q (terminal default foreground)", got, want)
	}
}

func TestHeaderColorizerUsesTerminalForegroundForHeaderNames(t *testing.T) {
	var out bytes.Buffer
	c := HeaderColorizer{Out: &out, Scheme: DefaultColorScheme}
	if _, err := c.Write([]byte("Content-Type: text/plain\n")); err != nil {
		t.Fatal(err)
	}
	want := DefaultColorScheme.Default + "Content-Type:" +
		DefaultColorScheme.Value + " text/plain" +
		"\x1b[0m\n"
	if got := out.String(); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
