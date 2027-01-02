package args

import (
	"testing"
)

func TestParse(t *testing.T) {
	expected := []string{"example.com"}
	parseAndCompare(t, []string{"curlie", "example.com"}, expected)
}

func TestParseQueryBeforeFragment(t *testing.T) {
	parseAndCompare(t,
		[]string{"curlie", "example.com/items#tab?view=all", "q==red blue"},
		[]string{"example.com/items?q=red+blue#tab?view=all"})
	parseAndCompare(t,
		[]string{"curlie", "https://example.com/items?page=2#top", "tag==a", "tag==b"},
		[]string{"https://example.com/items?page=2&tag=a&tag=b#top"})
}

func TestParsePost(t *testing.T) {
	expected := []string{"-X", "POST", "example.com"}
	parseAndCompare(t, []string{"curlie", "post", "example.com"}, expected)
}

func TestParseHead(t *testing.T) {
	expected := []string{"-I", "example.com"}
	parseAndCompare(t, []string{"curlie", "head", "example.com"}, expected)
}

func TestParseCurlForm(t *testing.T) {
	for _, flag := range []string{"-F", "--form"} {
		for _, part := range []string{"file=@a.txt", "path/name=hi", "/name=hi", "a:b=hi", "url=http://example.com/?a=b"} {
			parseAndCompare(t, []string{"curlie", flag, part, flag, "note=hi", "example.com"},
				[]string{"-F", part, "-F", "note=hi", "example.com"})
			parseAndCompare(t, []string{"curlie", "example.com", flag, part}, []string{"-F", part, "example.com"})
			parseAndCompare(t, []string{"curlie", flag, part, "--", "example.com"}, []string{"-F", part, "example.com"})
		}
	}
}

func TestParseFormSwitch(t *testing.T) {
	for _, url := range []string{
		"http://example.com/?b=2", "http://example.com/b=2", "//example.com/b=2",
		"example.com?b=2", "example.com/b=2", "localhost/b=2", "localhost:8080/b=2",
	} {
		want := normalizeURL(url)
		parseAndCompare(t, []string{"curlie", "-F", url, "a=1"}, []string{"-F", "a=1", want})
		parseAndCompare(t, []string{"curlie", "-F", "--", url, "a=1"}, []string{"-F", "a=1", want})
		parseAndCompare(t, []string{"curlie", "-F", "post", url, "a=1"}, []string{"-X", "POST", "-F", "a=1", want})
		parseAndCompare(t, []string{"curlie", "post", url, "a=1", "-F"}, []string{"-X", "POST", "-F", "a=1", want})
	}
}

func TestParseFormAfterOptionsEnd(t *testing.T) {
	parseAndCompare(t, []string{"curlie", "--", "-F", "a=1"}, []string{"-d", `{"a":"1"}`, normalizeURL("-F")})
}

func parseAndCompare(t *testing.T, args, expected []string) {
	opts := Parse(args)
	if !compareStrings(opts, expected) {
		t.Errorf("Expecting %v, but got %v for %v", expected, opts, args)
	}

}

func compareStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i, v := range a {
		if b[i] != v {
			return false
		}
	}
	return true
}
