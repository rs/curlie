package formatter

import (
	"bytes"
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
