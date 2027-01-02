package formatter

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestJSONPreservesQuotesInsideStrings(t *testing.T) {
	var out bytes.Buffer
	writer := JSON{Out: &out}
	for _, chunk := range []string{`{"it's":"don`, `'t"}`} {
		if _, err := writer.Write([]byte(chunk)); err != nil {
			t.Fatal(err)
		}
	}
	const want = `{
    "it's": "don't"
}
`
	if out.String() != want {
		t.Errorf("got %q, want %q", out.String(), want)
	}
}

func TestJSONEscapedBackslashBeforeClosingQuote(t *testing.T) {
	// The second case splits the input between the two backslashes.
	for _, chunks := range [][]string{
		{`{"path":"C:\\temp\\","msg":"hello big \"world\"","n":1}`},
		{`{"path":"C:\\temp\`, `\","msg":"hello big \"world\"","n":1}`},
	} {
		var out bytes.Buffer
		writer := JSON{Out: &out}
		for _, chunk := range chunks {
			if _, err := writer.Write([]byte(chunk)); err != nil {
				t.Fatal(err)
			}
		}
		const want = `{
    "path": "C:\\temp\\",
    "msg": "hello big \"world\"",
    "n": 1
}
`
		if out.String() != want {
			t.Errorf("got %q, want %q", out.String(), want)
		}
	}
}

func TestJSONFormatsUpToMaxIndentLevel(t *testing.T) {
	const depth = 64
	input := strings.Repeat("[", depth) + "1" + strings.Repeat("]", depth)
	var out bytes.Buffer
	writer := JSON{Out: &out}
	if _, err := writer.Write([]byte(input)); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	if !json.Valid([]byte(got)) {
		t.Fatalf("formatted JSON is invalid")
	}
	deepestIndent := strings.Repeat("    ", depth)
	if !strings.Contains(got, "\n"+deepestIndent+"1\n") {
		t.Errorf("expected depth %d value to stay indented", depth)
	}
	if gotNewlines, wantNewlines := strings.Count(got, "\n"), depth*2+1; gotNewlines != wantNewlines {
		t.Errorf("got %d newlines, want %d", gotNewlines, wantNewlines)
	}
}

func TestJSONCompactsBeyondMaxIndentLevel(t *testing.T) {
	const depth = 64
	input := strings.Repeat("[", depth) + `[{"nested":1},{"next":2}],"tail"` + strings.Repeat("]", depth)
	var out bytes.Buffer
	writer := JSON{Out: &out}
	if _, err := writer.Write([]byte(input)); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	if !json.Valid([]byte(got)) {
		t.Fatalf("formatted JSON is invalid: %q", got)
	}
	wantInner := strings.Repeat("    ", depth) + `[{"nested": 1},{"next": 2}],` + "\n" + strings.Repeat("    ", depth) + `"tail"`
	if !strings.Contains(got, wantInner) {
		t.Errorf("expected levels past %d to stay compact and resume indenting at %d\ngot tail: %q", depth, depth, got[max(0, len(got)-600):])
	}
	if !strings.HasSuffix(got, "]\n") {
		t.Errorf("expected trailing newline after closing outer bracket")
	}
}

func TestJSONDeeplyNestedOutputStaysBounded(t *testing.T) {
	const depth = 2000
	input := strings.Repeat("[", depth) + "1" + strings.Repeat("]", depth)
	var out bytes.Buffer
	writer := JSON{Out: &out}
	if _, err := writer.Write([]byte(input)); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	if !json.Valid([]byte(got)) {
		t.Fatalf("formatted JSON is invalid")
	}
	if gotNewlines, wantNewlines := strings.Count(got, "\n"), 64*2+1; gotNewlines != wantNewlines {
		t.Errorf("got %d newlines, want %d", gotNewlines, wantNewlines)
	}
	// Exact bound: max 64 indented open/close pairs plus compact inner brackets.
	if out.Len() > 32*1024 {
		t.Errorf("output too large: %d bytes", out.Len())
	}
}

func TestJSONPreservesTrailingNonJSONText(t *testing.T) {
	const writeOut = "size_request:  100b\nsize_download: 191b\ntime_total:    0.226571s\n"
	tests := []struct {
		name   string
		chunks []string
		scheme ColorScheme
		want   string
	}{
		{
			name:   "separate chunks without color",
			chunks: []string{`{"ok":true}`, writeOut},
			want:   "{\n    \"ok\": true\n}\n" + writeOut,
		},
		{
			name:   "single chunk with trailing newline",
			chunks: []string{"{\"ok\":true}\n" + writeOut},
			want:   "{\n    \"ok\": true\n}\n" + writeOut,
		},
		{
			name:   "colored json leaves write-out uncolored",
			chunks: []string{`{"ok":true}`, writeOut},
			scheme: DefaultColorScheme,
			want: "\x1b[37m{\n    \x1b[34m\"ok\"\x1b[37m: \x1b[35mtrue\n\x1b[37m}\n\x1b[0m" +
				writeOut,
		},
		{
			name:   "multiple json objects stay formatted",
			chunks: []string{"{\"a\":1}\n{\"b\":2}\n"},
			want:   "{\n    \"a\": 1\n}\n{\n    \"b\": 2\n}\n",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			writer := JSON{Out: &out, Scheme: tc.scheme}
			for _, chunk := range tc.chunks {
				if _, err := writer.Write([]byte(chunk)); err != nil {
					t.Fatal(err)
				}
			}
			if got := out.String(); got != tc.want {
				t.Errorf("got  %q\nwant %q", got, tc.want)
			}
		})
	}
}
