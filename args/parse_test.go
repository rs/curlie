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
	expected := []string{"-F", "file=@a.txt", "-F", "note=hi", "example.com"}
	for _, flag := range []string{"-F", "--form"} {
		parseAndCompare(t, []string{"curlie", flag, "file=@a.txt", flag, "note=hi", "example.com"}, expected)
	}
}

func TestParseFormSwitch(t *testing.T) {
	expected := []string{"-X", "POST", "-F", "a=1", "example.com?b=2"}
	parseAndCompare(t, []string{"curlie", "-F", "post", "example.com?b=2", "a=1"}, expected)
	expected = []string{"-F", "a=1", "http://example.com/?b=2"}
	parseAndCompare(t, []string{"curlie", "--form", "http://example.com/?b=2", "a=1"}, expected)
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
