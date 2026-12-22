package formatter

import (
	"bytes"
	"strings"
	"testing"
)

func formatJSON(t *testing.T, input string) string {
	t.Helper()
	var out bytes.Buffer
	j := &JSON{Out: &out}
	if _, err := j.Write([]byte(input)); err != nil {
		t.Fatalf("Write(%q) returned error: %v", input, err)
	}
	return out.String()
}

func TestJSONPrettyPrintUnchangedForShallowInput(t *testing.T) {
	got := formatJSON(t, `{"name":"curlie","tags":["a","b"],"nested":{"x":1}}`)
	want := "{\n" +
		"    \"name\": \"curlie\",\n" +
		"    \"tags\": [\n" +
		"        \"a\",\n" +
		"        \"b\"\n" +
		"    ],\n" +
		"    \"nested\": {\n" +
		"        \"x\": 1\n" +
		"    }\n" +
		"}\n"
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}

	if got := formatJSON(t, `[1,2]`); got != "[\n    1,\n    2\n]\n" {
		t.Errorf("array formatting changed: %q", got)
	}
}

func TestJSONIndentIsCappedForDeepNesting(t *testing.T) {
	const depth = 2000
	input := strings.Repeat("[", depth) + strings.Repeat("]", depth)
	got := formatJSON(t, input)

	// No indent run may exceed the cap, so formatting work stays linear
	// in the input size instead of quadratic in the nesting depth.
	maxRun := 0
	for _, line := range strings.Split(got, "\n") {
		run := len(line) - len(strings.TrimLeft(line, " "))
		if run > maxRun {
			maxRun = run
		}
	}
	if maxRun > maxIndentLevel*len(indent) {
		t.Errorf("indent run of %d spaces exceeds cap of %d", maxRun, maxIndentLevel*len(indent))
	}
	if len(got) > depth*2*(maxIndentLevel*len(indent)+2) {
		t.Errorf("output %d bytes for %d-byte input is not bounded by the indent cap", len(got), len(input))
	}
	// The closing brackets must still be written and the outer closing
	// bracket must still be followed by a newline.
	if !strings.HasSuffix(got, "]\n") {
		t.Errorf("output does not end with closing bracket and newline: %q", got[len(got)-8:])
	}
}
